package tui

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/howells/monogrove/internal/analyzer"
	"github.com/howells/monogrove/internal/scanner"
)

// splitPaneMinWidth is the terminal width below which the workspace stacks
// the detail pane below the sidebar instead of side-by-side. Picked to keep
// the sidebar's `name(28) count(4) severity(8)` columns readable with a
// reasonable detail pane on the right.
const splitPaneMinWidth = 100

const (
	minSidebarWidth = 50
	maxSidebarWidth = 72
)

// renderWorkspace is the workspace mode entry point. It picks split-pane vs
// stacked layout based on the current terminal width.
func (m Model) renderWorkspace() string {
	if m.width >= splitPaneMinWidth {
		return m.renderWorkspaceSplit()
	}
	return m.renderWorkspaceStacked()
}

// renderWorkspaceSplit renders sidebar | detail with a vertical rule.
func (m Model) renderWorkspaceSplit() string {
	height := m.workspaceContentHeight()
	sidebarWidth := workspaceSidebarWidth(m.width)
	// Fixed width, so the divider stays put whichever severities are listed.
	sidebar := lipgloss.NewStyle().Width(sidebarWidth).Render(m.renderSidebar(sidebarWidth, height))
	rule := m.renderVerticalRule(height)
	detailWidth := m.width - sidebarWidth - 1
	if detailWidth < 30 {
		detailWidth = 30
	}
	detail := m.renderDetail(detailWidth, height)
	return lipgloss.JoinHorizontal(lipgloss.Top, sidebar, rule, detail)
}

// workspaceSidebarWidth gives the two working surfaces comparable visual
// weight. The previous nominal 38-column pane was routinely widened by long
// unbounded rows, so the divider landed wherever the content happened to end.
// A clamped half-width is deterministic and keeps scoped package names useful.
func workspaceSidebarWidth(totalWidth int) int {
	width := totalWidth / 2
	if width < minSidebarWidth {
		return minSidebarWidth
	}
	if width > maxSidebarWidth {
		return maxSidebarWidth
	}
	return width
}

// renderWorkspaceStacked renders a single-column layout for narrow terminals.
// The sidebar stays at the top; the detail block follows underneath. Cursor
// movement is the same — the detail block always reflects the focused row.
func (m Model) renderWorkspaceStacked() string {
	var b strings.Builder
	width := m.width
	if width <= 0 {
		width = 80
	}
	height := m.workspaceContentHeight()
	listHeight := height / 2
	if listHeight < 5 {
		listHeight = 5
	}
	detailHeight := height - listHeight - 1
	if detailHeight < 5 {
		detailHeight = 5
	}
	b.WriteString(m.renderSidebar(width, listHeight))
	b.WriteString("\n")
	// Narrow-mode divider: a short dim rule with whitespace, not a full-width
	// line — the section header in renderDetail provides enough separation.
	b.WriteString(dimStyle.Render("  ─ ─ ─"))
	b.WriteString("\n\n")
	b.WriteString(m.renderDetail(width, detailHeight))
	return b.String()
}

// workspaceContentHeight is how many rows the workspace can take. It accounts
// for title row (1), separator (1), tab row (1), separator (1), stats line (1),
// scope chips line (1), help bar (2). That's ~8 chrome rows.
func (m Model) workspaceContentHeight() int {
	h := m.height - 9
	if h < 8 {
		h = 8
	}
	return h
}

// renderSidebar produces the left-hand package list with stats line and chips.
func (m Model) renderSidebar(width, height int) string {
	var b strings.Builder

	stats := m.renderStatsLine()
	if warning := m.renderGapsLine(width); warning != "" {
		stats += "\n" + warning
	}
	chips := m.renderScopeChips()
	b.WriteString(stats)
	b.WriteString("\n")
	b.WriteString(chips)
	b.WriteString("\n\n")

	usedRows := strings.Count(stats, "\n") + strings.Count(chips, "\n") + 3
	listHeight := height - usedRows
	if listHeight < 3 {
		listHeight = 3
	}

	if len(m.filteredItems) == 0 {
		empty := dimStyle.Render(" no packages match.")
		b.WriteString(empty)
		return b.String()
	}

	start := m.scrollY
	end := start + listHeight
	if end > len(m.filteredItems) {
		end = len(m.filteredItems)
	}
	for i := start; i < end; i++ {
		item := m.filteredItems[i]
		focused := i == m.cursor
		b.WriteString(m.renderSidebarRow(item, focused, width))
		b.WriteString("\n")
	}

	if len(m.filteredItems) > listHeight {
		b.WriteString("\n")
		b.WriteString(dimStyle.Render(fmt.Sprintf(" %d/%d", m.cursor+1, len(m.filteredItems))))
	}

	return b.String()
}

