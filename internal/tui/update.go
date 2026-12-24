package tui

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbletea"
	"github.com/howells/monogrove/internal/analyzer"
	"github.com/howells/monogrove/internal/scanner"
	"github.com/howells/monogrove/internal/updater"
)

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	// Window resize events — update our width/height
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	// Pulse the status pill dot while a non-Ready phase is active.
	// We only re-schedule the tick when still non-Ready; this makes the
	// pulse stop on its own once data is loaded.
	case pulseTickMsg:
		m.pulseOn = !m.pulseOn
		if m.phase == Ready {
			return m, nil
		}
		return m, pulseTick()

	// Scan completed — move to fetching phase
	case scanDoneMsg:
		if msg.err != nil {
			m.statusMsg = fmt.Sprintf("Scan error: %v", msg.err)
			return m, nil
		}
		m.scanResult = msg.result
		m.phase = Fetching
		return m, m.startFetch()

	// Registry fetch completed — analyze and switch to ready
	case fetchDoneMsg:
		if msg.err != nil {
			m.statusMsg = fmt.Sprintf("Fetch error: %v", msg.err)
			return m, nil
		}
		m.registryData = msg.data
		analyzer.Analyze(m.scanResult, m.registryData, msg.advisoryData)
		m.stats = analyzer.ComputeStats(m.scanResult)
		m.spreads = analyzer.BuildPackageSpreads(m.scanResult)
		m.gaps = msg.gaps
		m.phase = Ready
		var diagnostics []string
		if len(msg.errors) > 0 {
			diagnostics = append(diagnostics, countLabel(len(msg.errors), "registry lookup", "registry lookups")+" failed")
		}
		if len(msg.advisoryErrors) > 0 {
			diagnostics = append(diagnostics, countLabel(len(msg.advisoryErrors), "security lookup", "security lookups")+" failed")
		}
		if len(msg.advisorySkips) > 0 {
			diagnostics = append(diagnostics, countLabel(len(msg.advisorySkips), "security check", "security checks")+" skipped for privacy")
		}
		if len(diagnostics) > 0 {
			m.statusMsg = strings.Join(diagnostics, " · ")
		}
		m.buildFilteredItems()
		return m, nil

	case fetchProgressMsg:
		m.progressDone = msg.done
		m.progressTotal = msg.total
		m.statusMsg = fmt.Sprintf("Fetching latest versions: %d/%d packages", msg.done, msg.total)
		return m, waitForFetchProgress(m.fetchProgress)

	case updateProgressMsg:
		m.statusMsg = renderUpdateProgressStatus(msg)
		return m, waitForUpdateProgress(m.updateProgress)

	// Update command completed
	case updateDoneMsg:
		m.updateResult = msg.result
		m.updateResults = nil
		m.phase = Ready
		m.showUpdateDialog = false
		m.pendingUpdates = nil
		// Re-scan to reflect changes
		return m, m.doScan()

	case updateBatchDoneMsg:
		m.updateResult = nil
		m.updateResults = msg.results
		m.phase = Ready
		m.showUpdateDialog = false
		m.pendingUpdates = nil
		// Re-scan to reflect changes
		return m, m.doScan()

	// Keyboard events
	case tea.KeyMsg:
		return m.handleKey(msg)
	}

	return m, nil
}

func countLabel(count int, singular, plural string) string {
	if count == 1 {
		return fmt.Sprintf("1 %s", singular)
	}
	return fmt.Sprintf("%d %s", count, plural)
}

