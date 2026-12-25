package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/howells/monogrove/internal/analyzer"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
	"github.com/muesli/termenv"
)

// testWorkspaceModel returns a minimal model with a single outdated package
// focused. Used by keybinding tests.
func testWorkspaceModel() Model {
	model := NewModel("/tmp/sites")
	model.phase = Ready
	model.scanResult = &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Name:           "demo",
				Path:           "/tmp/sites/demo",
				PackageManager: scanner.NPM,
				Dependencies: []scanner.Dependency{
					{Name: "next", Current: "15.0.0", Latest: "16.0.0", Severity: scanner.Major},
				},
			},
		},
	}
	model.spreads = []analyzer.PackageSpread{
		{
			Name:          "next",
			LatestVersion: "16.0.0",
			ProjectCount:  1,
			WorstSeverity: scanner.Major,
			VersionSpread: []analyzer.VersionUsage{
				{Version: "15.0.0", Projects: []string{"demo"}, Severity: scanner.Major},
			},
		},
	}
	model.buildFilteredItems()
	return model
}

func TestFetchStatusSeparatesPrivacySkipsFromFailures(t *testing.T) {
	t.Parallel()

	model := NewModel("/tmp/sites")
	model.phase = Fetching
	model.scanResult = &scanner.ScanResult{}

	updated, _ := model.Update(fetchDoneMsg{
		data:           map[string]*registry.PackageInfo{},
		errors:         map[string]error{"registry": context.DeadlineExceeded},
		advisoryErrors: map[string]error{"osv-one": context.DeadlineExceeded, "osv-two": context.DeadlineExceeded},
		advisorySkips:  map[string]error{"private": registry.ErrAdvisoryAuthenticatedRegistry},
	})
	got := updated.(Model).statusMsg
	want := "1 registry lookup failed · 2 security lookups failed · 1 security check skipped for privacy"
	if got != want {
		t.Fatalf("statusMsg = %q, want %q", got, want)
	}
}

func TestColorProfileFollowsExplicitTerminalEnvironment(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		env      map[string]string
		want     termenv.Profile
		explicit bool
	}{
		{name: "Ghostty", env: map[string]string{"TERM": "xterm-ghostty"}, want: termenv.TrueColor, explicit: true},
		{name: "true color", env: map[string]string{"COLORTERM": "truecolor"}, want: termenv.TrueColor, explicit: true},
		{name: "ANSI 256", env: map[string]string{"TERM": "xterm-256color"}, want: termenv.ANSI256, explicit: true},
		{name: "NO_COLOR wins", env: map[string]string{"TERM": "xterm-ghostty", "NO_COLOR": "1"}, want: termenv.Ascii, explicit: true},
		{name: "unknown terminal", env: map[string]string{"TERM": "dumb"}, want: termenv.Ascii, explicit: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			profile, explicit := colorProfileForEnvironment(func(key string) string {
				return tt.env[key]
			})
			if profile != tt.want || explicit != tt.explicit {
				t.Fatalf("profile = %v, explicit = %v; want %v, %v", profile, explicit, tt.want, tt.explicit)
			}
		})
	}
}

func TestWorkspaceSidebarWidthIsBalancedAndBounded(t *testing.T) {
	t.Parallel()

	tests := []struct{ total, want int }{
		{total: 100, want: 50},
		{total: 120, want: 60},
		{total: 165, want: 72},
		{total: 220, want: 72},
	}
	for _, tt := range tests {
		if got := workspaceSidebarWidth(tt.total); got != tt.want {
			t.Fatalf("workspaceSidebarWidth(%d) = %d, want %d", tt.total, got, tt.want)
		}
	}
}

func TestFormatCountUsesThousandsSeparators(t *testing.T) {
	t.Parallel()

	tests := map[int]string{0: "0", 999: "999", 1000: "1,000", 12619: "12,619"}
	for value, want := range tests {
		if got := formatCount(value); got != want {
			t.Fatalf("formatCount(%d) = %q, want %q", value, got, want)
		}
	}
}