// renderSidebarRow paints one package line in the sidebar:
//
//	▌● typescript                   18  major
//
// Focused rows get a 1-cell accent left bar; everything else gets a leading
// space to keep widths aligned.
func (m Model) renderSidebarRow(item listItem, focused bool, width int) string {
	spread := m.spreadByName(item.key)
	if spread == nil {
		return ""
	}

	prefix := " "
	if focused {
		prefix = accentStyle.Render("▌")
	}

	severity := spread.WorstSeverity.String()
	dot := SeverityDot(severity)
	// Everything but the name takes 22 cells: marker, dot, count, the widest
	// severity ("critical") and one clear cell before the divider. The rest
	// belongs to the most important value in the row, the package.
	nameWidth := width - 22
	if nameWidth < 18 {
		nameWidth = 18
	}
	name := truncate(spread.Name, nameWidth)
	nameText := name
	if focused {
		nameText = focusedTextStyle.Render(name)
	}
	nameText = padRight(nameText, nameWidth)
	count := fmt.Sprintf("%6s", formatCount(spread.ProjectCount))
	tag := strings.ToLower(severity)

	// Internal-ness is already visible in scoped package names and in detail.
	// Repeating INTERNAL on every row made the list read like a tag cloud.
	body := fmt.Sprintf("%s %s %s %s  %s", prefix, dot, nameText, count, dimStyle.Render(tag))
	return body
}

// renderVerticalRule draws the muted │ divider for split-pane.
func (m Model) renderVerticalRule(height int) string {
	rule := dividerStyle.Render("│")
	rows := make([]string, height)
	for i := range rows {
		rows[i] = rule
	}
	return strings.Join(rows, "\n")
}

// renderStatsLine prints the dense one-line summary that replaces the old
// rounded stat boxes:
//
//	~/Sites · 42 projects · 1238 deps · 87 outdated · 4 critical
//
// Numbers are default fg; labels and separators are dim.
func (m Model) renderStatsLine() string {
	if m.scanResult == nil {
		return dimStyle.Render(" loading projects…")
	}
	outdated := m.stats.PatchCount + m.stats.MinorCount + m.stats.MajorCount + m.stats.CriticalCount
	sep := dimStyle.Render(" · ")
	parts := []string{
		dimStyle.Render(" " + compactHomePath(m.rootDir)),
		fmt.Sprintf("%s %s", formatCount(m.stats.TotalProjects), dimStyle.Render("projects")),
		fmt.Sprintf("%s %s", formatCount(m.stats.TotalDeps), dimStyle.Render("deps")),
		fmt.Sprintf("%s %s", formatCount(outdated), dimStyle.Render("outdated")),
	}
	if m.stats.CriticalCount > 0 {
		parts = append(parts, fmt.Sprintf("%s %s", formatCount(m.stats.CriticalCount), dimStyle.Render("critical")))
	}
	return strings.Join(parts, sep)
}

// renderGapsLine warns that some projects could not be fully checked, so a
// clean list is not read as a safe one:
//
//	! 2 projects not fully checked, 1 with no lockfile
//
// The same mark precedes those projects in the detail pane.
func (m Model) renderGapsLine(width int) string {
	summary := scanner.GapSummary(m.gaps)
	if summary == "" {
		return ""
	}
	line := " " + gapMark() + " " + summary
	if lipgloss.Width(line) >= width {
		line, _, _ = strings.Cut(line, ",")
	}
	return line
}

func gapMark() string {
	return dotAmber.Render("!")
}

// renderScopeChips renders the three filter chips inline:
//
//	[outdated] all · internal
//
// The active scope is bracketed and bold; the others are dim. After the chips
// row, the filter text (if any) is shown to the right.
func (m Model) renderScopeChips() string {
	chip := func(s Scope) string {
		label := s.String()
		if s == m.scope {
			return chipActiveStyle.Render("[" + label + "]")
		}
		return chipInactiveStyle.Render(label)
	}
	parts := []string{
		" " + chip(ScopeOutdated),
		chip(ScopeAll),
		chip(ScopeInternal),
	}
	row := strings.Join(parts, dimStyle.Render(" · "))
	if m.filtering {
		row += "  " + dimStyle.Render(fmt.Sprintf("/ %s█", m.filterText))
	} else if m.filterText != "" {
		row += "  " + dimStyle.Render(fmt.Sprintf("/ %s", m.filterText))
	}
	return row
}

