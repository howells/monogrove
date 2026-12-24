// Package firstrun is the Bubbletea-based first-run setup picker shown
// when Monogrove starts with no configured workspace root.
//
// The flow: detect existing common project directories, show a numbered
// list, accept a digit to pick or "c" to type a custom path, then save
// the choice to config and return it. The whole interaction is one
// screen — first-run should feel like a single deliberate decision,
// not a multi-step wizard.
package firstrun

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/howells/monogrove/internal/config"
)

// ErrQuit indicates the user pressed q/Esc/Ctrl+C without picking. The
// caller should treat this as "user declined to set up" and exit
// non-zero.
var ErrQuit = errors.New("firstrun: user quit without selecting a root")

// Run shows the picker, blocks until the user selects a path or quits,
// saves the chosen path to the on-disk config, and returns it.
//
// The returned path is absolute and tilde-expanded.
func Run() (string, error) {
	m := newModel()
	prog := tea.NewProgram(m)
	finalRaw, err := prog.Run()
	if err != nil {
		return "", fmt.Errorf("firstrun: %w", err)
	}
	final, ok := finalRaw.(model)
	if !ok {
		return "", errors.New("firstrun: unexpected program state")
	}
	if final.quit {
		return "", ErrQuit
	}
	if final.result == "" {
		return "", errors.New("firstrun: no path selected")
	}

	abs, err := resolveAndValidate(final.result)
	if err != nil {
		return "", err
	}

	cfg := &config.Config{RootPath: abs}
	if err := config.Save(cfg); err != nil {
		return "", fmt.Errorf("firstrun: save config: %w", err)
	}

	return abs, nil
}

type model struct {
	suggestions []string
	cursor      int
	mode        mode
	custom      string
	result      string
	quit        bool
	statusMsg   string
}

type mode int

const (
	modeList mode = iota
	modeCustom
)

func newModel() model {
	return model{
		suggestions: config.SuggestRoots(),
		mode:        modeList,
	}
}

func (m model) Init() tea.Cmd {
	return nil
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch m.mode {
		case modeList:
			return m.updateList(msg)
		case modeCustom:
			return m.updateCustom(msg)
		}
	}
	return m, nil
}

func (m model) updateList(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	// Numeric quick-select.
	if len(key) == 1 && key[0] >= '1' && key[0] <= '9' {
		idx := int(key[0] - '1')
		if idx < len(m.suggestions) {
			m.result = m.suggestions[idx]
			return m, tea.Quit
		}
	}

	switch key {
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		// One past the last suggestion is the "Other..." row.
		if m.cursor < len(m.suggestions) {
			m.cursor++
		}
	case "enter":
		if m.cursor < len(m.suggestions) {
			m.result = m.suggestions[m.cursor]
			return m, tea.Quit
		}
		// "Other..." row — switch to custom-path entry.
		m.mode = modeCustom
		m.statusMsg = ""
	case "c":
		m.mode = modeCustom
		m.statusMsg = ""
	case "q", "esc", "ctrl+c":
		m.quit = true
		return m, tea.Quit
	}
	return m, nil
}

func (m model) updateCustom(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEnter:
		trimmed := strings.TrimSpace(m.custom)
		if trimmed == "" {
			m.statusMsg = "Type a path, or Esc to go back."
			return m, nil
		}
		if _, err := resolveAndValidate(trimmed); err != nil {
			m.statusMsg = err.Error()
			return m, nil
		}
		m.result = trimmed
		return m, tea.Quit
	case tea.KeyEsc:
		m.mode = modeList
		m.custom = ""
		m.statusMsg = ""
	case tea.KeyBackspace:
		if len(m.custom) > 0 {
			m.custom = m.custom[:len(m.custom)-1]
		}
	case tea.KeyCtrlC:
		m.quit = true
		return m, tea.Quit
	case tea.KeyRunes, tea.KeySpace:
		m.custom += string(msg.Runes)
		m.statusMsg = ""
	}
	return m, nil
}

// View styling — kept simple. Lipgloss for color/weight; no boxes,
// no gradients. Matches the rest of the TUI's restraint.
var (
	titleStyle  = lipgloss.NewStyle().Bold(true)
	mutedStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	cursorStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("36")).Bold(true)
	keyStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("36"))
	hintStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	errorStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	customLabel = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
)

func (m model) View() string {
	if m.quit {
		return ""
	}
	var b strings.Builder

	b.WriteString(titleStyle.Render("Monogrove · Setup"))
	b.WriteString("\n\n")
	b.WriteString("Where should Monogrove look for projects?\n")
	b.WriteString(mutedStyle.Render("It scans every project under this folder for outdated packages and security problems."))
	b.WriteString("\n\n")

	if m.mode == modeList {
		if len(m.suggestions) == 0 {
			b.WriteString(mutedStyle.Render("(no common project folders found; press c to type a path)"))
			b.WriteString("\n\n")
		}
		for i, s := range m.suggestions {
			marker := "  "
			label := s
			if i == m.cursor {
				marker = cursorStyle.Render("→ ")
				label = cursorStyle.Render(label)
			}
			b.WriteString(fmt.Sprintf("%s%s  %s\n", marker, keyStyle.Render(fmt.Sprintf("%d", i+1)), prettyPath(label, s)))
		}
		// "Other..." row.
		marker := "  "
		label := "Other folder…"
		if m.cursor == len(m.suggestions) {
			marker = cursorStyle.Render("→ ")
			label = cursorStyle.Render(label)
		}
		b.WriteString(fmt.Sprintf("%s%s  %s\n\n", marker, keyStyle.Render("c"), label))

		if m.statusMsg != "" {
			b.WriteString(errorStyle.Render(m.statusMsg))
			b.WriteString("\n\n")
		}
		b.WriteString(hintStyle.Render("↑/↓ or 1–9  Enter to choose  c for custom path  q to quit"))
	} else {
		b.WriteString(customLabel.Render("Custom path: "))
		b.WriteString(m.custom)
		b.WriteString(cursorStyle.Render("▍"))
		b.WriteString("\n\n")
		if m.statusMsg != "" {
			b.WriteString(errorStyle.Render(m.statusMsg))
			b.WriteString("\n\n")
		}
		b.WriteString(hintStyle.Render("Enter to confirm  Esc to go back  ~ expands to your home folder"))
	}
	b.WriteString("\n")
	return b.String()
}

// prettyPath renders the path with `~` shorthand when possible, while
// keeping the underlying value untouched.
func prettyPath(rendered, raw string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return rendered
	}
	if strings.HasPrefix(raw, home+string(os.PathSeparator)) {
		return strings.Replace(rendered, home, "~", 1)
	}
	if raw == home {
		return strings.Replace(rendered, home, "~", 1)
	}
	return rendered
}

// resolveAndValidate expands ~ and verifies the path exists and is a
// directory. Symlinks are followed (Stat, not Lstat).
func resolveAndValidate(p string) (string, error) {
	expanded, err := expandTilde(p)
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return "", fmt.Errorf("resolve %q: %w", p, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("%s: %w", abs, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", abs)
	}
	return abs, nil
}

func expandTilde(p string) (string, error) {
	if p == "" || p[0] != '~' {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if p == "~" {
		return home, nil
	}
	if len(p) > 1 && (p[1] == '/' || p[1] == filepath.Separator) {
		return filepath.Join(home, p[2:]), nil
	}
	return "", fmt.Errorf("unsupported ~user form: %q", p)
}
