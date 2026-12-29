package tui

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/scanner"
)

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.ensureVisible()
		return m, nil

	// Pulse the status dot while a non-Ready phase is active. The next tick is
	// only scheduled while still non-Ready, so the pulse stops once data loads.
	case pulseTickMsg:
		m.pulseOn = !m.pulseOn
		if m.phase == Ready {
			return m, nil
		}
		return m, pulseTick()

	case startLoadMsg:
		return m, m.startLoad("Scanning projects...")

	case loadProgressMsg:
		m.phase = Fetching
		m.progressDone = msg.Done
		m.progressTotal = msg.Total
		m.statusMsg = fmt.Sprintf("Fetching latest versions: %d/%d packages", msg.Done, msg.Total)
		return m, receive(m.loadProgress)

	case loadDoneMsg:
		m.phase = Ready
		if msg.err != nil {
			m.showError(fmt.Sprintf("couldn't load your projects: %v", msg.err))
			return m, nil
		}
		m.scanResult = msg.result.Scan
		m.stats = msg.result.Stats
		m.spreads = msg.result.Spreads
		m.gaps = scanner.Gaps(msg.result.Coverage)
		m.lookups = lookupSummary(msg.result)
		m.buildFilteredItems()
		m.ensureVisible()
		return m, nil

	case planDoneMsg:
		return m.showPlan(msg)

	case updateProgressMsg:
		if !m.stopping {
			m.statusMsg = renderUpdateProgress(msg)
		}
		return m, receive(m.updateProgress)

	case updateDoneMsg:
		return m.finishUpdate(msg)

	case editorClosedMsg:
		if msg.err != nil {
			m.showError(fmt.Sprintf("couldn't open %s: %v. Set $VISUAL or $EDITOR to your editor.", msg.editor, msg.err))
		}
		return m, nil

	// Keyboard events
	case tea.KeyMsg:
		m.notice = ""
		return m.handleKey(msg)
	}

	return m, nil
}

// showError reports a failure until the next key press.
func (m *Model) showError(text string) {
	m.notice, m.noticeIsOK = text, false
}

// lookupSummary counts what could not be looked up, so that an empty list is not
// read as a clean one.
func lookupSummary(result *groveapp.LoadResult) string {
	var parts []string
	if n := len(result.RegistryErrors); n > 0 {
		parts = append(parts, countLabel(n, "registry lookup", "registry lookups")+" failed")
	}
	if n := len(result.AdvisoryErrors); n > 0 {
		parts = append(parts, countLabel(n, "security lookup", "security lookups")+" failed")
	}
	if n := len(result.AdvisorySkips); n > 0 {
		parts = append(parts, countLabel(n, "security check", "security checks")+" skipped for privacy")
	}
	return strings.Join(parts, " · ")
}

func countLabel(count int, one, many string) string {
	return fmt.Sprintf("%d %s", count, plural(count, one, many))
}

func plural(count int, one, many string) string {
	if count == 1 {
		return one
	}
	return many
}

// handleKey processes keyboard input based on the current phase and view.
func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	if key == "ctrl+c" {
		return m.quit()
	}
	if m.phase == ShowingHelp {
		m.phase = Ready
		return m, nil
	}
	if m.phase != Ready {
		if key == "q" {
			return m.quit()
		}
		return m, nil
	}

	// The filter takes every other key, or names containing q or ? could never
	// be typed.
	if m.filtering {
		return m.handleFilterKey(msg)
	}
	if m.plan != nil {
		return m.handlePlanKey(key)
	}
	if m.showUpdatePicker {
		return m.handleUpdatePickerKey(key)
	}

	// Normal navigation
	switch key {
	case "q":
		return m.quit()

	case "?":
		m.phase = ShowingHelp
		return m, nil

	case "esc":
		m.setFilter("")
		return m, nil

	// Tab and shift+tab step through the scope chips. 1, 2 and 3 jump to one.
	case "tab":
		return m.cycleScope(1)
	case "shift+tab":
		return m.cycleScope(-1)
	case "1":
		return m.setScope(ScopeOutdated)
	case "2":
		return m.setScope(ScopeAll)
	case "3":
		return m.setScope(ScopeInternal)

	// List navigation
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
		m.ensureVisible()
		return m, nil

	case "down", "j":
		if m.cursor < len(m.filteredItems)-1 {
			m.cursor++
		}
		m.ensureVisible()
		return m, nil

	case "pgup":
		m.cursor -= 10
		if m.cursor < 0 {
			m.cursor = 0
		}
		m.ensureVisible()
		return m, nil

	case "pgdown":
		m.cursor += 10
		if m.cursor >= len(m.filteredItems) {
			m.cursor = len(m.filteredItems) - 1
		}
		if m.cursor < 0 {
			m.cursor = 0
		}
		m.ensureVisible()
		return m, nil

	// Filter
	case "/":
		m.filtering = true
		m.setFilter("")
		return m, nil

	// `enter` and `u` both open the project picker for the focused package.
	case "enter", "u":
		return m.initiateUpdate(false)

	case "U":
		return m.initiateUpdate(true)

	// Open the focused package's most outdated project in the editor.
	case "o":
		return m.openInEditor()

	case "s":
		return m, tea.Batch(m.startLoad("Rescanning projects..."), pulseTick())

	// `r` chooses another projects folder. The terminal app quits, and the caller
	// shows the picker and starts a new one. Restarting keeps filters, cursors
	// and fetched advisories tied to one folder.
	case "r":
		m.RequestRootChange = true
		return m, tea.Quit
	}

	return m, nil
}