func TestBuildFilteredItemsSortsByProjectCount(t *testing.T) {
	t.Parallel()

	model := NewModel("/tmp/sites")
	model.phase = Ready
	model.scanResult = &scanner.ScanResult{}
	model.scope = ScopeOutdated
	model.spreads = []analyzer.PackageSpread{
		{Name: "next", ProjectCount: 1, WorstSeverity: scanner.Major},
		{Name: "typescript", ProjectCount: 3, WorstSeverity: scanner.Patch},
		{Name: "react", ProjectCount: 3, WorstSeverity: scanner.Minor},
	}

	model.buildFilteredItems()

	got := []string{model.filteredItems[0].key, model.filteredItems[1].key, model.filteredItems[2].key}
	want := []string{"react", "typescript", "next"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("filteredItems[%d] = %q, want %q (full order: %v)", i, got[i], want[i], got)
		}
	}
}

func TestUppercaseUOpensUpdateAllDialog(t *testing.T) {
	t.Parallel()

	model := testWorkspaceModel()
	updated, _ := model.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("U")})
	got := updated.(Model)

	if !got.showUpdateDialog {
		t.Fatal("uppercase U did not open update dialog")
	}
	if got.updateTarget == nil || !got.updateTarget.updateAll {
		t.Fatalf("updateTarget = %+v, want updateAll target", got.updateTarget)
	}
	if got.updateTarget.projectName != "demo" {
		t.Fatalf("updateAll target project = %q, want demo", got.updateTarget.projectName)
	}
}

func TestLowercaseUOpensProjectPicker(t *testing.T) {
	t.Parallel()

	model := testWorkspaceModel()
	updated, _ := model.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("u")})
	got := updated.(Model)

	if !got.showUpdatePicker {
		t.Fatal("lowercase u should open the project picker for the focused package")
	}
	if got.showUpdateDialog {
		t.Fatal("lowercase u should not jump straight to the confirm dialog")
	}
}

func TestScopeKeysSwitchFilter(t *testing.T) {
	t.Parallel()

	model := testWorkspaceModel()
	updated, _ := model.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	got := updated.(Model)
	if got.scope != ScopeAll {
		t.Fatalf("after pressing 2, scope = %v, want ScopeAll", got.scope)
	}
	updated, _ = got.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	got = updated.(Model)
	if got.scope != ScopeInternal {
		t.Fatalf("after pressing 3, scope = %v, want ScopeInternal", got.scope)
	}
}

func TestEnterOpensUpdatePicker(t *testing.T) {
	t.Parallel()

	model := testWorkspaceModel()
	updated, _ := model.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)
	if !got.showUpdatePicker {
		t.Fatal("enter should open the project picker for the focused package")
	}
}

func TestTabCyclesScopeForward(t *testing.T) {
	t.Parallel()

	model := testWorkspaceModel()
	if model.scope != ScopeOutdated {
		t.Fatalf("starting scope = %v, want ScopeOutdated", model.scope)
	}
	updated, _ := model.handleKey(tea.KeyMsg{Type: tea.KeyTab})
	got := updated.(Model)
	if got.scope != ScopeAll {
		t.Fatalf("after tab, scope = %v, want ScopeAll", got.scope)
	}
	updated, _ = got.handleKey(tea.KeyMsg{Type: tea.KeyTab})
	got = updated.(Model)
	if got.scope != ScopeInternal {
		t.Fatalf("after second tab, scope = %v, want ScopeInternal", got.scope)
	}
	updated, _ = got.handleKey(tea.KeyMsg{Type: tea.KeyTab})
	got = updated.(Model)
	if got.scope != ScopeOutdated {
		t.Fatalf("third tab should wrap back, scope = %v, want ScopeOutdated", got.scope)
	}
}

func TestShiftTabCyclesScopeBackward(t *testing.T) {
	t.Parallel()

	model := testWorkspaceModel()
	updated, _ := model.handleKey(tea.KeyMsg{Type: tea.KeyShiftTab})
	got := updated.(Model)
	if got.scope != ScopeInternal {
		t.Fatalf("after shift+tab from Outdated, scope = %v, want ScopeInternal", got.scope)
	}
}