// handleKey processes keyboard input based on the current phase and view.
func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	// Global keys that work in any phase
	switch key {
	case "ctrl+c", "q":
		if m.filtering {
			m.filtering = false
			m.filterText = ""
			m.buildFilteredItems()
			return m, nil
		}
		if m.showUpdateDialog {
			m.showUpdateDialog = false
			m.pendingUpdates = nil
			return m, nil
		}
		if m.showUpdatePicker {
			m.closeUpdatePicker()
			return m, nil
		}
		return m, tea.Quit

	case "?":
		if !m.filtering {
			if m.phase == ShowingHelp {
				m.phase = Ready
			} else if m.phase == Ready {
				m.phase = ShowingHelp
			}
			return m, nil
		}
	}

	// During scanning/fetching, only allow quit
	if m.phase != Ready && m.phase != ShowingHelp {
		return m, nil
	}

	// Help overlay — any key dismisses it
	if m.phase == ShowingHelp {
		m.phase = Ready
		return m, nil
	}

	// Update dialog keys
	if m.showUpdateDialog {
		return m.handleUpdateDialogKey(key)
	}
	if m.showUpdatePicker {
		return m.handleUpdatePickerKey(key)
	}

	// Filter input mode
	if m.filtering {
		return m.handleFilterKey(msg)
	}

	// Normal navigation
	switch key {
	// Cycle scope chips. Tab steps forward (outdated → all → internal →
	// outdated …); shift+tab steps back. Numeric shortcuts (1/2/3) jump
	// directly to a scope. Both styles exist because tab is conventional and
	// 1/2/3 is faster when you know where you're going.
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
		m.filterText = ""
		return m, nil

	// Primary action on a package row: open the project picker.
	// `enter` and `u` are aliases — `enter` matches list-UI convention
	// ("do the thing on this row"), `u` matches the help-bar mnemonic.
	case "enter", "u":
		return m.initiateUpdate(false)

	case "U":
		return m.initiateUpdate(true)

	// Open the focused package's first outdated project in the editor.
	// The cursor is on a package, not a project, so we open the project
	// that owns the oldest outdated version.
	case "o":
		return m.openInEditor()

	case "s":
		m.phase = Scanning
		m.statusMsg = "Rescanning projects..."
		return m, tea.Batch(m.doScan(), pulseTick())

	// `r` opens the root-directory picker. The TUI quits cleanly; the
	// parent runs the picker, persists the choice, and restarts the
	// TUI with the new root. Doing it this way (quit-and-restart rather
	// than swapping models in place) keeps the TUI's per-session state
	// (filters, cursors, fetched advisories) cleanly tied to one root.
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

// handleFilterKey processes keyboard input while the filter is active.
func (m Model) handleFilterKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter", "esc":
		m.filtering = false
		return m, nil
	case "backspace":
		if len(m.filterText) > 0 {
			m.filterText = m.filterText[:len(m.filterText)-1]
			m.cursor = 0
			m.buildFilteredItems()
		}
		return m, nil
	default:
		// Only add printable characters
		if len(msg.String()) == 1 {
			m.filterText += msg.String()
			m.cursor = 0
			m.buildFilteredItems()
		}
		return m, nil
	}
}

// handleUpdateDialogKey processes keyboard input in the update confirmation dialog.
func (m Model) handleUpdateDialogKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "y":
		if len(m.pendingUpdates) > 0 {
			m.phase = Updating
			m.showUpdateDialog = false
			targets := append([]updateTarget(nil), m.pendingUpdates...)
			progress := make(chan updateProgressMsg)
			m.updateProgress = progress
			m.statusMsg = fmt.Sprintf("Preparing to update %s in %d projects...", targets[0].packageName, len(targets))
			batchCmd := func() tea.Msg {
				return updateBatchDoneMsg{results: runPackageUpdateBatch(targets, progress)}
			}
			return m, tea.Batch(batchCmd, waitForUpdateProgress(progress))
		}

		// Run the update
		m.phase = Updating
		m.showUpdateDialog = false
		target := m.updateTarget
		var (
			command updater.Command
			err     error
		)
		if target.updateAll {
			command = updater.BuildUpdateAllCommand(target.pm)
		} else {
			command, err = updater.BuildUpdateCommandForDependencySpec(target.pm, target.kind, target.packageName, target.registryName, "latest")
			if err != nil {
				m.phase = Ready
				m.statusMsg = err.Error()
				return m, nil
			}
		}
		m.statusMsg = fmt.Sprintf("Running: %s", command)

		path := target.projectPath
		return m, func() tea.Msg {
			ctx := context.Background()
			result := updater.RunUpdate(ctx, path, command)
			result.Project = target.projectName
			result.Package = target.packageName
			result.OldVersion = target.oldVersion
			result.NewVersion = target.newVersion
			return updateDoneMsg{result: result}
		}

	case "n", "esc":
		m.showUpdateDialog = false
		m.pendingUpdates = nil
		return m, nil
	}
	return m, nil
}

func (m Model) handleUpdatePickerKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "up", "k":
		if m.updateCursor > 0 {
			m.updateCursor--
		}
		m.ensureUpdatePickerVisible()
		return m, nil
	case "down", "j":
		if m.updateCursor < len(m.updateChoices)-1 {
			m.updateCursor++
		}
		m.ensureUpdatePickerVisible()
		return m, nil
	case " ":
		m.selectedUpdates[m.updateCursor] = !m.selectedUpdates[m.updateCursor]
		m.updatePickerMsg = ""
		return m, nil
	case "a":
		m.updatePickerMsg = ""
		if m.allUpdateChoicesSelected() {
			for i := range m.updateChoices {
				m.selectedUpdates[i] = false
			}
		} else {
			for i := range m.updateChoices {
				m.selectedUpdates[i] = true
			}
		}
		return m, nil
	case "enter":
		m.pendingUpdates = m.checkedUpdateTargets()
		if len(m.pendingUpdates) == 0 {
			m.updatePickerMsg = "Select at least one project to update."
			return m, nil
		}
		m.showUpdatePicker = false
		m.showUpdateDialog = true
		return m, nil
	case "esc", "n":
		m.closeUpdatePicker()
		return m, nil
	}
	return m, nil
}