// setScope flips the workspace filter chip and rebuilds the package list.
// Cursor is reset because the filtered set composition changes.
func (m Model) setScope(s Scope) (Model, tea.Cmd) {
	if m.scope == s {
		return m, nil
	}
	m.scope = s
	m.cursor = 0
	m.scrollY = 0
	m.buildFilteredItems()
	return m, nil
}

// cycleScope advances the scope chip by `delta` (1 = next, -1 = previous),
// wrapping at the ends. Backs the tab / shift+tab keybinds.
func (m Model) cycleScope(delta int) (Model, tea.Cmd) {
	const n = 3 // ScopeOutdated, ScopeAll, ScopeInternal
	next := Scope((int(m.scope) + delta + n) % n)
	return m.setScope(next)
}

// quit leaves the terminal app. During an update it stops the package manager
// first, and finishUpdate quits once that is done.
func (m Model) quit() (tea.Model, tea.Cmd) {
	if m.phase != Updating {
		return m, tea.Quit
	}
	m.stopping = true
	m.statusMsg = "Stopping the package manager..."
	m.cancelUpdate()
	return m, nil
}

// setFilter replaces the filter text and starts the list from the top.
func (m *Model) setFilter(text string) {
	m.filterText = text
	m.cursor = 0
	m.scrollY = 0
	m.buildFilteredItems()
}

// handleFilterKey processes keyboard input while the filter is active. Enter
// keeps the filter and esc clears it.
func (m Model) handleFilterKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEnter:
		m.filtering = false
	case tea.KeyEsc:
		m.filtering = false
		m.setFilter("")
	case tea.KeyBackspace:
		if text := []rune(m.filterText); len(text) > 0 {
			m.setFilter(string(text[:len(text)-1]))
		}
	case tea.KeyRunes:
		// A paste arrives as one message with many characters.
		m.setFilter(m.filterText + strings.TrimSpace(string(msg.Runes)))
	}
	return m, nil
}

// openInEditor opens the focused package's most outdated project in the user's
// editor.
func (m Model) openInEditor() (Model, tea.Cmd) {
	if m.cursor >= len(m.filteredItems) {
		return m, nil
	}
	path := m.editorProjectPath(m.filteredItems[m.cursor].key)
	if path == "" {
		return m, nil
	}
	cmd := editorCommand(path)
	return m, tea.ExecProcess(cmd, func(err error) tea.Msg {
		return editorClosedMsg{editor: cmd.Args[0], err: err}
	})
}

// editorProjectPath returns the package's most outdated project. When nothing
// is outdated it returns the first project that uses the package, so the key
// still works in the `all` scope.
func (m Model) editorProjectPath(packageName string) string {
	if targets := m.outdatedPackageTargets(packageName); len(targets) > 0 {
		return targets[0].projectPath
	}
	for _, p := range m.scanResult.Projects {
		for _, dep := range p.Dependencies {
			if dep.Name == packageName {
				return p.Path
			}
		}
	}
	return ""
}

// editorCommand opens path in $VISUAL, then $EDITOR, then VS Code. The variables
// may include arguments, e.g. "code --wait".
func editorCommand(path string) *exec.Cmd {
	for _, name := range []string{"VISUAL", "EDITOR"} {
		if args := strings.Fields(os.Getenv(name)); len(args) > 0 {
			return exec.Command(args[0], append(args[1:], path)...)
		}
	}
	return exec.Command("code", path)
}