func TestPackageUpdateOpensOutdatedProjectPicker(t *testing.T) {
	t.Parallel()

	model := NewModel("/tmp/sites")
	model.phase = Ready
	model.cursor = 0
	model.filteredItems = []listItem{{key: "@howells/lint", primary: "@howells/lint"}}
	model.scanResult = &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Name:           "current-project",
				Path:           "/tmp/sites/current-project",
				PackageManager: scanner.PNPM,
				Dependencies: []scanner.Dependency{
					{Name: "@howells/lint", Current: "0.1.3", Latest: "0.1.3", Severity: scanner.Current},
				},
			},
			{
				Name:           "patch-project",
				Path:           "/tmp/sites/patch-project",
				PackageManager: scanner.PNPM,
				Dependencies: []scanner.Dependency{
					{Name: "@howells/lint", Current: "0.1.1", Latest: "0.1.3", Severity: scanner.Patch},
				},
			},
			{
				Name:           "major-project",
				Path:           "/tmp/sites/major-project",
				PackageManager: scanner.NPM,
				Dependencies: []scanner.Dependency{
					{Name: "@howells/lint", Current: "0.0.1", Latest: "0.1.3", Severity: scanner.Major},
				},
			},
		},
	}

	updated, _ := model.initiateUpdate(false)

	if !updated.showUpdatePicker {
		t.Fatal("expected project picker for outdated package")
	}
	if len(updated.updateChoices) != 2 {
		t.Fatalf("updateChoices length = %d, want 2", len(updated.updateChoices))
	}
	if updated.updateChoices[0].projectName != "major-project" {
		t.Fatalf("first projectName = %q, want major-project", updated.updateChoices[0].projectName)
	}
	if updated.updateChoices[1].projectName != "patch-project" {
		t.Fatalf("second projectName = %q, want patch-project", updated.updateChoices[1].projectName)
	}
	if !updated.selectedUpdates[0] || !updated.selectedUpdates[1] {
		t.Fatal("all outdated projects should be selected by default")
	}
}

func TestUpdatePickerCanSelectSubsetAndConfirm(t *testing.T) {
	t.Parallel()

	model := NewModel("/tmp/sites")
	model.showUpdatePicker = true
	model.updateChoices = []updateTarget{
		{projectName: "major-project", packageName: "@howells/lint", oldVersion: "0.0.1", newVersion: "0.1.3", severity: scanner.Major, pm: scanner.NPM},
		{projectName: "patch-project", packageName: "@howells/lint", oldVersion: "0.1.1", newVersion: "0.1.3", severity: scanner.Patch, pm: scanner.PNPM},
	}
	model.selectedUpdates = map[int]bool{0: true, 1: true}
	model.updateCursor = 1

	updatedModel, _ := model.handleUpdatePickerKey(" ")
	updated := updatedModel.(Model)
	updatedModel, _ = updated.handleUpdatePickerKey("enter")
	updated = updatedModel.(Model)

	if updated.showUpdatePicker {
		t.Fatal("picker should close after confirming a non-empty selection")
	}
	if !updated.showUpdateDialog {
		t.Fatal("batch confirmation dialog did not open")
	}
	if len(updated.pendingUpdates) != 1 {
		t.Fatalf("pendingUpdates length = %d, want 1", len(updated.pendingUpdates))
	}
	if updated.pendingUpdates[0].projectName != "major-project" {
		t.Fatalf("pending project = %q, want major-project", updated.pendingUpdates[0].projectName)
	}
}

func TestUpdatePickerRequiresSelection(t *testing.T) {
	t.Parallel()

	model := NewModel("/tmp/sites")
	model.showUpdatePicker = true
	model.updateChoices = []updateTarget{
		{projectName: "major-project", packageName: "@howells/lint", oldVersion: "0.0.1", newVersion: "0.1.3", severity: scanner.Major, pm: scanner.NPM},
	}
	model.selectedUpdates = map[int]bool{0: false}

	updatedModel, _ := model.handleUpdatePickerKey("enter")
	updated := updatedModel.(Model)

	if !updated.showUpdatePicker {
		t.Fatal("picker should remain open when no projects are selected")
	}
	if updated.showUpdateDialog {
		t.Fatal("confirmation dialog opened without a selection")
	}
	if !strings.Contains(updated.renderUpdatePicker(), "Select at least one project") {
		t.Fatalf("picker did not render validation message:\n%s", updated.renderUpdatePicker())
	}
}