// initiateUpdate starts the update flow for the focused package.
//
//   - updateAll=true: jump to the "update everything in the focused package's
//     project" path. This is the U keybinding, kept for parity with the old
//     ProjectsView shortcut even though projects aren't a top-level view now.
//   - updateAll=false (the `u` key): open the project picker. If the user has
//     pre-selected projects in the detail pane via `space`, the picker
//     respects that selection instead of defaulting to all-outdated.
func (m Model) initiateUpdate(updateAll bool) (Model, tea.Cmd) {
	if m.cursor >= len(m.filteredItems) {
		return m, nil
	}

	item := m.filteredItems[m.cursor]

	if updateAll {
		// "Update all" jumps into the first outdated project for the focused
		// package and runs the package manager's update-all command there.
		target := m.firstOutdatedPackageTarget(item.key)
		if target == nil {
			m.statusMsg = fmt.Sprintf("%s is already up to date everywhere.", item.key)
			return m, nil
		}
		for _, p := range m.scanResult.Projects {
			if p.Name == target.projectName {
				m.updateTarget = &updateTarget{
					projectName: p.Name,
					projectPath: p.Path,
					pm:          p.PackageManager,
					updateAll:   true,
				}
				m.showUpdateDialog = true
				return m, nil
			}
		}
		return m, nil
	}

	targets := m.outdatedPackageTargets(item.key)
	if len(targets) == 0 {
		m.statusMsg = fmt.Sprintf("%s is already up to date everywhere.", item.key)
		return m, nil
	}
	m.openUpdatePicker(targets)
	return m, nil
}

func (m Model) firstOutdatedPackageTarget(packageName string) *updateTarget {
	targets := m.outdatedPackageTargets(packageName)
	if len(targets) == 0 {
		return nil
	}
	return &targets[0]
}

func (m Model) outdatedPackageTargets(packageName string) []updateTarget {
	if m.scanResult == nil {
		return nil
	}

	var targets []updateTarget
	for _, p := range m.scanResult.Projects {
		for _, dep := range p.Dependencies {
			if dep.Name != packageName || dep.Severity == scanner.Current {
				continue
			}
			target := &updateTarget{
				projectName:  p.Name,
				projectPath:  p.Path,
				packageName:  dep.Name,
				registryName: dep.RegistryName,
				oldVersion:   dep.Current,
				newVersion:   dep.Latest,
				severity:     dep.Severity,
				kind:         dep.Kind,
				pm:           p.PackageManager,
			}
			targets = append(targets, *target)
		}
	}

	sort.SliceStable(targets, func(i, j int) bool {
		if targets[i].severity != targets[j].severity {
			return targets[i].severity > targets[j].severity
		}
		return targets[i].projectName < targets[j].projectName
	})

	return targets
}

func (m *Model) openUpdatePicker(targets []updateTarget) {
	m.updateChoices = targets
	m.selectedUpdates = make(map[int]bool, len(targets))
	for i := range targets {
		m.selectedUpdates[i] = true
	}
	m.updateCursor = 0
	m.updateScroll = 0
	m.pendingUpdates = nil
	m.updateTarget = nil
	m.updatePickerMsg = ""
	m.showUpdatePicker = true
	m.showUpdateDialog = false
}

func (m *Model) closeUpdatePicker() {
	m.showUpdatePicker = false
	m.updateChoices = nil
	m.selectedUpdates = make(map[int]bool)
	m.updateCursor = 0
	m.updateScroll = 0
	m.updatePickerMsg = ""
	m.pendingUpdates = nil
}

func (m *Model) ensureUpdatePickerVisible() {
	viewportHeight := m.updatePickerViewportHeight()
	if m.updateCursor < m.updateScroll {
		m.updateScroll = m.updateCursor
	}
	if m.updateCursor >= m.updateScroll+viewportHeight {
		m.updateScroll = m.updateCursor - viewportHeight + 1
	}
	if m.updateScroll < 0 {
		m.updateScroll = 0
	}
}

func (m Model) updatePickerViewportHeight() int {
	height := m.height - 12
	if height < 6 {
		height = 6
	}
	if height > 12 {
		height = 12
	}
	return height
}

