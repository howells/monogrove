package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// View renders the entire TUI to a string. This is called after every Update.
func (m Model) View() string {
	if m.width == 0 {
		return "Loading..."
	}

	var b strings.Builder

	b.WriteString(m.renderTitleRow())
	b.WriteString("\n")
	b.WriteString(dimStyle.Render(strings.Repeat("─", m.widthOrDefault())))
	b.WriteString("\n")

	if m.phase == ShowingHelp {
		b.WriteString(m.renderHelp())
		return b.String()
	}

	if m.phase == Scanning || m.phase == Fetching || m.phase == Updating {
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

	if m.showUpdateDialog && (m.updateTarget != nil || len(m.pendingUpdates) > 0) {
		b.WriteString(m.renderUpdateDialog())
		return b.String()
	}

	if banner := m.renderUpdateBanner(); banner != "" {
		b.WriteString(banner)
		b.WriteString("\n\n")
	}

	b.WriteString(m.renderWorkspace())

	b.WriteString("\n")
	b.WriteString(helpStyle.Render(m.renderHelpBar()))

	return b.String()
}

func (m Model) widthOrDefault() int {
	if m.width <= 0 {
		return 80
	}
	return m.width
}

// renderTitleRow paints the top line: "monogrove" mark on the left, status
// pill right-aligned. The two are separated by `lipgloss.PlaceHorizontal` so
// the pill always lands at the right edge regardless of terminal width.
func (m Model) renderTitleRow() string {
	left := titleStyle.Render("Monogrove")
	right := m.renderStatusPill()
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

// renderUpdateBanner shows update results inline at the top of the workspace.
// Quiet rule, not a colored box.
func (m Model) renderUpdateBanner() string {
	if len(m.updateResults) > 0 {
		successes := 0
		for _, r := range m.updateResults {
			if r.Success {
				successes++
			}
		}
		if successes == len(m.updateResults) {
			return successStyle.Render(" ● updated " + countLabel(successes, "project", "projects"))
		}
		return errorStyle.Render(fmt.Sprintf(" ● updated %d/%d projects", successes, len(m.updateResults)))
	}
	if m.updateResult != nil {
		if m.updateResult.Success {
			return successStyle.Render(fmt.Sprintf(" ● updated %s", m.updateResult.Project))
		}
		return errorStyle.Render(fmt.Sprintf(" ● update failed: %s", m.updateResult.Error))
	}
	return ""
}
