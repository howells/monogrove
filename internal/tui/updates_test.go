package tui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/desktop"
	"github.com/howells/monogrove/internal/scanner"
)

// session drives a real Model the way Bubble Tea does, against an invented
// project, a local registry and a fake npm.
type session struct {
	t    *testing.T
	m    Model
	msgs chan tea.Msg
	root string
	quit bool
}

func newSession(t *testing.T, npm string) *session {
	t.Helper()
	home, root, bin := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name := strings.TrimPrefix(r.URL.Path, "/"); name == "left-pad" {
			fmt.Fprint(w, `{"name":"left-pad","dist-tags":{"latest":"2.0.0"},"versions":{"1.0.0":{},"2.0.0":{}}}`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)

	s := &session{t: t, msgs: make(chan tea.Msg, 100), root: root}
	s.write(filepath.Join(root, ".npmrc"), "registry="+server.URL+"\n")
	s.write(filepath.Join(root, "app", "package.json"), `{"name":"app","dependencies":{"left-pad":"1.0.0"}}`)
	s.write(filepath.Join(root, "app", "package-lock.json"), lockfile("1.0.0"))
	s.write(filepath.Join(root, "new-lock.json"), lockfile("2.0.0"))
	s.write(filepath.Join(bin, "npm"), "#!/bin/sh\necho \"$@\" >> '"+filepath.Join(root, "calls")+"'\n"+npm)
	if err := os.Chmod(filepath.Join(bin, "npm"), 0o755); err != nil {
		t.Fatal(err)
	}

	s.m = NewModel(t.Context(), root)
	s.m.width, s.m.height = 100, 30
	s.run(s.m.Init())
	s.waitFor("1 outdated")
	return s
}

func lockfile(version string) string {
	return `{"lockfileVersion":3,"packages":{"":{"dependencies":{"left-pad":"` + version + `"}},"node_modules/left-pad":{"version":"` + version + `"}}}`
}

func (s *session) write(path, body string) {
	s.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func (s *session) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		switch msg := cmd().(type) {
		case nil, pulseTickMsg:
		case tea.BatchMsg:
			for _, next := range msg {
				s.run(next)
			}
		default:
			s.msgs <- msg
		}
	}()
}

func (s *session) press(keys ...string) {
	for _, key := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
		switch key {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "ctrl+c":
			msg = tea.KeyMsg{Type: tea.KeyCtrlC}
		}
		s.update(msg)
	}
}

func (s *session) update(msg tea.Msg) {
	if _, ok := msg.(tea.QuitMsg); ok {
		s.quit = true
		return
	}
	next, cmd := s.m.Update(msg)
	s.m = next.(Model)
	s.run(cmd)
}

// waitFor handles messages until the screen shows text.
func (s *session) waitFor(text string) {
	s.t.Helper()
	s.until("the screen to show "+text, func() bool { return strings.Contains(s.m.View(), text) })
}

func (s *session) until(what string, done func() bool) {
	s.t.Helper()
	timeout := time.After(10 * time.Second)
	for !done() {
		select {
		case msg := <-s.msgs:
			s.update(msg)
		case <-timeout:
			s.t.Fatalf("timed out waiting for %s:\n%s", what, s.m.View())
		}
	}
}

