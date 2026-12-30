package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/howells/monogrove/internal/desktop"
)

// View renders the entire TUI to a string. This is called after every Update.
func (m Model) View() string {
	if m.width == 0 {
		return "Loading..."
	}

	// A banner or a warning can take rows from the list between key presses.
	m.ensureVisible()

	var b strings.Builder

	b.WriteString(m.renderTitleRow())
	b.WriteString("\n")
	b.WriteString(dimStyle.Render(strings.Repeat("─", m.widthOrDefault())))
	b.WriteString("\n")

	if m.phase == ShowingHelp {
		b.WriteString(clipLines(m.renderHelp(), m.height-2))
		return b.String()
	}

	if m.phase != Ready {
		b.WriteString("\n")
		b.WriteString("  ")
		b.WriteString(m.statusMsg)
		b.WriteString("\n")
		return b.String()
	}

	if m.showUpdatePicker {
		b.WriteString(m.renderUpdatePicker())
		return b.String()
	}

	if m.plan != nil {
		b.WriteString(m.renderPlan())
		return b.String()
	}

	if banner := m.renderBanner(); banner != "" {
		b.WriteString(banner)
		b.WriteString("\n\n")
	}

	b.WriteString(clipLines(m.renderWorkspace(), m.workspaceHeight()))

	b.WriteString("\n")
	b.WriteString(helpStyle.Render(m.renderHelpBar()))

	return b.String()
}

// clipLines keeps the first n lines of s. Bubble Tea drops lines from the top of
// a view that is too tall, which would hide the title.
func clipLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	n = max(n, 1)
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}

func (m Model) widthOrDefault() int {
	if m.width <= 0 {
		return 80
	}
	return m.width
}

// renderTitleRow paints the top line, with the app name and projects folder on
// the left and the status at the right edge whatever the terminal width.
func (m Model) renderTitleRow() string {
	left := titleStyle.Render("Monogrove")
	right := m.renderStatusPill()
	if room := m.widthOrDefault() - lipgloss.Width(left) - lipgloss.Width(right) - 2; room > 0 {
		left += " " + dimStyle.Render(truncate(desktop.HomePath(m.rootDir), room))
	}
	gap := m.widthOrDefault() - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + right
}

// renderStatusPill mirrors the desktop app's titlebar pill: a colored dot
// followed by the current state in dim text. Pulses while non-Ready.
func (m Model) renderStatusPill() string {
	ready := m.phase == Ready
	dot := PulseDot(m.pulseOn, ready)
	state := "ready"
	suffix := ""
	switch m.phase {
	case Scanning:
		state = "scanning"
	case Fetching:
		state = "fetching"
		if m.progressTotal > 0 {
			suffix = fmt.Sprintf(" %d/%d", m.progressDone, m.progressTotal)
		}
	case Planning:
		state = "planning"
	case Updating:
		state = "updating"
	}
	return dot + " " + dimStyle.Render(state+suffix) + " "
}

// renderHelpBar prints the bottom keyboard shortcut row. Verbs are dim; key
// names are bracketed and accent-colored.
func (m Model) renderHelpBar() string {
	type item struct{ key, verb string }
	items := []item{
		{"↑↓", "navigate"},
		{"enter", "review"},
		{"/", "filter"},
		{"tab", "scope"},
		{"?", "help"},
		{"q", "quit"},
	}
	parts := make([]string, 0, len(items))
	for _, it := range items {
		parts = append(parts, accentBoldStyle.Render("["+it.key+"]")+dimStyle.Render(" "+it.verb))
	}
	return "  " + strings.Join(parts, dimStyle.Render("  "))
}

// renderBanner shows the current notice at the top of the workspace, in at most
// three lines.
func (m Model) renderBanner() string {
	if m.notice == "" {
		return ""
	}
	style := errorStyle
	if m.noticeIsOK {
		style = successStyle
	}
	lines := limitRows(m.wrap(" ● "+strings.Join(strings.Fields(m.notice), " ")), 3)
	for i := range lines {
		lines[i] = style.Render(lines[i])
	}
	return strings.Join(lines, "\n")
}
