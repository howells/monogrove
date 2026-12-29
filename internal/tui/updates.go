package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/howells/monogrove/internal/desktop"
	"github.com/howells/monogrove/internal/scanner"
)

// An update goes from the picker to a plan, and runs only after the plan's
// commands have been shown. The plan comes from the same service as the Mac app
// and the command line, so it has the same checks.

// initiateUpdate starts an update of the focused package. With updateAll (the
// `U` key) it plans every update in the package's most outdated project.
// Otherwise it opens the project picker.
func (m Model) initiateUpdate(updateAll bool) (Model, tea.Cmd) {
	if m.cursor >= len(m.filteredItems) {
		return m, nil
	}
	name := m.filteredItems[m.cursor].key
	targets := m.outdatedPackageTargets(name)
	if len(targets) == 0 {
		m.notice, m.noticeIsOK = "no update is available for "+name+".", true
		return m, nil
	}
	if !updateAll {
		m.openUpdatePicker(targets)
		return m, nil
	}
	req := desktop.ProjectUpdateRequest{Projects: []string{targets[0].projectName}, Strategy: desktop.StrategyLatest}
	return m.startPlan(func(ctx context.Context) (*desktop.UpdatePlan, error) {
		return m.service.DryRunProjectUpdateAll(ctx, req)
	})
}

// outdatedPackageTargets lists the projects with an update for a package, worst
// first. It leaves out packages whose latest version isn't known, such as local
// ones that were never published.
func (m Model) outdatedPackageTargets(packageName string) []updateTarget {
	if m.scanResult == nil {
		return nil
	}

	var targets []updateTarget
	for _, p := range m.scanResult.Projects {
		for _, dep := range p.Dependencies {
			if dep.Name != packageName || dep.Severity <= scanner.Current {
				continue
			}
			targets = append(targets, updateTarget{
				projectName: p.Name,
				projectPath: p.Path,
				packageName: dep.Name,
				oldVersion:  dep.Current,
				newVersion:  dep.Latest,
				severity:    dep.Severity,
				security:    dep.SecuritySeverity,
			})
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
	m.updatePickerMsg = ""
	m.showUpdatePicker = true
}

func (m *Model) closeUpdatePicker() {
	m.showUpdatePicker = false
	m.updateChoices = nil
	m.selectedUpdates = make(map[int]bool)
	m.updateCursor = 0
	m.updateScroll = 0
	m.updatePickerMsg = ""
}

func (m Model) handleUpdatePickerKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "up", "k":
		m.updateCursor = max(m.updateCursor-1, 0)
		m.ensureUpdatePickerVisible()
	case "down", "j":
		m.updateCursor = min(m.updateCursor+1, len(m.updateChoices)-1)
		m.ensureUpdatePickerVisible()
	case " ":
		m.selectedUpdates[m.updateCursor] = !m.selectedUpdates[m.updateCursor]
		m.updatePickerMsg = ""
	case "a":
		m.updatePickerMsg = ""
		all := len(m.checkedProjects()) == len(m.updateChoices)
		for i := range m.updateChoices {
			m.selectedUpdates[i] = !all
		}
	case "enter":
		projects := m.checkedProjects()
		if len(projects) == 0 {
			m.updatePickerMsg = "Select at least one project to update."
			return m, nil
		}
		req := desktop.UpdateRequest{
			Package: m.updateChoices[0].packageName, Projects: projects, Strategy: desktop.StrategyLatest,
		}
		m.closeUpdatePicker()
		return m.startPlan(func(ctx context.Context) (*desktop.UpdatePlan, error) {
			return m.service.DryRunUpdate(ctx, req)
		})
	case "esc", "n", "q":
		m.closeUpdatePicker()
	}
	return m, nil
}

func (m *Model) ensureUpdatePickerVisible() {
	rows := m.updatePickerViewportHeight()
	if m.updateCursor < m.updateScroll {
		m.updateScroll = m.updateCursor
	}
	if m.updateCursor >= m.updateScroll+rows {
		m.updateScroll = m.updateCursor - rows + 1
	}
}

// updatePickerViewportHeight is how many projects the picker shows at once. The
// title, border, heading, position, message and keys take the other 14 rows.
func (m Model) updatePickerViewportHeight() int {
	return min(max(m.height-14, 1), 12)
}

func (m Model) checkedProjects() []string {
	var projects []string
	for i, target := range m.updateChoices {
		if m.selectedUpdates[i] {
			projects = append(projects, target.projectName)
		}
	}
	return projects
}