// renderDetail shows the version spread + projects for the focused package.
func (m Model) renderDetail(width, height int) string {
	if m.cursor >= len(m.filteredItems) || len(m.filteredItems) == 0 {
		return dimStyle.Render(" pick a package on the left.")
	}
	item := m.filteredItems[m.cursor]
	spread := m.spreadByName(item.key)
	if spread == nil {
		return dimStyle.Render(" no data for selection.")
	}

	var b strings.Builder

	// Header: name → latest, with project/version counts under it.
	header := " " + focusedTextStyle.Render(spread.Name)
	if spread.LatestVersion != "" {
		header += dimStyle.Render(fmt.Sprintf("  → %s", spread.LatestVersion))
	}
	if spread.IsInternal {
		header += "  " + dimStyle.Render("internal")
	}
	b.WriteString(header)
	b.WriteString("\n")
	b.WriteString(dimStyle.Render(fmt.Sprintf(
		" %d projects · %d versions",
		spread.ProjectCount,
		len(spread.VersionSpread),
	)))
	b.WriteString("\n\n")

	// Version spread block — bar widths normalized to the largest bucket.
	maxBar := width - 48
	if maxBar < 12 {
		maxBar = 12
	}
	if maxBar > 28 {
		maxBar = 28
	}
	maxProjects := 0
	for _, vu := range spread.VersionSpread {
		if len(vu.Projects) > maxProjects {
			maxProjects = len(vu.Projects)
		}
	}
	for _, vu := range spread.VersionSpread {
		barW := 1
		if maxProjects > 0 {
			barW = len(vu.Projects) * maxBar / maxProjects
			if barW < 1 {
				barW = 1
			}
		}
		bar := BarChart(barW, vu.Severity > scanner.Current)
		source := ""
		switch vu.Source {
		case scanner.VersionSourceLockfile:
			source = dimStyle.Render("LOCK")
		case scanner.VersionSourceManifest:
			source = dimStyle.Render("RANGE")
		}
		row := fmt.Sprintf(
			" %-10s %s %3d   %s  %s",
			truncate(vu.Version, 10),
			padRight(bar, maxBar),
			len(vu.Projects),
			SeverityTag(vu.Severity.String()),
			source,
		)
		b.WriteString(row)
		b.WriteString("\n")
	}

	// Projects block under the version spread. Sorted by severity desc, then
	// name. Purely informational — selection happens in the picker dialog.
	b.WriteString("\n")
	projects := m.detailProjects(spread)
	b.WriteString(" " + focusedTextStyle.Render("Projects"))
	b.WriteString(dimStyle.Render(fmt.Sprintf(" · %s outdated", formatCount(outdatedDetailCount(projects)))))
	b.WriteString("\n")

	maxRows := height - strings.Count(b.String(), "\n") - 2
	if maxRows < 3 {
		maxRows = 3
	}
	projectNameWidth := width - 30
	if projectNameWidth < 18 {
		projectNameWidth = 18
	}
	if projectNameWidth > 36 {
		projectNameWidth = 36
	}
	for i, p := range projects {
		if i >= maxRows {
			b.WriteString(dimStyle.Render(fmt.Sprintf(" …and %d more", len(projects)-i)))
			b.WriteString("\n")
			break
		}
		mark := " "
		if m.hasGap(p.project) {
			mark = gapMark()
		}
		row := fmt.Sprintf(
			" %s %s %-10s %s",
			mark,
			padRight(truncate(p.project, projectNameWidth), projectNameWidth),
			truncate(p.version, 10),
			SeverityTag(p.severity.String()),
		)
		b.WriteString(row)
		b.WriteString("\n")
	}

	return b.String()
}

func compactHomePath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if strings.HasPrefix(path, home+string(os.PathSeparator)) {
		return "~" + strings.TrimPrefix(path, home)
	}
	return path
}

func formatCount(value int) string {
	plain := strconv.Itoa(value)
	if len(plain) <= 3 {
		return plain
	}

	first := len(plain) % 3
	if first == 0 {
		first = 3
	}
	var b strings.Builder
	b.Grow(len(plain) + len(plain)/3)
	b.WriteString(plain[:first])
	for i := first; i < len(plain); i += 3 {
		b.WriteByte(',')
		b.WriteString(plain[i : i+3])
	}
	return b.String()
}

type detailProject struct {
	project  string
	version  string
	severity scanner.UpdateSeverity
	outdated bool
}

func (m Model) detailProjects(spread *analyzer.PackageSpread) []detailProject {
	var rows []detailProject
	for _, vu := range spread.VersionSpread {
		for _, project := range vu.Projects {
			rows = append(rows, detailProject{
				project:  project,
				version:  vu.Version,
				severity: vu.Severity,
				outdated: vu.Severity > scanner.Current,
			})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].severity != rows[j].severity {
			return rows[i].severity > rows[j].severity
		}
		return rows[i].project < rows[j].project
	})
	return rows
}

func (m Model) hasGap(project string) bool {
	return slices.ContainsFunc(m.gaps, func(gap scanner.GraphCoverage) bool { return gap.Project == project })
}

func outdatedDetailCount(rows []detailProject) int {
	n := 0
	for _, r := range rows {
		if r.outdated {
			n++
		}
	}
	return n
}

func (m Model) spreadByName(name string) *analyzer.PackageSpread {
	for i := range m.spreads {
		if m.spreads[i].Name == name {
			return &m.spreads[i]
		}
	}
	return nil
}

// truncate trims s to fit n cells, appending an ellipsis if truncated.
func truncate(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	if n <= 1 {
		return "…"
	}
	return s[:n-1] + "…"
}

// padRight pads visible string s to width n. Lipgloss-rendered strings carry
// ANSI codes, so we use lipgloss.Width to count visible cells.
func padRight(s string, n int) string {
	visible := lipgloss.Width(s)
	if visible >= n {
		return s
	}
	return s + strings.Repeat(" ", n-visible)
}
