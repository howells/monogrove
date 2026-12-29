package tui

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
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

// renderWorkspace picks the split or stacked layout from the terminal width.
func (m Model) renderWorkspace() string {
	if m.width >= splitPaneMinWidth {
		return m.renderWorkspaceSplit()
	}
	return m.renderWorkspaceStacked()
}

// renderWorkspaceSplit renders sidebar | detail with a vertical rule.
func (m Model) renderWorkspaceSplit() string {
	height := m.workspaceHeight()
	sidebarWidth := workspaceSidebarWidth(m.width)
	// Fixed width, so the divider stays put whichever severities are listed.
	sidebar := lipgloss.NewStyle().Width(sidebarWidth).Render(m.renderSidebar(sidebarWidth))
	rule := m.renderVerticalRule(height)
	detail := m.renderDetail(m.width-sidebarWidth-1, height)
	return lipgloss.JoinHorizontal(lipgloss.Top, sidebar, rule, detail)
}

// workspaceSidebarWidth is half the window, within limits. A fixed width keeps
// the divider still when rows are long and leaves room for scoped package names.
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

// renderWorkspaceStacked renders a single column for narrow terminals, with the
// sidebar at the top and the focused package's details underneath. A window too
// short for both shows only the sidebar.
func (m Model) renderWorkspaceStacked() string {
	width := m.widthOrDefault()
	sidebar := m.renderSidebar(width)
	detailHeight := m.workspaceHeight() - m.sidebarHeight() - stackedRuleRows
	if detailHeight <= 0 {
		return sidebar
	}
	// A short dim rule is enough here, because renderDetail starts with a
	// section header.
	return sidebar + "\n" + dimStyle.Render("  ─ ─ ─") + "\n\n" + m.renderDetail(width, detailHeight)
}

const (
	// chromeRows are the title, the rule under it, and the help bar with the
	// blank row above it.
	chromeRows = 4
	// stackedRuleRows are the short rule and the blank row after it.
	stackedRuleRows = 2
	// stackedMinHeight is the shortest workspace that stacks both panes.
	stackedMinHeight = 18
	// counterRows are the "12/40" position under a list that scrolls, and the
	// blank row above it.
	counterRows = 2
)

// workspaceHeight is how many rows the workspace can take.
func (m Model) workspaceHeight() int {
	height := m.height - chromeRows
	if banner := m.renderBanner(); banner != "" {
		height -= lipgloss.Height(banner) + 1 // And the blank row after it.
	}
	return max(height, 1)
}

// sidebarHeight is the sidebar's share of the workspace. A short list takes only
// the rows it needs and leaves the rest to the details.
func (m Model) sidebarHeight() int {
	height := m.workspaceHeight()
	if m.width >= splitPaneMinWidth || height < stackedMinHeight {
		return height
	}
	return min(height/2, m.sidebarHeadRows()+max(len(m.filteredItems), 1))
}

// listRows is how many packages the sidebar shows at once. Drawing and
// scrolling share it, so the focused row is always on screen.
func (m Model) listRows() int {
	rows := m.sidebarHeight() - m.sidebarHeadRows()
	if len(m.filteredItems) > rows {
		rows -= counterRows
	}
	return max(rows, 1)
}

// renderSidebarHead is everything above the package list.
func (m Model) renderSidebarHead(width int) string {
	head := truncate(m.renderStatsLine(), width) + "\n"
	if warning := m.renderGapsLine(width); warning != "" {
		head += warning + "\n"
	}
	if m.lookups != "" {
		head += " " + gapMark() + " " + truncate(m.lookups, width-4) + "\n"
	}
	return head + m.renderScopeChips() + "\n\n"
}

func (m Model) sidebarHeadRows() int {
	return strings.Count(m.renderSidebarHead(m.widthOrDefault()), "\n")
}

