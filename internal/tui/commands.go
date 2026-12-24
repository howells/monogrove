package tui

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/charmbracelet/bubbletea"
	"github.com/howells/monogrove/internal/advisory"
	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
)

// pulseTickMsg is sent every 600ms while a non-Ready phase is active. It
// flips the status pill dot between filled and hollow to make "thinking"
// states visible without resorting to a spinner glyph.
type pulseTickMsg struct{}

const pulseInterval = 600 * time.Millisecond

func pulseTick() tea.Cmd {
	return tea.Tick(pulseInterval, func(time.Time) tea.Msg { return pulseTickMsg{} })
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(m.doScan(), pulseTick())
}

// doScan returns a command that scans the filesystem in the background.
func (m Model) doScan() tea.Cmd {
	// tea.Cmd is a function that returns a tea.Msg.
	// The framework runs this in a goroutine automatically.
	s := m.scanner
	return func() tea.Msg {
		result, err := s.Scan()
		return scanDoneMsg{result: result, err: err}
	}
}

func (m *Model) startFetch() tea.Cmd {
	names := m.packageNames()
	progress := make(chan fetchProgressMsg, 100)
	m.fetchProgress = progress
	m.progressDone = 0
	m.progressTotal = len(names)
	m.statusMsg = fmt.Sprintf("Fetching latest versions: 0/%d packages", len(names))

	reg := m.registry
	adv := m.advisory
	scan := m.scanResult
	fetchCmd := func() tea.Msg {
		ctx := context.Background()
		graph := scanner.ResolvedGraph(scan.Projects)
		reg.UseRegistries(registry.PackageRegistries(scan.Projects, graph.Nodes))
		advisoryNames := names
		var advisorySkips map[string]error
		if adv != nil {
			// Match the desktop/CLI privacy boundary: an authenticated or custom
			// registry may contain private package names, so do not send those names
			// to the public OSV service merely because the TUI is in use.
			advisoryNames, advisorySkips = groveapp.AdvisoryPackageNames(scan, reg.AdvisoryLookupSkipReason)
		}
		var (
			result    *registry.FetchManyResult
			advResult *advisory.FetchManyResult
			err       error
			advErr    error
			wg        sync.WaitGroup
		)
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err = reg.FetchMany(ctx, names, func(done, total int) {
				progress <- fetchProgressMsg{done: done, total: total}
			})
		}()
		if adv != nil {
			wg.Add(1)
			go func() {
				defer wg.Done()
				advResult, advErr = adv.FetchMany(ctx, advisoryNames, nil)
			}()
		}
		wg.Wait()
		close(progress)
		if result == nil {
			return fetchDoneMsg{err: err}
		}
		msg := fetchDoneMsg{
			data:          result.Packages,
			errors:        result.Errors,
			advisorySkips: advisorySkips,
			gaps:          scanner.Gaps(graph.Coverage),
			err:           err,
		}
		if advResult != nil {
			msg.advisoryData = advResult.Advisories
			msg.advisoryErrors = advResult.Errors
		}
		_ = advErr
		return msg
	}

	return tea.Batch(fetchCmd, waitForFetchProgress(progress))
}

func (m Model) packageNames() []string {
	return groveapp.PackageNames(m.scanResult)
}

func waitForFetchProgress(progress <-chan fetchProgressMsg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-progress
		if !ok {
			return nil
		}
		return msg
	}
}

// Update handles all events and messages. This is the heart of the app.
// Every keypress, every async completion, every window resize comes through here.
//
// It returns the updated model and optionally a command to run next.
// IMPORTANT: In Go, this returns a NEW model value. Bubbletea models are