func TestUpdatePickerScrollsLargeProjectLists(t *testing.T) {
	t.Parallel()

	model := NewModel("/tmp/sites")
	model.height = 18
	model.showUpdatePicker = true
	for i := 0; i < 20; i++ {
		model.updateChoices = append(model.updateChoices, updateTarget{
			projectName: "project-" + string(rune('a'+i)),
			packageName: "typescript",
			oldVersion:  "5.0.0",
			newVersion:  "6.0.3",
			severity:    scanner.Major,
			pm:          scanner.PNPM,
		})
		model.selectedUpdates[i] = true
	}
	model.updateCursor = 12
	model.ensureUpdatePickerVisible()

	rendered := model.renderUpdatePicker()

	if model.updateScroll == 0 {
		t.Fatal("updateScroll stayed at 0 after moving below the picker viewport")
	}
	if !strings.Contains(rendered, "showing") || !strings.Contains(rendered, "of 20") {
		t.Fatalf("picker did not render scroll indicator:\n%s", rendered)
	}
}

func TestUpdatePickerRendersProjectChoices(t *testing.T) {
	t.Parallel()

	model := NewModel("/tmp/sites")
	model.showUpdatePicker = true
	model.updateChoices = []updateTarget{
		{projectName: "major-project", packageName: "@howells/lint", oldVersion: "0.0.1", newVersion: "0.1.3", severity: scanner.Major, pm: scanner.NPM},
		{projectName: "patch-project", packageName: "@howells/lint", oldVersion: "0.1.1", newVersion: "0.1.3", severity: scanner.Patch, pm: scanner.PNPM},
	}
	model.selectedUpdates = map[int]bool{0: true, 1: false}

	rendered := model.renderUpdatePicker()

	if !strings.Contains(rendered, "update @howells/lint in which projects?") {
		t.Fatalf("picker title missing:\n%s", rendered)
	}
	if !strings.Contains(rendered, "[x]") || !strings.Contains(rendered, "[ ]") {
		t.Fatalf("picker choices missing checked state:\n%s", rendered)
	}
	if !strings.Contains(rendered, "major-project") || !strings.Contains(rendered, "patch-project") {
		t.Fatalf("picker missing project names:\n%s", rendered)
	}
}

func TestBatchUpdateDialogSummarizesSelectedProjects(t *testing.T) {
	t.Parallel()

	model := NewModel("/tmp/sites")
	model.pendingUpdates = []updateTarget{
		{projectName: "major-project", packageName: "@howells/lint", oldVersion: "0.0.1", newVersion: "0.1.3", severity: scanner.Major, pm: scanner.NPM},
		{projectName: "patch-project", packageName: "@howells/lint", oldVersion: "0.1.1", newVersion: "0.1.3", severity: scanner.Patch, pm: scanner.PNPM},
	}

	rendered := model.renderUpdateDialog()

	if !strings.Contains(rendered, "update @howells/lint in 2 projects?") {
		t.Fatalf("batch dialog title missing:\n%s", rendered)
	}
	if !strings.Contains(rendered, "major-project") || !strings.Contains(rendered, "patch-project") {
		t.Fatalf("batch dialog project list missing:\n%s", rendered)
	}
	if !strings.Contains(rendered, "0.0.1 → 0.1.3") || !strings.Contains(rendered, "0.1.1 → 0.1.3") {
		t.Fatalf("batch dialog versions missing:\n%s", rendered)
	}
}

func TestFirstOutdatedPackageTargetKeepsHighestSeverity(t *testing.T) {
	t.Parallel()

	model := NewModel("/tmp/sites")
	model.scanResult = &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Name:           "patch-project",
				Path:           "/tmp/sites/patch-project",
				PackageManager: scanner.PNPM,
				Dependencies: []scanner.Dependency{
					{Name: "@howells/lint", Current: "0.1.1", Latest: "0.1.3", Severity: scanner.Patch},
				},
			},
			{
				Name:           "major-project",
				Path:           "/tmp/sites/major-project",
				PackageManager: scanner.NPM,
				Dependencies: []scanner.Dependency{
					{Name: "@howells/lint", Current: "0.0.1", Latest: "0.1.3", Severity: scanner.Major},
				},
			},
		},
	}

	target := model.firstOutdatedPackageTarget("@howells/lint")
	if target == nil {
		t.Fatal("target was nil")
	}
	if target.projectName != "major-project" {
		t.Fatalf("projectName = %q, want major-project", target.projectName)
	}
	if target.oldVersion != "0.0.1" || target.newVersion != "0.1.3" {
		t.Fatalf("versions = %s -> %s, want 0.0.1 -> 0.1.3",
			target.oldVersion,
			target.newVersion,
		)
	}
	if target.severity != scanner.Major {
		t.Fatalf("severity = %v, want major", target.severity)
	}
}