// renderSidebar produces the left-hand package list with stats line and chips.
func (m Model) renderSidebar(width int) string {
	var b strings.Builder
	b.WriteString(m.renderSidebarHead(width))

	if len(m.filteredItems) == 0 {
		b.WriteString(dimStyle.Render(" no packages match."))
		return b.String()
	}

	rows := m.listRows()
	end := min(m.scrollY+rows, len(m.filteredItems))
	lines := make([]string, 0, rows+counterRows)
	for i := m.scrollY; i < end; i++ {
		lines = append(lines, m.renderSidebarRow(m.filteredItems[i], i == m.cursor, width))
	}
	if len(m.filteredItems) > rows {
		lines = append(lines, "", dimStyle.Render(fmt.Sprintf(" %d/%d", m.cursor+1, len(m.filteredItems))))
	}
	b.WriteString(strings.Join(lines, "\n"))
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

	severity := scanner.SeverityLabel(spread.WorstSeverity, spread.Security)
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

	// Internal-ness is already visible in scoped package names and in detail.
	// Repeating INTERNAL on every row made the list read like a tag cloud.
	body := fmt.Sprintf("%s %s %s %s  %s", prefix, dot, nameText, count, dimStyle.Render(severity))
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

// renderStatsLine prints the one-line summary:
//
//	42 projects · 87 outdated · 4 vulnerable
//
// Outdated and vulnerable both count a package once per project using it.
// Vulnerable means a HIGH or CRITICAL advisory applies.
//
// Numbers are default fg; labels and separators are dim.
func (m Model) renderStatsLine() string {
	if m.scanResult == nil {
		return dimStyle.Render(" no projects loaded")
	}
	outdated := m.stats.PatchCount + m.stats.MinorCount + m.stats.MajorCount + m.stats.CriticalCount
	sep := dimStyle.Render(" · ")
	parts := []string{
		fmt.Sprintf(" %s %s", formatCount(m.stats.TotalProjects), dimStyle.Render(plural(m.stats.TotalProjects, "project", "projects"))),
		fmt.Sprintf("%s %s", formatCount(outdated), dimStyle.Render("outdated")),
	}
	if m.stats.CriticalCount > 0 {
		parts = append(parts, fmt.Sprintf("%s %s", formatCount(m.stats.CriticalCount), dimStyle.Render("vulnerable")))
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

	// Header: name → latest, with project/version counts under it.
	header := " " + focusedTextStyle.Render(spread.Name)
	if spread.LatestVersion != "" {
		header += dimStyle.Render(fmt.Sprintf("  → %s", spread.LatestVersion))
	}
	if spread.IsInternal {
		header += "  " + dimStyle.Render("internal")
	}
	lines := []string{
		header,
		dimStyle.Render(" " + countLabel(spread.ProjectCount, "project", "projects") +
			" · " + countLabel(len(spread.VersionSpread), "version", "versions")),
		"",
	}
	lines = append(lines, limitRows(versionRows(spread, width), height-len(lines))...)

	// The projects need a blank row, a heading and at least one row.
	if left := height - len(lines) - 2; left > 0 {
		projects := detailProjects(spread)
		lines = append(lines, "", " "+focusedTextStyle.Render("Projects")+
			dimStyle.Render(fmt.Sprintf(" · %s outdated", formatCount(outdatedDetailCount(projects)))))
		lines = append(lines, limitRows(m.projectRows(projects, width), left)...)
	}
	return strings.Join(lines, "\n")
}

// limitRows fits rows into n lines, using the last one to say how many are
// hidden.
func limitRows(rows []string, n int) []string {
	if len(rows) <= n {
		return rows
	}
	shown := max(n-1, 0)
	return append(rows[:shown:shown], dimStyle.Render(fmt.Sprintf(" …and %d more", len(rows)-shown)))
}

// versionRows draws the version spread, with bar widths relative to the version
// most projects use.
func versionRows(spread *analyzer.PackageSpread, width int) []string {
	maxBar := min(max(width-48, 12), 28)
	maxProjects := 1
	for _, vu := range spread.VersionSpread {
		maxProjects = max(maxProjects, len(vu.Projects))
	}
	rows := make([]string, 0, len(spread.VersionSpread))
	for _, vu := range spread.VersionSpread {
		barWidth := max(len(vu.Projects)*maxBar/maxProjects, 1)
		source := ""
		switch vu.Source {
		case scanner.VersionSourceLockfile:
			source = dimStyle.Render("LOCK")
		case scanner.VersionSourceManifest:
			source = dimStyle.Render("RANGE")
		}
		rows = append(rows, fmt.Sprintf(
			" %-10s %s %3d   %s  %s",
			truncate(vu.Version, 10),
			padRight(BarChart(barWidth, vu.Severity > scanner.Current), maxBar),
			len(vu.Projects),
			SeverityTag(scanner.SeverityLabel(vu.Severity, vu.Security)),
			source,
		))
	}
	return rows
}

// projectRows lists the projects using the package. They are chosen in the
// picker, not here.
func (m Model) projectRows(projects []detailProject, width int) []string {
	nameWidth := min(max(width-30, 18), 36)
	rows := make([]string, 0, len(projects))
	for _, p := range projects {
		mark := " "
		if m.hasGap(p.project) {
			mark = gapMark()
		}
		rows = append(rows, fmt.Sprintf(
			" %s %s %-10s %s",
			mark,
			padRight(truncate(p.project, nameWidth), nameWidth),
			truncate(p.version, 10),
			SeverityTag(scanner.SeverityLabel(p.severity, p.security)),
		))
	}
	return rows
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
	security string
	outdated bool
}

// detailProjects lists the projects using a package, worst severity first.
func detailProjects(spread *analyzer.PackageSpread) []detailProject {
	var rows []detailProject
	for _, vu := range spread.VersionSpread {
		for _, project := range vu.Projects {
			rows = append(rows, detailProject{
				project:  project,
				version:  vu.Version,
				severity: vu.Severity,
				security: vu.Security,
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

// truncate trims s to n cells, ending it with an ellipsis if anything was cut.
func truncate(s string, n int) string {
	return ansi.Truncate(s, n, "…")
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