func (m Model) checkedUpdateTargets() []updateTarget {
	targets := make([]updateTarget, 0, len(m.updateChoices))
	for i, target := range m.updateChoices {
		if m.selectedUpdates[i] {
			targets = append(targets, target)
		}
	}
	return targets
}

func (m Model) allUpdateChoicesSelected() bool {
	if len(m.updateChoices) == 0 {
		return false
	}
	for i := range m.updateChoices {
		if !m.selectedUpdates[i] {
			return false
		}
	}
	return true
}

func runPackageUpdateBatch(targets []updateTarget, progress chan<- updateProgressMsg) []*updater.UpdateResult {
	if progress != nil {
		defer close(progress)
	}
	ctx := context.Background()
	results := make([]*updater.UpdateResult, 0, len(targets))
	for i, target := range targets {
		command, err := updater.BuildUpdateCommandForDependencySpec(target.pm, target.kind, target.packageName, target.registryName, "latest")
		if err != nil {
			result := &updater.UpdateResult{
				Project:    target.projectName,
				Package:    target.packageName,
				OldVersion: target.oldVersion,
				NewVersion: target.newVersion,
				Success:    false,
				Error:      err.Error(),
			}
			results = append(results, result)
			sendUpdateProgress(progress, updateProgressMsg{
				Package:        target.packageName,
				Project:        target.projectName,
				Done:           i + 1,
				Total:          len(targets),
				Completed:      true,
				CompletedOK:    false,
				CompletedError: err.Error(),
			})
			continue
		}
		sendUpdateProgress(progress, updateProgressMsg{
			Package: target.packageName,
			Project: target.projectName,
			Command: command.String(),
			Done:    i,
			Total:   len(targets),
			Running: true,
		})
		result := updater.RunUpdate(ctx, target.projectPath, command)
		result.Project = target.projectName
		result.Package = target.packageName
		result.OldVersion = target.oldVersion
		result.NewVersion = target.newVersion
		results = append(results, result)
		sendUpdateProgress(progress, updateProgressMsg{
			Package:        target.packageName,
			Project:        target.projectName,
			Command:        command.String(),
			Done:           i + 1,
			Total:          len(targets),
			Completed:      true,
			CompletedOK:    result.Success,
			CompletedError: result.Error,
		})
	}
	return results
}

func sendUpdateProgress(progress chan<- updateProgressMsg, msg updateProgressMsg) {
	if progress != nil {
		progress <- msg
	}
}

func waitForUpdateProgress(progress <-chan updateProgressMsg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-progress
		if !ok {
			return nil
		}
		return msg
	}
}

func renderUpdateProgressStatus(msg updateProgressMsg) string {
	if msg.Running {
		return fmt.Sprintf(
			"Updating %s in %d projects...\n[%d/%d complete] Running %s\nCommand: %s",
			msg.Package,
			msg.Total,
			msg.Done,
			msg.Total,
			msg.Project,
			msg.Command,
		)
	}

	status := "✓"
	detail := "done"
	if !msg.CompletedOK {
		status = "✗"
		detail = msg.CompletedError
		if detail == "" {
			detail = "failed"
		}
	}

	return fmt.Sprintf(
		"Updating %s in %d projects...\n[%d/%d complete] Last: %s %s (%s)",
		msg.Package,
		msg.Total,
		msg.Done,
		msg.Total,
		msg.Project,
		status,
		detail,
	)
}

// openInEditor opens the first outdated project for the focused package in
// the user's editor. The cursor sits on a package, not a project, so we
// resolve "the project that owns the most-urgent outdated version" before
// launching.
func (m Model) openInEditor() (Model, tea.Cmd) {
	if m.cursor >= len(m.filteredItems) {
		return m, nil
	}

	item := m.filteredItems[m.cursor]
	target := m.firstOutdatedPackageTarget(item.key)
	if target == nil {
		// Nothing outdated — fall back to the first project that depends on
		// this package at all, so the key still does *something* useful when
		// the user is browsing in `all` scope.
		for _, p := range m.scanResult.Projects {
			for _, dep := range p.Dependencies {
				if dep.Name == item.key {
					return m, tea.ExecProcess(openEditorCmd(p.Path), func(err error) tea.Msg {
						return nil
					})
				}
			}
		}
		return m, nil
	}
	for _, p := range m.scanResult.Projects {
		if p.Name == target.projectName {
			return m, tea.ExecProcess(openEditorCmd(p.Path), func(err error) tea.Msg {
				return nil
			})
		}
	}
	return m, nil
}

// buildFilteredItems rebuilds the list items for the current view,
func openEditorCmd(path string) *exec.Cmd {
	return exec.Command("code", path)
}