func TestPackageUpdateSkipsCurrentPackages(t *testing.T) {
	t.Parallel()

	model := NewModel("/tmp/sites")
	model.phase = Ready
	model.cursor = 0
	model.filteredItems = []listItem{{key: "@howells/lint", primary: "@howells/lint"}}
	model.scanResult = &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Name:           "current-project",
				Path:           "/tmp/sites/current-project",
				PackageManager: scanner.PNPM,
				Dependencies: []scanner.Dependency{
					{Name: "@howells/lint", Current: "0.1.3", Latest: "0.1.3", Severity: scanner.Current},
				},
			},
		},
	}

	updated, _ := model.initiateUpdate(false)

	if updated.showUpdateDialog {
		t.Fatal("current package opened update dialog")
	}
	if !strings.Contains(updated.statusMsg, "already up to date everywhere") {
		t.Fatalf("statusMsg = %q, want already up to date message", updated.statusMsg)
	}
}

func TestUpdateDialogUsesTargetSeverity(t *testing.T) {
	t.Parallel()

	model := NewModel("/tmp/sites")
	model.showUpdateDialog = true
	model.updateTarget = &updateTarget{
		projectName: "old-project",
		packageName: "@howells/lint",
		oldVersion:  "0.1.1",
		newVersion:  "0.1.3",
		severity:    scanner.Patch,
		pm:          scanner.PNPM,
	}

	rendered := model.renderUpdateDialog()

	if !strings.Contains(rendered, "0.1.1 → 0.1.3") {
		t.Fatalf("dialog did not show target versions:\n%s", rendered)
	}
	if !strings.Contains(rendered, "patch") {
		t.Fatalf("dialog did not show patch severity:\n%s", rendered)
	}
	if strings.Contains(rendered, "(major)") {
		t.Fatalf("dialog still hard-coded major severity:\n%s", rendered)
	}
}

func TestRenderUpdateProgressStatusRunning(t *testing.T) {
	t.Parallel()

	rendered := renderUpdateProgressStatus(updateProgressMsg{
		Package: "typescript",
		Project: "motif",
		Command: "pnpm add typescript@latest",
		Done:    3,
		Total:   12,
		Running: true,
	})

	for _, want := range []string{
		"Updating typescript in 12 projects",
		"[3/12 complete] Running motif",
		"Command: pnpm add typescript@latest",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("progress status missing %q:\n%s", want, rendered)
		}
	}
}

func TestRenderUpdateProgressStatusCompleted(t *testing.T) {
	t.Parallel()

	rendered := renderUpdateProgressStatus(updateProgressMsg{
		Package:     "typescript",
		Project:     "motif",
		Done:        4,
		Total:       12,
		Completed:   true,
		CompletedOK: true,
	})

	if !strings.Contains(rendered, "[4/12 complete] Last: motif ✓") {
		t.Fatalf("completed progress status missing result:\n%s", rendered)
	}
}

func TestSidebarKeepsAClearCellBeforeTheDivider(t *testing.T) {
	m := testWorkspaceModel()
	m.width, m.height = 160, 40
	m.spreads[0].WorstSeverity = scanner.Critical
	m.buildFilteredItems()

	want := workspaceSidebarWidth(m.width)
	rows := 0
	for _, line := range strings.Split(m.renderWorkspaceSplit(), "\n") {
		before, _, found := strings.Cut(line, "│")
		if !found {
			continue
		}
		rows++
		if got := lipgloss.Width(before); got != want {
			t.Fatalf("divider at column %d, want %d: %q", got, want, line)
		}
		if !strings.HasSuffix(before, " ") {
			t.Fatalf("text touches the divider: %q", line)
		}
	}
	if rows == 0 {
		t.Fatal("no divider rendered")
	}
}