func (s *session) calls() string {
	data, err := os.ReadFile(filepath.Join(s.root, "calls"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		s.t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

const installNew = "cp ../new-lock.json package-lock.json\n"

func TestUpdateRunsTheCommandItShowed(t *testing.T) {
	for _, keys := range [][]string{{"u", "enter"}, {"U"}} {
		t.Run(strings.Join(keys, " "), func(t *testing.T) {
			s := newSession(t, installNew)
			s.press(keys...)
			s.waitFor("npm install left-pad@2.0.0")
			if got := s.calls(); got != "" {
				t.Fatalf("ran %q before the plan was accepted", got)
			}
			s.press("y")
			s.waitFor("made 1 update")
			if got := s.calls(); got != "install left-pad@2.0.0" {
				t.Fatalf("ran %q", got)
			}
			s.waitFor("0 outdated")
		})
	}
}

func TestCancelledPlanRunsNothing(t *testing.T) {
	s := newSession(t, installNew)
	s.press("U")
	s.waitFor("npm install")
	s.press("n", "y")
	if got := s.calls(); got != "" || s.m.plan != nil {
		t.Fatalf("ran %q, plan %v", got, s.m.plan)
	}
}

func TestPlanIsRefusedWithUncommittedDependencyFiles(t *testing.T) {
	s := newSession(t, installNew)
	if out, err := exec.Command("git", "init", s.root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	s.press("U")
	s.waitFor("commit or stash")
	if got := s.calls(); got != "" {
		t.Fatalf("ran %q", got)
	}
}

func TestPlanIsRefusedWhenItsFilesChange(t *testing.T) {
	s := newSession(t, installNew)
	s.press("U")
	s.waitFor("npm install")
	s.write(filepath.Join(s.root, "app", "package.json"), `{"name":"app","dependencies":{"left-pad":"1.0.0","new":"1.0.0"}}`)
	s.press("y")
	s.until("the refusal", func() bool { return s.m.phase == Ready && s.m.notice != "" && !s.m.noticeIsOK })
	if got := s.calls(); got != "" {
		t.Fatalf("ran %q", got)
	}
}

func TestFailedUpdateShowsWhatTheCommandSaid(t *testing.T) {
	s := newSession(t, "echo 'npm error ERESOLVE could not resolve' >&2\nexit 1\n")
	s.press("U")
	s.waitFor("npm install")
	s.press("y")
	s.waitFor("made 0 of 1 update")
	s.waitFor("ERESOLVE could not resolve")
}

func TestQuittingStopsTheUpdateFirst(t *testing.T) {
	for _, key := range []string{"ctrl+c", "q"} {
		t.Run(key, func(t *testing.T) {
			s := newSession(t, "sleep 60 &\necho $! > ../child\nwait\n")
			s.press("U")
			s.waitFor("npm install")
			s.press("y")
			var child string
			s.until("npm to start", func() bool {
				data, _ := os.ReadFile(filepath.Join(s.root, "child"))
				child = strings.TrimSpace(string(data))
				if child == "" {
					go func() { time.Sleep(10 * time.Millisecond); s.msgs <- struct{}{} }()
				}
				return child != ""
			})
			s.press(key)
			if s.quit {
				t.Fatal("quit before the package manager stopped")
			}
			s.until("the app to quit", func() bool { return s.quit })
			s.m.Wait()
			if exec.Command("kill", "-0", child).Run() == nil {
				t.Fatalf("process %s is still running", child)
			}
			if s.m.StoppedUpdate == "" {
				t.Fatal("nothing says how the update ended")
			}
		})
	}
}

func TestFilterAcceptsEveryLetterAndPastedText(t *testing.T) {
	m := testWorkspaceModel()
	m.width, m.height = 100, 24
	press := func(msg tea.KeyMsg) {
		next, _ := m.Update(msg)
		m = next.(Model)
	}
	press(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	press(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	press(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("?")})
	press(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("uery\n"), Paste: true})
	if m.filterText != "q?uery" || !m.filtering {
		t.Fatalf("filter = %q, filtering = %t", m.filterText, m.filtering)
	}
	if len(m.filteredItems) != 0 {
		t.Fatalf("filter was not applied: %v", m.filteredItems)
	}
	press(tea.KeyMsg{Type: tea.KeyEsc})
	if m.filterText != "" || m.filtering || len(m.filteredItems) != 1 {
		t.Fatalf("esc left %q, %d items", m.filterText, len(m.filteredItems))
	}
}

func TestFailedLookupsStayOnScreen(t *testing.T) {
	m := testWorkspaceModel()
	m.width, m.height = 100, 24
	next, _ := m.Update(loadDoneMsg{result: &groveapp.LoadResult{
		Scan:           &scanner.ScanResult{},
		RegistryErrors: map[string]error{"a": context.DeadlineExceeded},
		AdvisoryErrors: map[string]error{"a": context.DeadlineExceeded, "b": context.DeadlineExceeded},
		AdvisorySkips:  map[string]error{"c": errors.New("private")},
	}})
	next, _ = next.(Model).Update(tea.KeyMsg{Type: tea.KeyDown})
	view := next.(Model).View()
	for _, want := range []string{"! 1 registry lookup failed · 2 security lookups", "no packages match"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q:\n%s", want, view)
		}
	}
}

func TestPlanShowsEveryCommandInAnyWindow(t *testing.T) {
	m := testWorkspaceModel()
	m.plan = &desktop.UpdatePlan{Package: "typescript", Count: 30, Verification: strings.Repeat("Scripts may run. ", 8)}
	for i := range 30 {
		m.plan.Projects = append(m.plan.Projects, desktop.UpdateTarget{
			Project: fmt.Sprintf("project-%02d", i), OldVersion: "1.0.0", NewVersion: "2.0.0",
			Command: fmt.Sprintf("pnpm add -D typescript@2.0.%d", i),
		})
	}
	for _, size := range [][2]int{{40, 20}, {80, 24}, {128, 30}} {
		m.width, m.height, m.planScroll = size[0], size[1], 0
		seen := ""
		for range len(m.planLines()) {
			view := m.View()
			if got := strings.Count(view, "\n") + 1; got > m.height {
				t.Fatalf("%v: %d lines", size, got)
			}
			seen += view
			next, _ := m.handlePlanKey("down")
			m = next.(Model)
		}
		for i := range 30 {
			if !strings.Contains(seen, fmt.Sprintf("typescript@2.0.%d\n", i)) {
				t.Fatalf("%v: command %d never shown", size, i)
			}
		}
	}
}
