package tui

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/howells/monogrove/internal/analyzer"
	"github.com/howells/monogrove/internal/scanner"
)

// crowdedModel has more packages, versions and projects than any window shows.
func crowdedModel(width, height int) Model {
	m := testWorkspaceModel()
	m.width, m.height = width, height
	m.spreads = nil
	for i := range 40 {
		spread := analyzer.PackageSpread{
			Name: fmt.Sprintf("package-%02d", i), LatestVersion: "9.0.0", WorstSeverity: scanner.Major,
		}
		for major := range 8 {
			usage := analyzer.VersionUsage{Version: fmt.Sprintf("%d.0.0", major), Severity: scanner.Major}
			for p := range 3 {
				usage.Projects = append(usage.Projects, fmt.Sprintf("project-%d-%d", major, p))
			}
			spread.VersionSpread = append(spread.VersionSpread, usage)
			spread.ProjectCount += 3
		}
		m.spreads = append(m.spreads, spread)
	}
	m.buildFilteredItems()
	return m
}

// Twelve rows are the fewest that hold the title, a banner, a warning, one
// package and the key hints.
func TestViewFitsEveryWindowAndKeepsTheFocusedRow(t *testing.T) {
	notices := []string{"", "made 1 update"}
	gaps := [][]scanner.GraphCoverage{nil, {{Project: "project-1-1", Status: scanner.CoverageMissing}}}

	for _, width := range []int{40, 66, 99, 100, 200} {
		for _, height := range []int{12, 13, 15, 18, 21, 22, 23, 24, 30, 34, 60} {
			for b := range notices {
				m := crowdedModel(width, height)
				m.notice, m.gaps = notices[b], gaps[b]
				for _, step := range []int{1, -1} {
					for range m.filteredItems {
						m.cursor = min(max(m.cursor+step, 0), len(m.filteredItems)-1)
						m.ensureVisible()

						view := m.View()
						lines := strings.Split(view, "\n")
						if len(lines) > height {
							t.Fatalf("%dx%d: %d lines", width, height, len(lines))
						}
						if !strings.Contains(lines[0], "Monogrove") {
							t.Fatalf("%dx%d: no title:\n%s", width, height, view)
						}
						if !strings.Contains(lines[len(lines)-1], "navigate") {
							t.Fatalf("%dx%d: no key hints on the last line:\n%s", width, height, view)
						}
						if focused := "▌ ● " + m.filteredItems[m.cursor].key; !strings.Contains(view, focused) {
							t.Fatalf("%dx%d: focused row %q is off screen:\n%s", width, height, focused, view)
						}
					}
				}
			}
		}
	}
}

func TestFolderAndTotalsEachTakeOneLine(t *testing.T) {
	for _, width := range []int{40, 66, 100, 128} {
		m := crowdedModel(width, 30)
		m.rootDir = "/srv/" + strings.Repeat("long-folder-name/", 12)
		m.stats = analyzer.OverallStats{TotalProjects: 149, MajorCount: 1087, CriticalCount: 213}
		lines := strings.Split(m.View(), "\n")
		if !strings.Contains(lines[0], "/srv/long") || !strings.Contains(lines[0], "ready") {
			t.Errorf("%d columns: title is %q", width, lines[0])
		}
		if !strings.Contains(lines[2], "149 projects") || !strings.Contains(lines[3], "outdated]") {
			t.Errorf("%d columns: totals wrap:\n%s\n%s", width, lines[2], lines[3])
		}
		if got := lipgloss.Width(lines[0]); got > width {
			t.Errorf("%d columns: title is %d wide", width, got)
		}
	}
}

func TestDetailSaysWhatItLeavesOut(t *testing.T) {
	// All 24 projects fit in a tall window, and none are said to be hidden.
	if view := crowdedModel(128, 60).View(); strings.Contains(view, "more") {
		t.Fatalf("a tall window hides something:\n%s", view)
	}
	// 30 rows leave room for 13 projects: 12, and a count of the other 12.
	view := crowdedModel(128, 30).View()
	if !strings.Contains(view, "…and 12 more") {
		t.Fatalf("no count of the hidden projects:\n%s", view)
	}
}

func TestHelpAndPickerFitAStandardTerminal(t *testing.T) {
	m := testWorkspaceModel()
	m.width, m.height, m.phase = 80, 24, ShowingHelp
	help := m.View()
	if got := lipgloss.Height(help); got > 24 || !strings.Contains(help, "any key") {
		t.Fatalf("help is %d lines:\n%s", got, help)
	}
	if got := lipgloss.Width(help); got > 80 {
		t.Fatalf("help is %d columns wide", got)
	}

	m.phase, m.showUpdatePicker = Ready, true
	m.updatePickerMsg = "Select at least one project"
	for i := range 30 {
		m.updateChoices = append(m.updateChoices, updateTarget{projectName: fmt.Sprint(i), severity: scanner.Major})
	}
	for _, height := range []int{15, 18, 24, 40} {
		m.height = height
		if got := lipgloss.Height(m.View()); got > height {
			t.Fatalf("picker is %d lines in a %d-row window:\n%s", got, height, m.View())
		}
	}
}

// Nothing fits in a window this small, but drawing it mustn't fail.
func TestATinyWindowDoesNotStopTheApp(t *testing.T) {
	m := testWorkspaceModel()
	for height := range 4 {
		m.width, m.height = 80, height
		for _, phase := range []Phase{Ready, ShowingHelp} {
			m.phase, m.showUpdatePicker = phase, false
			m.View()
		}
		m.phase, m.showUpdatePicker = Ready, true
		m.View()
	}
}

func TestSecurityLabelsUseTheAdvisoryRating(t *testing.T) {
	m := testWorkspaceModel()
	m.width, m.height = 128, 30
	m.stats = analyzer.OverallStats{TotalProjects: 1, TotalDeps: 1, CriticalCount: 1}
	spread := &m.spreads[0]
	spread.WorstSeverity, spread.Security = scanner.Critical, "HIGH"
	spread.VersionSpread[0].Severity, spread.VersionSpread[0].Security = scanner.Critical, "HIGH"

	view := m.View()
	if strings.Contains(view, "critical") {
		t.Fatalf("a HIGH advisory is shown as critical:\n%s", view)
	}
	for _, want := range []string{"1 vulnerable", "◆ high", "1 project · 1 version"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "1 versions") || strings.Contains(view, "1 projects") {
		t.Fatalf("wrong plural:\n%s", view)
	}
}

func TestUpdatePickerLeavesOutPackagesWithNoKnownUpdate(t *testing.T) {
	m := testWorkspaceModel()
	m.scanResult.Projects[0].Dependencies[0].Severity = scanner.Unknown
	if targets := m.outdatedPackageTargets("next"); len(targets) != 0 {
		t.Fatalf("offered %+v", targets)
	}
}

func TestTruncateCountsCellsNotBytes(t *testing.T) {
	for _, test := range []struct {
		in   string
		n    int
		want string
	}{{"café", 4, "café"}, {"cafés-et-thés", 6, "cafés…"}, {"日本語", 5, "日本…"}, {"abc", 0, ""}} {
		got := truncate(test.in, test.n)
		if got != test.want || !utf8.ValidString(got) {
			t.Errorf("truncate(%q, %d) = %q, want %q", test.in, test.n, got, test.want)
		}
	}
}
