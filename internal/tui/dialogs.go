package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/howells/monogrove/internal/scanner"
)

// renderUpdatePicker draws the list of projects to choose from after the user
// presses `u` on a package. The confirmation follows it.
func (m Model) renderUpdatePicker() string {
	if len(m.updateChoices) == 0 {
		return dialogStyle.Render(dimStyle.Render("no outdated projects found."))
	}

	packageName := m.updateChoices[0].packageName
	var b strings.Builder
	b.WriteString(fmt.Sprintf("update %s in which projects?\n\n", packageName))

	viewportHeight := m.updatePickerViewportHeight()
	start := m.updateScroll
	if start < 0 {
		start = 0
	}
	if start > len(m.updateChoices) {
		start = len(m.updateChoices)
	}
	end := start + viewportHeight
	if end > len(m.updateChoices) {
		end = len(m.updateChoices)
	}

	for i := start; i < end; i++ {
		target := m.updateChoices[i]
		prefix := " "
		if i == m.updateCursor {
			prefix = accentStyle.Render("▌")
		}
		check := dimStyle.Render("[ ]")
		if m.selectedUpdates[i] {
			check = accentBoldStyle.Render("[x]")
		}
		line := fmt.Sprintf(
			"%s %s %-22s %s → %s   %s",
			prefix,
			check,
			truncate(target.projectName, 22),
			target.oldVersion,
			target.newVersion,
			SeverityTag(scanner.SeverityLabel(target.severity, target.security)),
		)
		b.WriteString(line)
		b.WriteString("\n")
	}

	if len(m.updateChoices) > viewportHeight {
		b.WriteString(dimStyle.Render(fmt.Sprintf("  showing %d-%d of %d\n", start+1, end, len(m.updateChoices))))
	}

	if m.updatePickerMsg != "" {
		b.WriteString("\n")
		b.WriteString(errorStyle.Render(m.updatePickerMsg))
		b.WriteString("\n")
	}
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf(
		"%s toggle  %s all/none  %s confirm  %s cancel",
		accentBoldStyle.Render("[space]"),
		accentBoldStyle.Render("[a]"),
		accentBoldStyle.Render("[enter]"),
		accentBoldStyle.Render("[esc]"),
	))

	return dialogStyle.Render(b.String())
}

// renderPlan shows every command before any of them runs.
func (m Model) renderPlan() string {
	lines := m.planLines()
	rows := m.planRows()
	end := min(m.planScroll+rows, len(lines))

	var b strings.Builder
	b.WriteString(" " + focusedTextStyle.Render(m.planTitle()) + "\n\n")
	b.WriteString(strings.Join(lines[m.planScroll:end], "\n"))
	b.WriteString("\n\n")
	b.WriteString(dimStyle.Render(strings.Join(m.wrap(" "+m.plan.Verification), "\n")) + "\n\n")
	b.WriteString(fmt.Sprintf(" %s run  %s cancel", accentBoldStyle.Render("[y]"), accentBoldStyle.Render("[n]")))
	if len(lines) > rows {
		b.WriteString(fmt.Sprintf("  %s scroll", accentBoldStyle.Render("[↑↓]")))
		b.WriteString(dimStyle.Render(fmt.Sprintf("  lines %d-%d of %d", m.planScroll+1, end, len(lines))))
	}
	return b.String()
}

func (m Model) planTitle() string {
	updates := countLabel(m.plan.Count, "command", "commands")
	if len(m.plan.ProjectScope) > 0 {
		return fmt.Sprintf("update everything in %s: %s", m.plan.ProjectScope[0], updates)
	}
	return fmt.Sprintf("update %s: %s", m.plan.Package, updates)
}

// planLines lists what changes and the command that does it, wrapped to the
// window so that no part of a command is hidden.
func (m Model) planLines() []string {
	var lines []string
	for _, target := range m.plan.Projects {
		name := target.Project
		if len(m.plan.ProjectScope) > 0 {
			name = target.Package
		}
		lines = append(lines, m.wrap(fmt.Sprintf("  %s  %s → %s", name, target.OldVersion, target.NewVersion))...)
		for _, line := range m.wrap("    " + target.Command) {
			lines = append(lines, dimStyle.Render(line))
		}
	}
	return lines
}

// planRows is how many plan lines fit. The title, rule, heading, note and keys
// take the other rows.
func (m Model) planRows() int {
	note := len(m.wrap(" " + m.plan.Verification))
	return max(m.height-chromeRows-4-note, 1)
}

// wrap breaks text to the window's width.
func (m Model) wrap(text string) []string {
	return strings.Split(ansi.Wrap(text, m.widthOrDefault()-1, ""), "\n")
}

// renderHelp draws the full-screen help. It has no border, so that all of it
// fits in 24 rows.
func (m Model) renderHelp() string {
	sections := []struct{ title, keys string }{
		{"navigation", `  ↑/k ↓/j     move up/down through packages
  pgup pgdn   jump 10 items
  tab         next scope (outdated → all → internal)
  shift+tab   previous scope
  1 2 3       jump directly to outdated / all / internal
  /           filter packages
  esc         clear the filter or close a dialog`},
		{"actions", `  enter or u  update focused package (opens project picker)
  U           update every dependency in the focused project
  o           open focused project in $VISUAL, $EDITOR or VS Code
  s           rescan projects
  r           change projects folder`},
		{"general", `  q           quit
  any key     close this help`},
	}
	parts := make([]string, 0, len(sections))
	for _, section := range sections {
		parts = append(parts, " "+focusedTextStyle.Render(section.title)+"\n"+section.keys)
	}
	return strings.Join(parts, "\n\n")
}