func TestWorkspaceMarksProjectsThatWereNotFullyChecked(t *testing.T) {
	m := testWorkspaceModel()
	m.width, m.height = 160, 40
	clean := m.renderWorkspaceSplit()
	if strings.Contains(clean, "checked") {
		t.Fatalf("warned without a gap:\n%s", clean)
	}
	m.gaps = []scanner.GraphCoverage{{Project: "demo", Status: scanner.CoverageMissing}}
	got := m.renderWorkspaceSplit()
	for _, want := range []string{" ! 1 project not checked: no lockfile", " ! demo"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
	if got, want := strings.Count(got, "\n"), strings.Count(clean, "\n"); got != want {
		t.Fatalf("the warning changed the height: %d lines, want %d", got, want)
	}

	m.gaps = nil
	for range 100 {
		m.gaps = append(m.gaps, scanner.GraphCoverage{Status: "unsupported"}, scanner.GraphCoverage{Status: scanner.CoverageMissing})
	}
	if got, want := m.renderGapsLine(60), " ! 200 projects not fully checked, 100 with no lockfile"; got != want {
		t.Fatalf("wide warning = %q, want %q", got, want)
	}
	if got, want := m.renderGapsLine(minSidebarWidth), " ! 200 projects not fully checked"; got != want {
		t.Fatalf("narrow warning = %q, want %q", got, want)
	}
}

func TestEditorCommandPrefersVisualThenEditorThenVSCode(t *testing.T) {
	for _, test := range []struct{ visual, editor, want string }{
		{"zed --wait", "vim", "zed --wait /tmp/a b"},
		{"", "vim", "vim /tmp/a b"},
		{"", "", "code /tmp/a b"},
	} {
		t.Setenv("VISUAL", test.visual)
		t.Setenv("EDITOR", test.editor)
		if got := strings.Join(editorCommand("/tmp/a b").Args, " "); got != test.want {
			t.Errorf("VISUAL=%q EDITOR=%q: got %q, want %q", test.visual, test.editor, got, test.want)
		}
	}
}

// Two projects can share a name, so the editor must open the outdated one by
// path.
func TestEditorOpensTheOutdatedProjectWhenNamesMatch(t *testing.T) {
	t.Parallel()

	model := testWorkspaceModel()
	current := model.scanResult.Projects[0]
	current.Path = "/tmp/sites/other/demo"
	current.Dependencies = []scanner.Dependency{{Name: "next", Current: "16.0.0", Latest: "16.0.0"}}
	model.scanResult.Projects = append([]scanner.Project{current}, model.scanResult.Projects...)

	if got := model.editorProjectPath("next"); got != "/tmp/sites/demo" {
		t.Fatalf("path = %q, want /tmp/sites/demo", got)
	}
}

func TestEditorFailureShowsUntilTheNextKey(t *testing.T) {
	t.Parallel()

	sized, _ := testWorkspaceModel().Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	model, _ := sized.Update(editorClosedMsg{editor: "nope", err: errors.New("not found")})
	if view := model.View(); !strings.Contains(view, "couldn't open nope: not found") {
		t.Fatalf("view does not explain the failure:\n%s", view)
	}
	model, _ = model.Update(tea.KeyMsg{Type: tea.KeyDown})
	if strings.Contains(model.View(), "couldn't open") {
		t.Fatal("the message stayed after a key press")
	}
}

func TestUppercaseUUpdatesTheOutdatedProjectWhenNamesMatch(t *testing.T) {
	t.Parallel()

	model := testWorkspaceModel()
	current := model.scanResult.Projects[0]
	current.Path = "/tmp/sites/other/demo"
	current.PackageManager = scanner.Bun
	current.Dependencies = []scanner.Dependency{{Name: "next", Current: "16.0.0", Latest: "16.0.0"}}
	model.scanResult.Projects = append([]scanner.Project{current}, model.scanResult.Projects...)

	got, _ := model.initiateUpdate(true)
	if got.updateTarget == nil || got.updateTarget.projectPath != "/tmp/sites/demo" || got.updateTarget.pm != scanner.NPM {
		t.Fatalf("updateTarget = %+v, want npm in /tmp/sites/demo", got.updateTarget)
	}
}
