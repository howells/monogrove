package desktophost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/howells/monogrove/internal/appcast"
	"github.com/howells/monogrove/internal/config"
	"github.com/howells/monogrove/internal/desktop"
	"github.com/howells/monogrove/internal/desktopprotocol"
)

type fakeService struct {
	mu sync.Mutex

	root string

	loadStarted      chan struct{}
	loadRelease      chan struct{}
	loadOnce         sync.Once
	loadCalls        int
	loadFilters      [][]string
	ignoreLoadCancel bool

	runStarted chan struct{}
	runRelease chan struct{}
	runOnce    sync.Once

	dryRunCalls int
	marks       []string
}

func (s *fakeService) RootDir() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.root
}

func (s *fakeService) SetRootDir(root string) {
	s.mu.Lock()
	s.root = root
	s.mu.Unlock()
}

func (s *fakeService) Load(ctx context.Context, filter []string, progress func(desktop.LoadProgress)) (*desktop.Snapshot, error) {
	s.mu.Lock()
	s.loadCalls++
	s.loadFilters = append(s.loadFilters, append([]string(nil), filter...))
	s.mu.Unlock()
	if s.loadStarted != nil {
		s.loadOnce.Do(func() { close(s.loadStarted) })
	}
	if progress != nil {
		progress(desktop.LoadProgress{Done: 1, Total: 2})
		progress(desktop.LoadProgress{Done: 2, Total: 2})
	}
	if s.loadRelease != nil {
		if s.ignoreLoadCancel {
			<-s.loadRelease
		} else {
			select {
			case <-s.loadRelease:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	return &desktop.Snapshot{RootDir: s.RootDir(), ProjectFilter: append([]string(nil), filter...)}, nil
}

func (s *fakeService) StarPackage(name string, starred bool) error {
	s.marks = append(s.marks, fmt.Sprint(name, " ", starred))
	return nil
}

func (s *fakeService) MarkRepository(_ context.Context, path string, mark config.ProjectMark) (string, error) {
	s.marks = append(s.marks, path+" "+string(mark))
	return path, nil
}

func (s *fakeService) DeferRelease(_ context.Context, name, version string, _ []string, _ bool) error {
	s.marks = append(s.marks, name+" "+version)
	return nil
}

func (s *fakeService) Repositories(context.Context) ([]desktop.Repository, []string, error) {
	repository := desktop.Repository{Name: "web"}
	for _, skipped := range s.marks {
		name, _, _ := strings.Cut(skipped, " ")
		repository.Skipped = append(repository.Skipped, desktop.RepositoryUpdate{Package: name})
	}
	return []desktop.Repository{repository}, nil, nil
}

func (s *fakeService) DryRunUpdate(context.Context, desktop.UpdateRequest) (*desktop.UpdatePlan, error) {
	s.mu.Lock()
	s.dryRunCalls++
	s.mu.Unlock()
	return &desktop.UpdatePlan{PlanID: "plan"}, nil
}

func (s *fakeService) DryRunProjectUpdateAll(context.Context, desktop.ProjectUpdateRequest) (*desktop.UpdatePlan, error) {
	return &desktop.UpdatePlan{PlanID: "project-plan"}, nil
}

func (s *fakeService) RunUpdate(ctx context.Context, _ desktop.UpdateRequest, progress func(desktop.UpdateProgress)) (*desktop.UpdateRun, error) {
	if s.runStarted != nil {
		s.runOnce.Do(func() { close(s.runStarted) })
	}
	if progress != nil {
		progress(desktop.UpdateProgress{Package: "react", Done: 1, Total: 1})
	}
	if s.runRelease != nil {
		select {
		case <-s.runRelease:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &desktop.UpdateRun{Package: "react", Count: 1, Updated: 1}, nil
}

func (s *fakeService) RunProjectUpdateAll(context.Context, desktop.ProjectUpdateRequest, func(desktop.UpdateProgress)) (*desktop.UpdateRun, error) {
	return &desktop.UpdateRun{Package: "all packages"}, nil
}

func TestBootstrapTreatsMissingMalformedAndInvalidConfigAsSetup(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		load func() (*config.Config, error)
	}{
		{name: "missing", load: func() (*config.Config, error) { return nil, nil }},
		{name: "malformed", load: func() (*config.Config, error) { return nil, errors.New("malformed") }},
		{name: "invalid root", load: func() (*config.Config, error) {
			return &config.Config{RootPath: filepath.Join(t.TempDir(), "missing")}, nil
		}},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			host := New("0.3.0",
				WithConfig(tc.load, func(*config.Config) error { return nil }, func() []string { return []string{"/suggested"} }),
				WithServiceFactory(func(root string) Service { return &fakeService{root: root} }),
				WithHomebrewDetector(func() bool { return true }),
			)
			got, err := host.Handle(context.Background(), desktopprotocol.Request{
				ID: "bootstrap", Method: desktopprotocol.MethodBootstrap, Params: desktopprotocol.EmptyParams{},
			}, nil)
			if err != nil {
				t.Fatalf("bootstrap error: %v", err)
			}
			result := got.(desktopprotocol.BootstrapResult)
			if !result.NeedsSetup || result.RootDir != "" {
				t.Fatalf("bootstrap = %#v, want setup with empty root", result)
			}
			if result.ProtocolVersion != desktopprotocol.ProtocolVersion || result.HelperVersion != "0.3.0" || !result.InstalledViaHomebrew {
				t.Fatalf("bootstrap metadata = %#v", result)
			}
		})
	}
}

func TestSetRootPersistsBeforeSwitchAndIsTransactional(t *testing.T) {
	t.Parallel()
	oldRoot := t.TempDir()
	newRoot := t.TempDir()
	canonicalNewRoot, err := filepath.EvalSymlinks(newRoot)
	if err != nil {
		t.Fatal(err)
	}
	service := &fakeService{root: oldRoot}
	saveErr := errors.New("disk full")
	host := New("dev",
		WithConfig(
			func() (*config.Config, error) { return &config.Config{RootPath: oldRoot}, nil },
			func(cfg *config.Config) error {
				if cfg.RootPath != canonicalNewRoot {
					t.Fatalf("saved root = %q, want %q", cfg.RootPath, canonicalNewRoot)
				}
				if service.RootDir() != oldRoot {
					t.Fatalf("service switched before persistence")
				}
				return saveErr
			},
			nil,
		),
		WithServiceFactory(func(string) Service { return service }),
	)
	_, err = host.Handle(context.Background(), desktopprotocol.Request{
		ID: "root", Method: desktopprotocol.MethodSetRoot, Params: desktopprotocol.SetRootParams{RootDir: newRoot},
	}, nil)
	if !errors.Is(err, saveErr) {
		t.Fatalf("setRoot error = %v, want save error", err)
	}
	if got := service.RootDir(); got != oldRoot {
		t.Fatalf("root after failed persistence = %q, want %q", got, oldRoot)
	}
}

func TestRootChangeCancelsActiveLoadBeforeSwitch(t *testing.T) {
	t.Parallel()
	oldRoot := t.TempDir()
	newRoot := t.TempDir()
	canonicalNewRoot, err := filepath.EvalSymlinks(newRoot)
	if err != nil {
		t.Fatal(err)
	}
	service := &fakeService{root: oldRoot, loadStarted: make(chan struct{}), loadRelease: make(chan struct{})}
	host := testHost(t, oldRoot, service)

	loadDone := make(chan error, 1)
	go func() {
		_, err := host.Handle(context.Background(), desktopprotocol.Request{
			ID: "load", Method: desktopprotocol.MethodLoad, Params: desktopprotocol.LoadParams{},
		}, nil)
		loadDone <- err
	}()
	<-service.loadStarted

	result, err := host.Handle(context.Background(), desktopprotocol.Request{
		ID: "root", Method: desktopprotocol.MethodSetRoot, Params: desktopprotocol.SetRootParams{RootDir: newRoot},
	}, nil)
	if err != nil {
		t.Fatalf("setRoot error: %v", err)
	}
	if got := result.(desktopprotocol.SetRootResult).RootDir; got != canonicalNewRoot {
		t.Fatalf("setRoot result = %q, want %q", got, canonicalNewRoot)
	}
	if err := <-loadDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("load error = %v, want cancellation", err)
	}
	if got := service.RootDir(); got != canonicalNewRoot {
		t.Fatalf("service root = %q, want %q", got, canonicalNewRoot)
	}
}

func TestRootChangeSuppressesLoadThatIgnoresCancellation(t *testing.T) {
	t.Parallel()
	oldRoot := t.TempDir()
	newRoot := t.TempDir()
	service := &fakeService{
		root: oldRoot, loadStarted: make(chan struct{}), loadRelease: make(chan struct{}), ignoreLoadCancel: true,
	}
	host := testHost(t, oldRoot, service)

	loadDone := make(chan error, 1)
	go func() {
		_, err := host.Handle(context.Background(), desktopprotocol.Request{
			ID: "load", Method: desktopprotocol.MethodLoad, Params: desktopprotocol.LoadParams{},
		}, nil)
		loadDone <- err
	}()
	<-service.loadStarted

	rootDone := make(chan error, 1)
	go func() {
		_, err := host.Handle(context.Background(), desktopprotocol.Request{
			ID: "root", Method: desktopprotocol.MethodSetRoot, Params: desktopprotocol.SetRootParams{RootDir: newRoot},
		}, nil)
		rootDone <- err
	}()
	select {
	case err := <-rootDone:
		t.Fatalf("root switch did not wait for active load: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(service.loadRelease)
	if err := <-loadDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("stale load error = %v, want cancellation", err)
	}
	if err := <-rootDone; err != nil {
		t.Fatalf("setRoot error: %v", err)
	}
}

func TestRepeatedLoadsCoalesceIntoOnePendingExecution(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	service := &fakeService{root: root, loadStarted: make(chan struct{}), loadRelease: make(chan struct{})}
	host := testHost(t, root, service)

	type loadResult struct {
		snapshot *desktop.Snapshot
		err      error
	}
	firstDone := make(chan loadResult, 1)
	go func() {
		result, err := host.Handle(context.Background(), desktopprotocol.Request{
			ID: "one", Method: desktopprotocol.MethodLoad, Params: desktopprotocol.LoadParams{ProjectFilter: []string{"one"}},
		}, nil)
		var snapshot *desktop.Snapshot
		if result != nil {
			snapshot = result.(*desktop.Snapshot)
		}
		firstDone <- loadResult{snapshot: snapshot, err: err}
	}()
	<-service.loadStarted

	pending := make([]chan loadResult, 0, 3)
	for index, filter := range []string{"two", "three", "four"} {
		done := make(chan loadResult, 1)
		pending = append(pending, done)
		go func(id, filter string, done chan<- loadResult) {
			result, err := host.Handle(context.Background(), desktopprotocol.Request{
				ID: id, Method: desktopprotocol.MethodLoad,
				Params: desktopprotocol.LoadParams{ProjectFilter: []string{filter}},
			}, nil)
			var snapshot *desktop.Snapshot
			if result != nil {
				snapshot = result.(*desktop.Snapshot)
			}
			done <- loadResult{snapshot: snapshot, err: err}
		}(string(rune('2'+index)), filter, done)
		waitFor(t, func() bool { return host.acceptedLoadCount() == index+2 })
	}

	close(service.loadRelease)
	first := <-firstDone
	if first.err != nil || first.snapshot.ProjectFilter[0] != "one" {
		t.Fatalf("first load = %#v, %v", first.snapshot, first.err)
	}
	for index, done := range pending {
		got := <-done
		if got.err != nil {
			t.Fatalf("pending load %d: %v", index, got.err)
		}
		if len(got.snapshot.ProjectFilter) != 1 || got.snapshot.ProjectFilter[0] != "four" {
			t.Fatalf("pending load %d filter = %v, want latest filter [four]", index, got.snapshot.ProjectFilter)
		}
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	if service.loadCalls != 2 {
		t.Fatalf("load calls = %d, want active + one coalesced pending execution", service.loadCalls)
	}
	if got := service.loadFilters[1]; len(got) != 1 || got[0] != "four" {
		t.Fatalf("pending service filter = %v, want [four]", got)
	}
}

func TestCancelledPendingWaiterFallsBackToLatestAttachedFilter(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	service := &fakeService{root: root, loadStarted: make(chan struct{}), loadRelease: make(chan struct{})}
	host := testHost(t, root, service)
	go func() {
		_, _ = host.Handle(context.Background(), desktopprotocol.Request{
			ID: "active", Method: desktopprotocol.MethodLoad, Params: desktopprotocol.LoadParams{ProjectFilter: []string{"active"}},
		}, nil)
	}()
	<-service.loadStarted

	secondDone := make(chan *desktop.Snapshot, 1)
	go func() {
		result, _ := host.Handle(context.Background(), desktopprotocol.Request{
			ID: "second", Method: desktopprotocol.MethodLoad, Params: desktopprotocol.LoadParams{ProjectFilter: []string{"second"}},
		}, nil)
		secondDone <- result.(*desktop.Snapshot)
	}()
	waitFor(t, func() bool { return host.acceptedLoadCount() == 2 })

	latestCtx, cancelLatest := context.WithCancel(context.Background())
	latestDone := make(chan error, 1)
	go func() {
		_, err := host.Handle(latestCtx, desktopprotocol.Request{
			ID: "latest", Method: desktopprotocol.MethodLoad, Params: desktopprotocol.LoadParams{ProjectFilter: []string{"latest"}},
		}, nil)
		latestDone <- err
	}()
	waitFor(t, func() bool { return host.acceptedLoadCount() == 3 })
	cancelLatest()
	if err := <-latestDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("latest waiter error = %v, want cancellation", err)
	}
	waitFor(t, func() bool { return host.acceptedLoadCount() == 2 })

	close(service.loadRelease)
	if got := <-secondDone; len(got.ProjectFilter) != 1 || got.ProjectFilter[0] != "second" {
		t.Fatalf("coalesced filter = %v, want fallback [second]", got.ProjectFilter)
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	if service.loadCalls != 2 || service.loadFilters[1][0] != "second" {
		t.Fatalf("service loads = %d filters %v", service.loadCalls, service.loadFilters)
	}
}

func TestLastCancelledActiveWaiterWaitsForLoadShutdown(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	service := &fakeService{
		root: root, loadStarted: make(chan struct{}), loadRelease: make(chan struct{}), ignoreLoadCancel: true,
	}
	host := testHost(t, root, service)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := host.Handle(ctx, desktopprotocol.Request{
			ID: "active", Method: desktopprotocol.MethodLoad, Params: desktopprotocol.LoadParams{},
		}, nil)
		done <- err
	}()
	<-service.loadStarted
	cancel()
	select {
	case err := <-done:
		t.Fatalf("canceled waiter returned before load shutdown: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(service.loadRelease)
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("load error = %v, want cancellation", err)
	}
}

func TestRootSwitchCancelsCoalescedWaiters(t *testing.T) {
	t.Parallel()
	oldRoot := t.TempDir()
	newRoot := t.TempDir()
	service := &fakeService{
		root: oldRoot, loadStarted: make(chan struct{}), loadRelease: make(chan struct{}), ignoreLoadCancel: true,
	}
	host := testHost(t, oldRoot, service)
	activeDone := make(chan error, 1)
	go func() {
		_, err := host.Handle(context.Background(), desktopprotocol.Request{
			ID: "active", Method: desktopprotocol.MethodLoad, Params: desktopprotocol.LoadParams{},
		}, nil)
		activeDone <- err
	}()
	<-service.loadStarted

	waiters := make([]chan error, 0, 3)
	for index := 0; index < 3; index++ {
		done := make(chan error, 1)
		waiters = append(waiters, done)
		go func(index int, done chan<- error) {
			_, err := host.Handle(context.Background(), desktopprotocol.Request{
				ID: "pending", Method: desktopprotocol.MethodLoad,
				Params: desktopprotocol.LoadParams{ProjectFilter: []string{string(rune('a' + index))}},
			}, nil)
			done <- err
		}(index, done)
		waitFor(t, func() bool { return host.acceptedLoadCount() == index+2 })
	}

	rootDone := make(chan error, 1)
	go func() {
		_, err := host.Handle(context.Background(), desktopprotocol.Request{
			ID: "root", Method: desktopprotocol.MethodSetRoot, Params: desktopprotocol.SetRootParams{RootDir: newRoot},
		}, nil)
		rootDone <- err
	}()
	for index, done := range waiters {
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("pending waiter %d error = %v, want cancellation", index, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("pending waiter %d not canceled by root switch", index)
		}
	}
	select {
	case err := <-rootDone:
		t.Fatalf("root switch did not wait for active load: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(service.loadRelease)
	if err := <-activeDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("active load error = %v, want cancellation", err)
	}
	if err := <-rootDone; err != nil {
		t.Fatalf("root switch error: %v", err)
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	if service.loadCalls != 1 {
		t.Fatalf("load calls = %d, pending work replayed after root switch", service.loadCalls)
	}
}

func TestCoalescedWaitersEachReceivePendingProgress(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	service := &fakeService{root: root, loadStarted: make(chan struct{}), loadRelease: make(chan struct{})}
	host := testHost(t, root, service)
	go func() {
		_, _ = host.Handle(context.Background(), desktopprotocol.Request{
			ID: "active", Method: desktopprotocol.MethodLoad, Params: desktopprotocol.LoadParams{},
		}, nil)
	}()
	<-service.loadStarted

	var progressMu sync.Mutex
	progressCounts := map[string]int{}
	waiters := make([]chan error, 0, 2)
	for _, id := range []string{"pending-a", "pending-b"} {
		done := make(chan error, 1)
		waiters = append(waiters, done)
		go func(id string, done chan<- error) {
			_, err := host.Handle(context.Background(), desktopprotocol.Request{
				ID: id, Method: desktopprotocol.MethodLoad, Params: desktopprotocol.LoadParams{ProjectFilter: []string{id}},
			}, func(event string, _ any) error {
				if event != desktopprotocol.EventLoadProgress {
					t.Errorf("event = %q, want load progress", event)
				}
				progressMu.Lock()
				progressCounts[id]++
				progressMu.Unlock()
				return nil
			})
			done <- err
		}(id, done)
		waitFor(t, func() bool { return host.acceptedLoadCount() == len(waiters)+1 })
	}

	close(service.loadRelease)
	for _, done := range waiters {
		if err := <-done; err != nil {
			t.Fatalf("pending load error: %v", err)
		}
	}
	progressMu.Lock()
	defer progressMu.Unlock()
	for _, id := range []string{"pending-a", "pending-b"} {
		if progressCounts[id] != 2 {
			t.Fatalf("%s progress events = %d, want 2", id, progressCounts[id])
		}
	}
}

func TestBootstrapDoesNotWaitForLoadLane(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	service := &fakeService{root: root, loadStarted: make(chan struct{}), loadRelease: make(chan struct{})}
	host := testHost(t, root, service)
	go func() {
		_, _ = host.Handle(context.Background(), desktopprotocol.Request{
			ID: "load", Method: desktopprotocol.MethodLoad, Params: desktopprotocol.LoadParams{},
		}, nil)
	}()
	<-service.loadStarted

	done := make(chan error, 1)
	go func() {
		_, err := host.Handle(context.Background(), desktopprotocol.Request{
			ID: "bootstrap", Method: desktopprotocol.MethodBootstrap, Params: desktopprotocol.EmptyParams{},
		}, nil)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("bootstrap waited for active load")
	}
	close(service.loadRelease)
}

func TestPlanningWhileUpdateExecutesIsBusy(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	service := &fakeService{root: root, runStarted: make(chan struct{}), runRelease: make(chan struct{})}
	host := testHost(t, root, service)
	go func() {
		_, _ = host.Handle(context.Background(), desktopprotocol.Request{
			ID: "run", Method: desktopprotocol.MethodRunUpdate,
			Params: desktopprotocol.UpdateParams{PlanID: "p", Package: "react", Projects: []string{"app"}, Strategy: "latest"},
		}, nil)
	}()
	<-service.runStarted

	_, err := host.Handle(context.Background(), desktopprotocol.Request{
		ID: "plan", Method: desktopprotocol.MethodDryRunUpdate,
		Params: desktopprotocol.UpdateParams{Package: "react", Projects: []string{"app"}, Strategy: "latest"},
	}, nil)
	assertCode(t, err, desktopprotocol.CodeBusy)
	close(service.runRelease)
}

func TestAcceptedRunReservesLaneBeforeItStarts(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	service := &fakeService{
		root:        root,
		loadStarted: make(chan struct{}),
		loadRelease: make(chan struct{}),
		runStarted:  make(chan struct{}),
		runRelease:  make(chan struct{}),
	}
	host := testHost(t, root, service)
	loadDone := make(chan struct{})
	go func() {
		_, _ = host.Handle(context.Background(), desktopprotocol.Request{
			ID: "load", Method: desktopprotocol.MethodLoad, Params: desktopprotocol.LoadParams{},
		}, nil)
		close(loadDone)
	}()
	<-service.loadStarted

	runDone := make(chan error, 1)
	go func() {
		_, err := host.Handle(context.Background(), desktopprotocol.Request{
			ID: "run", Method: desktopprotocol.MethodRunUpdate,
			Params: desktopprotocol.UpdateParams{PlanID: "p", Package: "react", Projects: []string{"app"}, Strategy: "latest"},
		}, nil)
		runDone <- err
	}()
	waitFor(t, host.isUpdateExecuting)

	_, err := host.Handle(context.Background(), desktopprotocol.Request{
		ID: "plan", Method: desktopprotocol.MethodDryRunUpdate,
		Params: desktopprotocol.UpdateParams{Package: "react", Projects: []string{"app"}, Strategy: "latest"},
	}, nil)
	assertCode(t, err, desktopprotocol.CodeBusy)

	close(service.loadRelease)
	<-loadDone
	<-service.runStarted
	close(service.runRelease)
	if err := <-runDone; err != nil {
		t.Fatalf("run error: %v", err)
	}
}

func TestCancelledPendingRunReleasesReservation(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	service := &fakeService{root: root, loadStarted: make(chan struct{}), loadRelease: make(chan struct{})}
	host := testHost(t, root, service)
	go func() {
		_, _ = host.Handle(context.Background(), desktopprotocol.Request{
			ID: "load", Method: desktopprotocol.MethodLoad, Params: desktopprotocol.LoadParams{},
		}, nil)
	}()
	<-service.loadStarted

	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() {
		_, err := host.Handle(ctx, desktopprotocol.Request{
			ID: "run", Method: desktopprotocol.MethodRunUpdate,
			Params: desktopprotocol.UpdateParams{PlanID: "p", Package: "react", Projects: []string{"app"}, Strategy: "latest"},
		}, nil)
		runDone <- err
	}()
	waitFor(t, host.isUpdateExecuting)
	cancel()
	if err := <-runDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("run error = %v, want cancellation", err)
	}
	waitFor(t, func() bool { return !host.isUpdateExecuting() })
	close(service.loadRelease)
}

func TestProgressEventsAreMapped(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	service := &fakeService{root: root}
	host := testHost(t, root, service)
	var events []string
	emit := func(event string, payload any) error {
		events = append(events, event)
		switch event {
		case desktopprotocol.EventLoadProgress:
			if payload.(desktop.LoadProgress).Total != 2 {
				t.Fatalf("load progress = %#v", payload)
			}
		case desktopprotocol.EventUpdateProgress:
			if payload.(desktop.UpdateProgress).Package != "react" {
				t.Fatalf("update progress = %#v", payload)
			}
		}
		return nil
	}
	if _, err := host.Handle(context.Background(), desktopprotocol.Request{
		ID: "load", Method: desktopprotocol.MethodLoad, Params: desktopprotocol.LoadParams{},
	}, emit); err != nil {
		t.Fatal(err)
	}
	if _, err := host.Handle(context.Background(), desktopprotocol.Request{
		ID: "run", Method: desktopprotocol.MethodRunUpdate,
		Params: desktopprotocol.UpdateParams{PlanID: "p", Package: "react", Projects: []string{"app"}, Strategy: "latest"},
	}, emit); err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 || events[0] != desktopprotocol.EventLoadProgress || events[2] != desktopprotocol.EventUpdateProgress {
		t.Fatalf("events = %v", events)
	}
}

func TestCheckForUpdateUsesCallerVersionsAndInstallSource(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	service := &fakeService{root: root}
	var gotVersion, gotOS, gotSource string
	host := New("0.3.0",
		WithConfig(func() (*config.Config, error) { return &config.Config{RootPath: root}, nil }, func(*config.Config) error { return nil }, nil),
		WithServiceFactory(func(string) Service { return service }),
		WithHomebrewDetector(func() bool { return true }),
		WithUpdateChecker(func(_ context.Context, version, currentOS, source string) (*appcast.UpdateInfo, error) {
			gotVersion, gotOS, gotSource = version, currentOS, source
			return &appcast.UpdateInfo{Version: "0.4.0"}, nil
		}),
	)
	got, err := host.Handle(context.Background(), desktopprotocol.Request{
		ID: "check", Method: desktopprotocol.MethodCheckForUpdate,
		Params: desktopprotocol.CheckForUpdateParams{CurrentVersion: "0.2.5", CurrentOS: "26.0"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if gotVersion != "0.2.5" || gotOS != "26.0" || gotSource != "brew" {
		t.Fatalf("checker inputs = %q %q %q", gotVersion, gotOS, gotSource)
	}
	if got.(*appcast.UpdateInfo).Version != "0.4.0" {
		t.Fatalf("update result = %#v", got)
	}
}

func TestInstallCLIUsesOnlyValidatedBundledSourceAndFixedDestination(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	source := filepath.Join(base, "Monogrove.app", "Contents", "Resources", "monogrove")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("helper"), 0o755); err != nil {
		t.Fatal(err)
	}
	source, err := filepath.EvalSymlinks(source)
	if err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(base, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	host := New("dev",
		WithConfig(func() (*config.Config, error) { return nil, nil }, func(*config.Config) error { return nil }, nil),
		WithServiceFactory(func(root string) Service { return &fakeService{root: root} }),
		WithTestCLIInstallSource(source, []string{binDir}),
	)
	got, err := host.Handle(context.Background(), desktopprotocol.Request{
		ID: "install", Method: desktopprotocol.MethodInstallCLI, Params: desktopprotocol.EmptyParams{},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(binDir, "monogrove")
	if got.(desktopprotocol.InstallCLIResult).Destination != destination {
		t.Fatalf("destination = %#v", got)
	}
	target, err := os.Readlink(destination)
	if err != nil {
		t.Fatal(err)
	}
	if target != source {
		t.Fatalf("link target = %q, want %q", target, source)
	}
}

func TestInstallCLIRejectsSymlinkedOrUnbundledSource(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	realSource := filepath.Join(base, "Monogrove.app", "Contents", "Resources", "monogrove-real")
	if err := os.MkdirAll(filepath.Dir(realSource), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(realSource, []byte("helper"), 0o755); err != nil {
		t.Fatal(err)
	}
	symlink := filepath.Join(filepath.Dir(realSource), "monogrove")
	if err := os.Symlink(realSource, symlink); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(base, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	host := New("dev",
		WithConfig(func() (*config.Config, error) { return nil, nil }, func(*config.Config) error { return nil }, nil),
		WithServiceFactory(func(root string) Service { return &fakeService{root: root} }),
		WithTestCLIInstallSource(symlink, []string{binDir}),
	)
	_, err := host.Handle(context.Background(), desktopprotocol.Request{
		ID: "install", Method: desktopprotocol.MethodInstallCLI, Params: desktopprotocol.EmptyParams{},
	}, nil)
	assertCode(t, err, CodeInstallInvalidSource)
}

func TestInstallCLIWaitsForStatefulLane(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	root := t.TempDir()
	source := filepath.Join(base, "Monogrove.app", "Contents", "Resources", "monogrove")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("helper"), 0o755); err != nil {
		t.Fatal(err)
	}
	source, err := filepath.EvalSymlinks(source)
	if err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(base, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	service := &fakeService{root: root, loadStarted: make(chan struct{}), loadRelease: make(chan struct{})}
	host := New("dev",
		WithConfig(func() (*config.Config, error) { return &config.Config{RootPath: root}, nil }, func(*config.Config) error { return nil }, nil),
		WithServiceFactory(func(string) Service { return service }),
		WithTestCLIInstallSource(source, []string{binDir}),
	)

	loadDone := make(chan struct{})
	go func() {
		_, _ = host.Handle(context.Background(), desktopprotocol.Request{
			ID: "load", Method: desktopprotocol.MethodLoad, Params: desktopprotocol.LoadParams{},
		}, nil)
		close(loadDone)
	}()
	<-service.loadStarted

	installDone := make(chan error, 1)
	go func() {
		_, err := host.Handle(context.Background(), desktopprotocol.Request{
			ID: "install", Method: desktopprotocol.MethodInstallCLI, Params: desktopprotocol.EmptyParams{},
		}, nil)
		installDone <- err
	}()
	select {
	case err := <-installDone:
		t.Fatalf("install overlapped load: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := os.Lstat(filepath.Join(binDir, "monogrove")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("destination exists while load owns lane: %v", err)
	}

	close(service.loadRelease)
	<-loadDone
	if err := <-installDone; err != nil {
		t.Fatalf("install after load: %v", err)
	}
}

func TestPlanFrameBudgetRejectsNilAndOversizedPlansBeforeMutation(t *testing.T) {
	assertCode(t, validatePlanFrameBudget(nil), desktopprotocol.CodeInternal)

	targets := make([]desktop.UpdateTarget, desktopprotocol.MaxCollectionItems)
	for index := range targets {
		targets[index] = desktop.UpdateTarget{
			Package:        "package-" + strings.Repeat("x", 64),
			Project:        "project-" + strings.Repeat("p", 64),
			Path:           "/workspace/project",
			PackageManager: "pnpm",
			Kind:           "dependency",
			OldVersion:     "1.0.0",
			NewVersion:     "2.0.0",
			Severity:       "major",
			Command:        strings.Repeat("x", desktopprotocol.MaxResponseFrameBytes/desktopprotocol.MaxCollectionItems),
		}
	}
	err := validatePlanFrameBudget(&desktop.UpdatePlan{
		PlanID:   "oversized",
		Package:  "all packages",
		Strategy: desktop.StrategyLatest,
		Count:    len(targets),
		Projects: targets,
	})
	assertCode(t, err, desktopprotocol.CodeFrameTooLarge)
}

func TestUpdateRunFrameBudgetPreservesOutcomesWithEscapedOutput(t *testing.T) {
	const targetCount = 10_000
	targets := make([]desktop.UpdateTarget, targetCount)
	hostileOutput := strings.Repeat("\n\t\u0001🌳", desktopprotocol.MaxResponseFrameBytes/targetCount/10)
	for index := range targets {
		targets[index] = desktop.UpdateTarget{
			Package:         "react",
			Project:         "project",
			Path:            "/workspace/project",
			PackageManager:  "pnpm",
			Kind:            "dependency",
			OldVersion:      "18.0.0",
			NewVersion:      "19.0.0",
			Severity:        "major",
			Command:         "pnpm add react@19.0.0",
			Success:         index%2 == 0,
			Error:           "synthetic status",
			Output:          hostileOutput,
			MutationApplied: index%3 == 0,
			OutcomeUnknown:  index%5 == 0,
		}
	}
	run := &desktop.UpdateRun{
		Package:  "react",
		Count:    targetCount,
		Updated:  targetCount / 2,
		Projects: targets,
	}
	if !fitUpdateRunFrameBudget(run) {
		t.Fatal("fitUpdateRunFrameBudget could not preserve bounded result metadata")
	}
	frame, err := json.Marshal(map[string]any{
		"id":     "00000000-0000-0000-0000-000000000001",
		"result": run,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(frame) > desktopprotocol.MaxResponseFrameBytes {
		t.Fatalf("encoded response = %d bytes, limit %d", len(frame), desktopprotocol.MaxResponseFrameBytes)
	}
	omitted := 0
	for index, target := range run.Projects {
		if target.Success != (index%2 == 0) ||
			target.MutationApplied != (index%3 == 0) ||
			target.OutcomeUnknown != (index%5 == 0) ||
			target.Error != "synthetic status" {
			t.Fatalf("target %d outcome metadata changed: %#v", index, target)
		}
		if target.OutputOmitted {
			omitted++
		}
		if !utf8.ValidString(target.Output) {
			t.Fatalf("target %d output was truncated inside a UTF-8 code point", index)
		}
	}
	if omitted == 0 {
		t.Fatal("oversized aggregate output was not marked omitted")
	}
}

func testHost(t *testing.T, root string, service Service) *Host {
	t.Helper()
	return New("dev",
		WithConfig(func() (*config.Config, error) { return &config.Config{RootPath: root}, nil }, func(*config.Config) error { return nil }, nil),
		WithServiceFactory(func(string) Service { return service }),
	)
}

func assertCode(t *testing.T, err error, want string) {
	t.Helper()
	var coder desktopprotocol.ErrorCoder
	if !errors.As(err, &coder) {
		t.Fatalf("error %v has no protocol code", err)
	}
	if got := coder.ErrorCode(); got != want {
		t.Fatalf("error code = %q, want %q", got, want)
	}
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		runtime.Gosched()
	}
	t.Fatal("condition not reached")
}

func TestHeapStatsReportsLiveHeap(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	host := testHost(t, root, &fakeService{root: root})
	result, err := host.Handle(context.Background(), desktopprotocol.Request{
		ID: "heap", Method: desktopprotocol.MethodHeapStats, Params: desktopprotocol.EmptyParams{},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	stats, ok := result.(desktopprotocol.HeapStatsResult)
	if !ok || stats.LiveHeapBytes == 0 {
		t.Fatalf("heapStats returned %#v", result)
	}
}

func TestInstallCLIOnlyReplacesALink(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(root, "Monogrove.app", "Contents", "Resources", "monogrove")
	destination := filepath.Join(root, "bin", "monogrove")
	for path, contents := range map[string]string{source: "the bundled helper", destination: "someone else's program"} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := installSymlink(source, destination); err == nil {
		t.Error("replaced a file that isn't a link")
	}
	if contents, err := os.ReadFile(destination); err != nil || string(contents) != "someone else's program" {
		t.Errorf("the file is now %q, %v", contents, err)
	}
	if err := os.Remove(destination); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := installSymlink(source, destination); err != nil {
			t.Fatal(err)
		}
	}
	if link, err := os.Readlink(destination); err != nil || link != source {
		t.Errorf("link = %q, %v", link, err)
	}
}

func TestAReviewRequestCanBeCancelledWhileAScanRuns(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	service := &fakeService{root: root, loadStarted: make(chan struct{}), loadRelease: make(chan struct{})}
	host := New("dev",
		WithConfig(func() (*config.Config, error) { return &config.Config{RootPath: root}, nil }, func(*config.Config) error { return nil }, nil),
		WithServiceFactory(func(string) Service { return service }),
	)
	loaded := make(chan struct{})
	go func() {
		_, _ = host.Handle(context.Background(), desktopprotocol.Request{
			ID: "load", Method: desktopprotocol.MethodLoad, Params: desktopprotocol.LoadParams{},
		}, nil)
		close(loaded)
	}()
	<-service.loadStarted

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for method, params := range map[string]any{
		desktopprotocol.MethodWritePrompt:        desktopprotocol.WritePromptParams{Task: "update"},
		desktopprotocol.MethodDeferRelease:       desktopprotocol.DeferReleaseParams{Package: "react"},
		desktopprotocol.MethodAdvisoryPermission: desktopprotocol.AdvisoryPermissionParams{Package: "react"},
	} {
		if _, err := host.Handle(cancelled, desktopprotocol.Request{ID: "review", Method: method, Params: params}, nil); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v", method, err)
		}
	}
	close(service.loadRelease)
	<-loaded
}

func TestSkippingAReleaseReturnsWhatIsLeftToUpdate(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	service := &fakeService{root: root}
	host := New("dev",
		WithConfig(func() (*config.Config, error) { return &config.Config{RootPath: root}, nil }, func(*config.Config) error { return nil }, nil),
		WithServiceFactory(func(string) Service { return service }),
	)
	result, err := host.Handle(context.Background(), desktopprotocol.Request{
		Method: desktopprotocol.MethodDeferRelease,
		Params: desktopprotocol.DeferReleaseParams{Package: "react", Version: "19.0.0", Projects: []string{"web"}, Deferred: true},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(result)
	if err != nil || !strings.Contains(string(body), `"skipped":[{"package":"react"`) {
		t.Errorf("%s, %v", body, err)
	}
}

func TestStarsAreSavedWhileAScanRuns(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	service := &fakeService{root: root}
	host := New("dev",
		WithConfig(func() (*config.Config, error) { return &config.Config{RootPath: root}, nil }, func(*config.Config) error { return nil }, nil),
		WithServiceFactory(func(string) Service { return service }),
	)
	host.session.Lock() // as a scan would
	defer host.session.Unlock()
	for _, request := range []desktopprotocol.Request{
		{Method: desktopprotocol.MethodStarPackage, Params: desktopprotocol.StarPackageParams{Package: "react", Starred: true}},
		{Method: desktopprotocol.MethodMarkProject, Params: desktopprotocol.MarkProjectParams{Path: "/work/web", Mark: "ignored"}},
	} {
		if _, err := host.Handle(context.Background(), request, nil); err != nil {
			t.Error(err)
		}
	}
	if got := strings.Join(service.marks, ", "); got != "react true, /work/web ignored" {
		t.Error(got)
	}
}