// startPlan works out the commands in the background, then shows them.
func (m Model) startPlan(dryRun func(context.Context) (*desktop.UpdatePlan, error)) (Model, tea.Cmd) {
	m.phase = Planning
	m.statusMsg = "Working out the commands..."
	ctx := m.ctx
	return m, tea.Batch(func() tea.Msg {
		plan, err := dryRun(ctx)
		return planDoneMsg{plan: plan, err: err}
	}, pulseTick())
}

func (m Model) showPlan(msg planDoneMsg) (tea.Model, tea.Cmd) {
	m.phase = Ready
	if msg.err != nil {
		m.showError(msg.err.Error())
		return m, nil
	}
	m.plan = msg.plan
	m.planScroll = 0
	return m, nil
}

func (m Model) handlePlanKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "up", "k":
		m.planScroll = max(m.planScroll-1, 0)
	case "down", "j":
		m.planScroll = max(min(m.planScroll+1, len(m.planLines())-m.planRows()), 0)
	case "y":
		return m.runPlan()
	case "n", "esc", "q":
		m.plan = nil
	}
	return m, nil
}

// runPlan runs exactly the plan on screen. The service refuses if any of its
// files have changed since.
func (m Model) runPlan() (tea.Model, tea.Cmd) {
	plan := m.plan
	m.plan = nil
	m.phase = Updating
	m.statusMsg = "Starting..."
	progress := make(chan updateProgressMsg)
	m.updateProgress = progress

	ctx, cancel := context.WithCancel(m.ctx)
	m.cancelUpdate = cancel
	service, jobs := m.service, m.jobs
	jobs.Add(1)
	run := func() tea.Msg {
		defer jobs.Done()
		defer cancel()
		defer close(progress)
		report := func(p desktop.UpdateProgress) { send(ctx, progress, updateProgressMsg(p)) }
		var done updateDoneMsg
		if len(plan.ProjectScope) > 0 {
			done.run, done.err = service.RunProjectUpdateAll(ctx, desktop.ProjectUpdateRequest{
				PlanID: plan.PlanID, Projects: plan.ProjectScope, Strategy: plan.Strategy,
			}, report)
		} else {
			done.run, done.err = service.RunUpdate(ctx, desktop.UpdateRequest{
				PlanID: plan.PlanID, Package: plan.Package, Projects: plan.Selection, Strategy: plan.Strategy,
			}, report)
		}
		return done
	}
	return m, tea.Batch(run, receive(progress), pulseTick())
}

// finishUpdate reports the result and scans again, or quits if the user asked to
// during the update.
func (m Model) finishUpdate(msg updateDoneMsg) (tea.Model, tea.Cmd) {
	m.cancelUpdate = nil
	if msg.err != nil {
		m.showError(msg.err.Error())
	} else {
		m.notice, m.noticeIsOK = updateSummary(msg.run), msg.run.Updated == msg.run.Count
	}
	if m.stopping {
		m.StoppedUpdate = m.notice
		return m, tea.Quit
	}
	return m, m.startLoad("Rescanning projects...")
}

// updateSummary says how many updates worked, and why the first failure failed.
func updateSummary(run *desktop.UpdateRun) string {
	if run.Updated == run.Count {
		return "made " + countLabel(run.Count, "update", "updates")
	}
	summary := fmt.Sprintf("made %d of %s", run.Updated, countLabel(run.Count, "update", "updates"))
	for _, target := range run.Projects {
		if target.Success {
			continue
		}
		summary += fmt.Sprintf(". %s in %s: %s", target.Package, target.Project, strings.TrimSpace(target.Error))
		// A failed command's error is only its exit status. The last line it
		// printed usually says more.
		output := strings.Split(strings.TrimSpace(target.Output), "\n")
		if last := strings.TrimSpace(output[len(output)-1]); last != "" {
			summary += ": " + last
		}
		break
	}
	return summary
}

func renderUpdateProgress(msg updateProgressMsg) string {
	count := fmt.Sprintf("[%d/%d]", msg.Done, msg.Total)
	if msg.Current != nil {
		return fmt.Sprintf("%s Updating %s in %s\n  %s", count, msg.Package, msg.Current.Project, msg.Current.Command)
	}
	if msg.Finished != nil && !msg.Finished.Success {
		return fmt.Sprintf("%s %s in %s failed", count, msg.Package, msg.Finished.Project)
	}
	return fmt.Sprintf("%s Updated %s", count, msg.Package)
}
