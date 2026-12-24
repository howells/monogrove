package tui

import (
	"fmt"
	"strings"

	"github.com/howells/monogrove/internal/updater"
)

// renderUpdateDialog draws the "are you sure?" prompt before running an
// update. Three flavors:
//
//  1. Single-package single-project (the old m.updateTarget path)
//  2. "Update all dependencies" in a project (updateAll target)
//  3. Batch update of one package across many projects (pendingUpdates)
//
// All three share the same thin-border dialog frame and lowercase headlines.
func (m Model) renderUpdateDialog() string {
	if len(m.pendingUpdates) > 0 {
		return m.renderBatchUpdateDialog()
	}

	t := m.updateTarget
	var content string
	if t.updateAll {
		cmd := updater.BuildUpdateAllCommand(t.pm)
		content = fmt.Sprintf(
			"update all dependencies in %s?\n\n"+
				"command: %s\n"+
				"package manager scripts may run.\n\n"+
				"%s yes  %s no",
			t.projectName,
			dimStyle.Render(cmd.String()),
			accentBoldStyle.Render("[y]"),
			accentBoldStyle.Render("[n]"),
		)
	} else {
		cmd, err := updater.BuildUpdateCommandForDependencySpec(t.pm, t.kind, t.packageName, t.registryName, "latest")
		if err != nil {
			return dialogStyle.Render(errorStyle.Render(err.Error()))
		}
		content = fmt.Sprintf(
			"update %s in %s?\n"+
				"%s → %s   %s\n\n"+
				"command: %s\n"+
				"package manager scripts may run.\n\n"+
				"%s yes  %s no",
			t.packageName,
			t.projectName,
			t.oldVersion,
			t.newVersion,
			SeverityTag(t.severity.String()),
			dimStyle.Render(cmd.String()),
			accentBoldStyle.Render("[y]"),
			accentBoldStyle.Render("[n]"),
		)
	}

	return dialogStyle.Render(content)
}

// renderUpdatePicker draws the project selection list. Used after the user
// presses `u` on a package — they pick which projects to update before the
// confirm dialog appears.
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
			SeverityTag(target.severity.String()),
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

// renderBatchUpdateDialog confirms a batch of project updates for a single
// package — what you get after the picker.
func (m Model) renderBatchUpdateDialog() string {
	packageName := m.pendingUpdates[0].packageName
	selectedCount := len(m.pendingUpdates)
	var b strings.Builder

	b.WriteString(fmt.Sprintf("update %s in %d projects?\n\n", packageName, selectedCount))

	for i, target := range m.pendingUpdates {
		if i >= 8 {
			b.WriteString(dimStyle.Render(fmt.Sprintf("  …and %d more\n", selectedCount-i)))
			break
		}
		b.WriteString(fmt.Sprintf(
			"  %-22s %s → %s   %s\n",
			truncate(target.projectName, 22),
			target.oldVersion,
			target.newVersion,
			SeverityTag(target.severity.String()),
		))
	}

	b.WriteString("\n")
	b.WriteString("each selected project runs its package manager command.\n")
	b.WriteString("package manager scripts may run.\n\n")
	b.WriteString(fmt.Sprintf(
		"%s yes  %s no",
		accentBoldStyle.Render("[y]"),
		accentBoldStyle.Render("[n]"),
	))

	return dialogStyle.Render(b.String())
}

// renderHelp draws the full-screen help overlay. Kept terse and aligned —
// no decorative borders inside the box.
func (m Model) renderHelp() string {
	help := `
  navigation
  ──────────
  ↑/k ↓/j     move up/down through packages
  pgup pgdn   jump 10 items
  tab         next scope (outdated → all → internal)
  shift+tab   previous scope
  1 2 3       jump directly to outdated / all / internal
  /           filter packages
  esc         close filter or dialog

  actions
  ───────
  enter or u  update focused package (opens project picker)
  U           update every dependency in the focused project
  o           open focused project in editor
  s           rescan projects
  r           change projects folder

  general
  ───────
  ?           toggle this help
  q           quit

  press any key to close`

	return dialogStyle.Render(help)
}
