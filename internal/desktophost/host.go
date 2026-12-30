// Package desktophost adapts the desktop service to the private desktop helper
// protocol. It owns process-lifetime state such as the
// configured workspace root and serialization of stateful desktop workflows.
package desktophost

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/howells/monogrove/internal/appcast"
	"github.com/howells/monogrove/internal/cache"
	"github.com/howells/monogrove/internal/config"
	"github.com/howells/monogrove/internal/desktop"
	"github.com/howells/monogrove/internal/desktopprotocol"
)

const (
	appcastFeedURL           = "https://monogrove.com/appcast.xml"
	CodeInvalidRoot          = "desktop/invalid-root"
	CodeNotConfigured        = "desktop/not-configured"
	CodeConfig               = "desktop/config"
	CodeInstallInvalidSource = "desktop/install-invalid-source"
	CodeInstallInvalidTarget = "desktop/install-invalid-target"
	CodeInstallPermission    = "desktop/install-permission"
	CodeInstallFailed        = "desktop/install-failed"
	responseEnvelopeHeadroom = 512
	resultMetadataPerTarget  = 1024
)

// Service is the desktop workflow boundary used by Host.
type Service interface {
	RootDir() string
	SetRootDir(string)
	Load(context.Context, []string, func(desktop.LoadProgress)) (*desktop.Snapshot, error)
	DryRunUpdate(context.Context, desktop.UpdateRequest) (*desktop.UpdatePlan, error)
	DryRunProjectUpdateAll(context.Context, desktop.ProjectUpdateRequest) (*desktop.UpdatePlan, error)
	RunUpdate(context.Context, desktop.UpdateRequest, func(desktop.UpdateProgress)) (*desktop.UpdateRun, error)
	RunProjectUpdateAll(context.Context, desktop.ProjectUpdateRequest, func(desktop.UpdateProgress)) (*desktop.UpdateRun, error)
}

type dependencies struct {
	loadConfig   func() (*config.Config, error)
	saveConfig   func(*config.Config) error
	suggestRoots func() []string
	newService   func(string) Service
	checkUpdate  func(context.Context, string, string, string) (*appcast.UpdateInfo, error)
	isHomebrew   func() bool

	executablePath func() (string, error)
	installDirs    []string
	testSource     bool
}

// Option replaces a process boundary for deterministic tests.
type Option func(*dependencies)

// WithConfig supplies config persistence functions.
func WithConfig(load func() (*config.Config, error), save func(*config.Config) error, suggestions func() []string) Option {
	return func(d *dependencies) {
		if load != nil {
			d.loadConfig = load
		}
		if save != nil {
			d.saveConfig = save
		}
		if suggestions != nil {
			d.suggestRoots = suggestions
		}
	}
}

// WithServiceFactory supplies the desktop service factory.
func WithServiceFactory(factory func(string) Service) Option {
	return func(d *dependencies) {
		if factory != nil {
			d.newService = factory
		}
	}
}

// WithUpdateChecker supplies the appcast check boundary.
func WithUpdateChecker(check func(context.Context, string, string, string) (*appcast.UpdateInfo, error)) Option {
	return func(d *dependencies) {
		if check != nil {
			d.checkUpdate = check
		}
	}
}

// WithHomebrewDetector supplies the installation-source detector.
func WithHomebrewDetector(detect func() bool) Option {
	return func(d *dependencies) {
		if detect != nil {
			d.isHomebrew = detect
		}
	}
}

// WithTestCLIInstallSource injects a helper source and fixed destination
// directories for tests. Production callers must not use this option.
func WithTestCLIInstallSource(source string, destinationDirs []string) Option {
	return func(d *dependencies) {
		d.executablePath = func() (string, error) { return source, nil }
		d.installDirs = append([]string(nil), destinationDirs...)
		d.testSource = true
	}
}

type codedError struct {
	code    string
	message string
	cause   error
}

func (e *codedError) Error() string     { return e.message }
func (e *codedError) ErrorCode() string { return e.code }
func (e *codedError) Unwrap() error     { return e.cause }

func newError(code, message string, cause error) error {
	return &codedError{code: code, message: message, cause: cause}
}

type loadWaiter struct {
	force   bool
	id      uint64
	filter  []string
	emit    desktopprotocol.EventEmitter
	emitErr error
}

type loadExecution struct {
	force      bool
	generation uint64
	filter     []string
	waiters    map[uint64]*loadWaiter
	ctx        context.Context
	cancel     context.CancelFunc
	done       chan struct{}
	result     *desktop.Snapshot
	err        error
	started    bool
	finished   bool
}

// Host owns the long-lived native desktop helper session.
type Host struct {
	version string
	deps    dependencies
	service Service

	session sync.Mutex
	state   struct {
		sync.Mutex
		rootGeneration    uint64
		nextLoadWaiterID  uint64
		activeLoad        *loadExecution
		pendingLoad       *loadExecution
		rootChanging      bool
		updateExecuting   bool
		pendingExecutions int
	}
}

// New creates a desktop host. Missing, malformed, or stale configuration is
// deliberately treated as first-run setup rather than a startup error.
func New(helperVersion string, options ...Option) *Host {
	deps := defaultDependencies()
	for _, option := range options {
		option(&deps)
	}

	root := ""
	if cfg, err := deps.loadConfig(); err == nil && cfg != nil {
		if canonical, canonicalErr := canonicalRoot(cfg.RootPath); canonicalErr == nil {
			root = canonical
		}
	}
	return &Host{
		version: helperVersion,
		deps:    deps,
		service: deps.newService(root),
	}
}

func defaultDependencies() dependencies {
	return dependencies{
		loadConfig:   config.Load,
		saveConfig:   config.Save,
		suggestRoots: config.SuggestRoots,
		newService: func(root string) Service {
			return desktop.NewService(root)
		},
		checkUpdate: func(ctx context.Context, currentVersion, currentOS, source string) (*appcast.UpdateInfo, error) {
			return appcast.New(appcastFeedURL).WithInstallSource(source).Check(ctx, currentVersion, currentOS)
		},
		isHomebrew:     installedViaHomebrew,
		executablePath: os.Executable,
		installDirs:    preferredInstallDirs(runtime.GOARCH),
	}
}

// deferResult has every project's updates again, so skipping a version needs no
// rescan.
type deferResult struct {
	Repositories []desktop.Repository `json:"repositories"`
}

// Handle implements desktopprotocol.Handler.
func (h *Host) Handle(ctx context.Context, request desktopprotocol.Request, emit desktopprotocol.EventEmitter) (any, error) {
	switch request.Method {
	case desktopprotocol.MethodBootstrap:
		return h.bootstrap(), nil
	case desktopprotocol.MethodSetRoot:
		params, ok := request.Params.(desktopprotocol.SetRootParams)
		if !ok {
			return nil, newError(desktopprotocol.CodeInvalidParams, "invalid setRoot parameters", nil)
		}
		return h.setRoot(ctx, params)
	case desktopprotocol.MethodWritePrompt:
		params, ok := request.Params.(desktopprotocol.WritePromptParams)
		if !ok {
			return nil, newError(desktopprotocol.CodeInvalidParams, "invalid prompt parameters", nil)
		}
		if err := lockContext(ctx, &h.session); err != nil {
			return nil, err
		}
		defer h.session.Unlock()
		service, ok := h.service.(interface {
			WritePrompt(context.Context, desktop.PromptRequest) (*desktop.Prompt, error)
		})
		if !ok {
			return nil, newError(desktopprotocol.CodeInternal, "prompts unavailable", nil)
		}
		return service.WritePrompt(ctx, desktop.PromptRequest{
			Task: desktop.PromptTask(params.Task), Strategy: desktop.UpdateStrategy(params.Strategy),
			Packages: params.Packages, Projects: params.Projects, ExceptProjects: params.ExceptProjects,
			Instructions: params.Instructions, OwnInstructions: params.OwnInstructions,
		})
	case desktopprotocol.MethodDeferRelease:
		params, ok := request.Params.(desktopprotocol.DeferReleaseParams)
		if !ok {
			return nil, newError(desktopprotocol.CodeInvalidParams, "invalid deferRelease parameters", nil)
		}
		if err := lockContext(ctx, &h.session); err != nil {
			return nil, err
		}
		defer h.session.Unlock()
		service, ok := h.service.(interface {
			DeferRelease(context.Context, string, string, []string, bool) error
			Repositories(context.Context) ([]desktop.Repository, []string, error)
		})
		if !ok {
			return nil, newError(desktopprotocol.CodeInternal, "deferrals unavailable", nil)
		}
		if err := service.DeferRelease(ctx, params.Package, params.Version, params.Projects, params.Deferred); err != nil {
			return nil, err
		}
		repositories, _, err := service.Repositories(ctx)
		if err != nil {
			return nil, err
		}
		return deferResult{Repositories: repositories}, nil
	case desktopprotocol.MethodAdvisoryPermission:
		params, ok := request.Params.(desktopprotocol.AdvisoryPermissionParams)
		if !ok {
			return nil, newError(desktopprotocol.CodeInvalidParams, "invalid permission parameters", nil)
		}
		if err := lockContext(ctx, &h.session); err != nil {
			return nil, err
		}
		defer h.session.Unlock()
		service, ok := h.service.(interface{ SetAdvisoryPermission(string, bool) error })
		if !ok {
			return nil, newError(desktopprotocol.CodeInternal, "advisory permissions unavailable", nil)
		}
		if err := service.SetAdvisoryPermission(params.Package, params.Allowed); err != nil {
			return nil, err
		}
		return desktopprotocol.EmptyParams{}, nil
	case desktopprotocol.MethodStarPackage:
		params, ok := request.Params.(desktopprotocol.StarPackageParams)
		if !ok {
			return nil, newError(desktopprotocol.CodeInvalidParams, "invalid starPackage parameters", nil)
		}
		service, ok := h.service.(interface{ StarPackage(string, bool) error })
		if !ok {
			return nil, newError(desktopprotocol.CodeInternal, "stars unavailable", nil)
		}
		if err := service.StarPackage(params.Package, params.Starred); err != nil {
			return nil, err
		}
		return desktopprotocol.EmptyParams{}, nil
	case desktopprotocol.MethodMarkProject:
		params, ok := request.Params.(desktopprotocol.MarkProjectParams)
		if !ok {
			return nil, newError(desktopprotocol.CodeInvalidParams, "invalid markProject parameters", nil)
		}
		service, ok := h.service.(interface {
			MarkRepository(context.Context, string, config.ProjectMark) (string, error)
		})
		if !ok {
			return nil, newError(desktopprotocol.CodeInternal, "stars unavailable", nil)
		}
		if _, err := service.MarkRepository(ctx, params.Path, config.ProjectMark(params.Mark)); err != nil {
			return nil, err
		}
		return desktopprotocol.EmptyParams{}, nil
	case desktopprotocol.MethodLoad:
		params, ok := request.Params.(desktopprotocol.LoadParams)
		if !ok {
			return nil, newError(desktopprotocol.CodeInvalidParams, "invalid load parameters", nil)
		}
		return h.load(ctx, params, emit)
	case desktopprotocol.MethodDryRunUpdate:
		params, ok := request.Params.(desktopprotocol.UpdateParams)
		if !ok {
			return nil, newError(desktopprotocol.CodeInvalidParams, "invalid dryRunUpdate parameters", nil)
		}
		return h.dryRunUpdate(ctx, params)
	case desktopprotocol.MethodDryRunProjectAll:
		params, ok := request.Params.(desktopprotocol.ProjectUpdateParams)
		if !ok {
			return nil, newError(desktopprotocol.CodeInvalidParams, "invalid dryRunProjectUpdateAll parameters", nil)
		}
		return h.dryRunProjectUpdateAll(ctx, params)
	case desktopprotocol.MethodRunUpdate:
		params, ok := request.Params.(desktopprotocol.UpdateParams)
		if !ok {
			return nil, newError(desktopprotocol.CodeInvalidParams, "invalid runUpdate parameters", nil)
		}
		return h.runUpdate(ctx, params, emit)
	case desktopprotocol.MethodRunProjectAll:
		params, ok := request.Params.(desktopprotocol.ProjectUpdateParams)
		if !ok {
			return nil, newError(desktopprotocol.CodeInvalidParams, "invalid runProjectUpdateAll parameters", nil)
		}
		return h.runProjectUpdateAll(ctx, params, emit)
	case desktopprotocol.MethodCheckForUpdate:
		params, ok := request.Params.(desktopprotocol.CheckForUpdateParams)
		if !ok {
			return nil, newError(desktopprotocol.CodeInvalidParams, "invalid checkForUpdate parameters", nil)
		}
		return h.checkForUpdate(ctx, params)
	case desktopprotocol.MethodInstallCLI:
		if _, ok := request.Params.(desktopprotocol.EmptyParams); !ok {
			return nil, newError(desktopprotocol.CodeInvalidParams, "invalid installCLI parameters", nil)
		}
		return h.installCLI(ctx)
	case desktopprotocol.MethodHeapStats:
		if _, ok := request.Params.(desktopprotocol.EmptyParams); !ok {
			return nil, newError(desktopprotocol.CodeInvalidParams, "invalid heapStats parameters", nil)
		}
		return heapStats(), nil
	default:
		return nil, newError(desktopprotocol.CodeInvalidRequest, "unknown desktop method", nil)
	}
}

// heapStats collects twice so objects freed by finalisers in the first cycle
// are gone before the live heap is read.
func heapStats() desktopprotocol.HeapStatsResult {
	runtime.GC()
	runtime.GC()
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	return desktopprotocol.HeapStatsResult{LiveHeapBytes: memory.HeapAlloc}
}

func (h *Host) bootstrap() desktopprotocol.BootstrapResult {
	root := h.service.RootDir()
	return desktopprotocol.BootstrapResult{
		ProtocolVersion:      desktopprotocol.ProtocolVersion,
		RootDir:              root,
		NeedsSetup:           strings.TrimSpace(root) == "",
		SuggestedRoots:       append([]string{}, h.deps.suggestRoots()...),
		HelperVersion:        h.version,
		InstalledViaHomebrew: h.deps.isHomebrew(),
	}
}

func (h *Host) setRoot(ctx context.Context, params desktopprotocol.SetRootParams) (any, error) {
	canonical, err := canonicalRoot(params.RootDir)
	if err != nil {
		return nil, err
	}

	h.state.Lock()
	h.state.rootChanging = true
	h.state.rootGeneration++
	if h.state.activeLoad != nil {
		h.state.activeLoad.cancel()
	}
	if h.state.pendingLoad != nil {
		h.finishLoadLocked(h.state.pendingLoad, nil, context.Canceled)
		h.state.pendingLoad = nil
	}
	h.state.Unlock()

	if err := lockContext(ctx, &h.session); err != nil {
		h.finishRootChange()
		return nil, err
	}
	defer h.session.Unlock()
	defer h.finishRootChange()

	if err := h.deps.saveConfig(&config.Config{RootPath: canonical}); err != nil {
		return nil, newError(CodeConfig, "could not save the projects folder", err)
	}
	h.service.SetRootDir(canonical)
	return desktopprotocol.SetRootResult{RootDir: canonical}, nil
}

func (h *Host) finishRootChange() {
	h.state.Lock()
	h.state.rootChanging = false
	h.state.Unlock()
}

func (h *Host) load(ctx context.Context, params desktopprotocol.LoadParams, emit desktopprotocol.EventEmitter) (any, error) {
	execution, waiter, start, err := h.enqueueLoad(params.ProjectFilter, emit, params.Force)
	if err != nil {
		return nil, err
	}
	if start {
		go h.runLoad(execution)
	}

	select {
	case <-execution.done:
		if err := ctx.Err(); err != nil {
			h.detachLoadWaiter(execution, waiter.id)
			return nil, err
		}
		h.detachLoadWaiter(execution, waiter.id)
		if waiter.emitErr != nil {
			return nil, waiter.emitErr
		}
		return execution.result, execution.err
	case <-ctx.Done():
		if h.detachLoadWaiter(execution, waiter.id) {
			<-execution.done
		}
		return nil, ctx.Err()
	}
}

func (h *Host) enqueueLoad(filter []string, emit desktopprotocol.EventEmitter, force ...bool) (*loadExecution, *loadWaiter, bool, error) {
	h.state.Lock()
	defer h.state.Unlock()
	if h.state.rootChanging {
		return nil, nil, false, newError(desktopprotocol.CodeBusy, "the desktop session is busy", nil)
	}

	h.state.nextLoadWaiterID++
	waiter := &loadWaiter{
		force:  len(force) > 0 && force[0],
		id:     h.state.nextLoadWaiterID,
		filter: append([]string(nil), filter...),
		emit:   emit,
	}
	if h.state.activeLoad == nil {
		execution := newLoadExecution(h.state.rootGeneration, waiter, true)
		h.state.activeLoad = execution
		return execution, waiter, true, nil
	}
	if h.state.pendingLoad == nil {
		h.state.pendingLoad = newLoadExecution(h.state.rootGeneration, waiter, false)
		return h.state.pendingLoad, waiter, false, nil
	}
	execution := h.state.pendingLoad
	execution.waiters[waiter.id] = waiter
	execution.force = execution.force || waiter.force
	execution.filter = append([]string(nil), waiter.filter...)
	return execution, waiter, false, nil
}

func newLoadExecution(generation uint64, first *loadWaiter, started bool) *loadExecution {
	executionCtx, cancel := context.WithCancel(context.Background())
	return &loadExecution{
		force:      first.force,
		generation: generation,
		filter:     append([]string(nil), first.filter...),
		waiters:    map[uint64]*loadWaiter{first.id: first},
		ctx:        executionCtx,
		cancel:     cancel,
		done:       make(chan struct{}),
		started:    started,
	}
}

func (h *Host) runLoad(execution *loadExecution) {
	if err := lockContext(execution.ctx, &h.session); err != nil {
		h.completeLoad(execution, nil, err)
		return
	}

	h.state.Lock()
	stale := execution.generation != h.state.rootGeneration || h.state.rootChanging || execution.finished
	filter := append([]string(nil), execution.filter...)
	h.state.Unlock()
	if stale {
		h.session.Unlock()
		h.completeLoad(execution, nil, context.Canceled)
		return
	}
	if strings.TrimSpace(h.service.RootDir()) == "" {
		h.session.Unlock()
		h.completeLoad(execution, nil, newError(CodeNotConfigured, "choose a projects folder before scanning", nil))
		return
	}

	loadCtx := execution.ctx
	if execution.force {
		loadCtx = cache.Force(loadCtx)
	}
	snapshot, err := h.service.Load(loadCtx, filter, func(progress desktop.LoadProgress) {
		h.emitLoadProgress(execution, progress)
	})
	h.session.Unlock()
	h.completeLoad(execution, snapshot, err)
}

func (h *Host) emitLoadProgress(execution *loadExecution, progress desktop.LoadProgress) {
	h.state.Lock()
	waiters := make([]*loadWaiter, 0, len(execution.waiters))
	for _, waiter := range execution.waiters {
		if waiter.emit != nil && waiter.emitErr == nil {
			waiters = append(waiters, waiter)
		}
	}
	h.state.Unlock()

	for _, waiter := range waiters {
		err := waiter.emit(desktopprotocol.EventLoadProgress, progress)
		if err == nil {
			continue
		}
		h.state.Lock()
		if current, ok := execution.waiters[waiter.id]; ok && current == waiter && waiter.emitErr == nil {
			waiter.emitErr = err
		}
		h.state.Unlock()
	}
}

func (h *Host) completeLoad(execution *loadExecution, snapshot *desktop.Snapshot, err error) {
	var next *loadExecution
	h.state.Lock()
	if execution.finished {
		h.state.Unlock()
		return
	}
	if execution.generation != h.state.rootGeneration || h.state.rootChanging {
		snapshot = nil
		err = context.Canceled
	}
	h.finishLoadLocked(execution, snapshot, err)
	if h.state.activeLoad == execution {
		h.state.activeLoad = nil
		if pending := h.state.pendingLoad; pending != nil {
			h.state.pendingLoad = nil
			if len(pending.waiters) == 0 ||
				pending.generation != h.state.rootGeneration ||
				h.state.rootChanging {
				h.finishLoadLocked(pending, nil, context.Canceled)
			} else {
				pending.started = true
				h.state.activeLoad = pending
				next = pending
			}
		}
	}
	h.state.Unlock()
	if next != nil {
		go h.runLoad(next)
	}
}

func (h *Host) finishLoadLocked(execution *loadExecution, snapshot *desktop.Snapshot, err error) {
	if execution.finished {
		return
	}
	execution.result = snapshot
	execution.err = err
	execution.finished = true
	execution.cancel()
	close(execution.done)
}

// detachLoadWaiter returns true when the caller removed the final waiter from
// a running execution. That caller joins the execution before returning so
// protocol EOF cannot outlive process-tree cleanup owned by the load.
func (h *Host) detachLoadWaiter(execution *loadExecution, waiterID uint64) bool {
	h.state.Lock()
	defer h.state.Unlock()
	delete(execution.waiters, waiterID)
	if execution.finished {
		return false
	}
	if len(execution.waiters) == 0 {
		execution.cancel()
		if !execution.started {
			if h.state.pendingLoad == execution {
				h.state.pendingLoad = nil
			}
			h.finishLoadLocked(execution, nil, context.Canceled)
			return false
		}
		return true
	}
	if !execution.started {
		execution.filter = latestLoadFilter(execution.waiters)
	}
	return false
}

func latestLoadFilter(waiters map[uint64]*loadWaiter) []string {
	var latest *loadWaiter
	for _, waiter := range waiters {
		if latest == nil || waiter.id > latest.id {
			latest = waiter
		}
	}
	if latest == nil {
		return nil
	}
	return append([]string(nil), latest.filter...)
}

func (h *Host) acceptedLoadCount() int {
	h.state.Lock()
	defer h.state.Unlock()
	count := 0
	if h.state.activeLoad != nil {
		count += len(h.state.activeLoad.waiters)
	}
	if h.state.pendingLoad != nil {
		count += len(h.state.pendingLoad.waiters)
	}
	return count
}

func (h *Host) dryRunUpdate(ctx context.Context, params desktopprotocol.UpdateParams) (any, error) {
	if h.isUpdateExecuting() {
		return nil, newError(desktopprotocol.CodeBusy, "an update is already executing", nil)
	}
	if err := lockContext(ctx, &h.session); err != nil {
		return nil, err
	}
	defer h.session.Unlock()
	if h.isUpdateExecuting() {
		return nil, newError(desktopprotocol.CodeBusy, "an update is already executing", nil)
	}
	plan, err := h.service.DryRunUpdate(ctx, desktop.UpdateRequest{
		PlanID: params.PlanID, Package: params.Package, Version: params.Version, Projects: append([]string(nil), params.Projects...),
		Strategy: desktop.UpdateStrategy(params.Strategy),
	})
	if err != nil {
		return nil, err
	}
	if err := validatePlanFrameBudget(plan); err != nil {
		return nil, err
	}
	return plan, nil
}

func (h *Host) dryRunProjectUpdateAll(ctx context.Context, params desktopprotocol.ProjectUpdateParams) (any, error) {
	if h.isUpdateExecuting() {
		return nil, newError(desktopprotocol.CodeBusy, "an update is already executing", nil)
	}
	if err := lockContext(ctx, &h.session); err != nil {
		return nil, err
	}
	defer h.session.Unlock()
	if h.isUpdateExecuting() {
		return nil, newError(desktopprotocol.CodeBusy, "an update is already executing", nil)
	}
	plan, err := h.service.DryRunProjectUpdateAll(ctx, desktop.ProjectUpdateRequest{
		PlanID: params.PlanID, Projects: append([]string(nil), params.Projects...),
		Strategy: desktop.UpdateStrategy(params.Strategy),
	})
	if err != nil {
		return nil, err
	}
	if err := validatePlanFrameBudget(plan); err != nil {
		return nil, err
	}
	return plan, nil
}

func (h *Host) runUpdate(ctx context.Context, params desktopprotocol.UpdateParams, emit desktopprotocol.EventEmitter) (any, error) {
	h.reserveExecution()
	defer h.releaseExecution()
	if err := lockContext(ctx, &h.session); err != nil {
		return nil, err
	}
	defer h.session.Unlock()
	h.setUpdateExecuting(true)
	defer h.setUpdateExecuting(false)

	run, err := h.service.RunUpdate(ctx, desktop.UpdateRequest{
		PlanID: params.PlanID, Package: params.Package, Projects: append([]string(nil), params.Projects...),
		Strategy: desktop.UpdateStrategy(params.Strategy),
	}, updateProgressEmitter(emit))
	if err != nil {
		return nil, err
	}
	if !fitUpdateRunFrameBudget(run) {
		return nil, newError(
			desktopprotocol.CodeOutcomeUnknown,
			"the update finished, but the output was too large to display; rescan before continuing",
			nil,
		)
	}
	return run, nil
}

func (h *Host) runProjectUpdateAll(ctx context.Context, params desktopprotocol.ProjectUpdateParams, emit desktopprotocol.EventEmitter) (any, error) {
	h.reserveExecution()
	defer h.releaseExecution()
	if err := lockContext(ctx, &h.session); err != nil {
		return nil, err
	}
	defer h.session.Unlock()
	h.setUpdateExecuting(true)
	defer h.setUpdateExecuting(false)

	run, err := h.service.RunProjectUpdateAll(ctx, desktop.ProjectUpdateRequest{
		PlanID: params.PlanID, Projects: append([]string(nil), params.Projects...),
		Strategy: desktop.UpdateStrategy(params.Strategy),
	}, updateProgressEmitter(emit))
	if err != nil {
		return nil, err
	}
	if !fitUpdateRunFrameBudget(run) {
		return nil, newError(
			desktopprotocol.CodeOutcomeUnknown,
			"the update finished, but the output was too large to display; rescan before continuing",
			nil,
		)
	}
	return run, nil
}

func validatePlanFrameBudget(plan *desktop.UpdatePlan) error {
	if plan == nil {
		return newError(desktopprotocol.CodeInternal, "update plan was empty", nil)
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		return newError(desktopprotocol.CodeInternal, "could not encode update plan", err)
	}
	reserved := responseEnvelopeHeadroom + len(plan.Projects)*resultMetadataPerTarget
	if reserved >= desktopprotocol.MaxResponseFrameBytes ||
		len(raw) > desktopprotocol.MaxResponseFrameBytes-reserved {
		return newError(
			desktopprotocol.CodeFrameTooLarge,
			"the update plan is too large to display at once; select fewer projects",
			nil,
		)
	}
	return nil
}

// fitUpdateRunFrameBudget preserves every target and its outcome metadata,
// then retains as much command output as the final encoded response permits.
// Budgeting the raw output string is insufficient because JSON escaping can
// expand control characters by up to six bytes each.
func fitUpdateRunFrameBudget(run *desktop.UpdateRun) bool {
	if run == nil {
		return false
	}
	limit := desktopprotocol.MaxResponseFrameBytes - responseEnvelopeHeadroom
	raw, err := json.Marshal(run)
	if err == nil && len(raw) <= limit {
		return true
	}

	outputs := make([]string, len(run.Projects))
	for i := range run.Projects {
		outputs[i] = strings.ToValidUTF8(run.Projects[i].Output, "\uFFFD")
		if outputs[i] != "" {
			run.Projects[i].Output = ""
			run.Projects[i].OutputOmitted = true
		}
	}
	base, err := json.Marshal(run)
	if err != nil || len(base) > limit {
		return false
	}
	remaining := limit - len(base)
	const outputFieldOverhead = len(`,"output":`)
	for i, output := range outputs {
		if output == "" || remaining <= outputFieldOverhead {
			continue
		}
		encoded, err := json.Marshal(output)
		if err != nil {
			continue
		}
		addition := outputFieldOverhead + len(encoded)
		if addition <= remaining {
			run.Projects[i].Output = output
			run.Projects[i].OutputOmitted = false
			remaining -= addition
			continue
		}

		available := remaining - outputFieldOverhead
		low, high := 0, len(output)
		for low < high {
			mid := low + (high-low+1)/2
			prefix, marshalErr := json.Marshal(output[:mid])
			if marshalErr == nil && len(prefix) <= available {
				low = mid
			} else {
				high = mid - 1
			}
		}
		if low > 0 {
			for low > 0 && !utf8.ValidString(output[:low]) {
				low--
			}
			run.Projects[i].Output = output[:low]
		}
		remaining = 0
	}

	raw, err = json.Marshal(run)
	return err == nil && len(raw) <= limit
}

func updateProgressEmitter(emit desktopprotocol.EventEmitter) func(desktop.UpdateProgress) {
	if emit == nil {
		return nil
	}
	return func(progress desktop.UpdateProgress) {
		_ = emit(desktopprotocol.EventUpdateProgress, progress)
	}
}

func (h *Host) isUpdateExecuting() bool {
	h.state.Lock()
	defer h.state.Unlock()
	return h.state.updateExecuting || h.state.pendingExecutions > 0
}

func (h *Host) setUpdateExecuting(executing bool) {
	h.state.Lock()
	h.state.updateExecuting = executing
	h.state.Unlock()
}

func (h *Host) reserveExecution() {
	h.state.Lock()
	h.state.pendingExecutions++
	h.state.Unlock()
}

func (h *Host) releaseExecution() {
	h.state.Lock()
	h.state.pendingExecutions--
	h.state.Unlock()
}

func (h *Host) checkForUpdate(ctx context.Context, params desktopprotocol.CheckForUpdateParams) (any, error) {
	source := "dmg"
	if h.version == "dev" {
		source = "dev"
	} else if h.deps.isHomebrew() {
		source = "brew"
	}
	return h.deps.checkUpdate(ctx, params.CurrentVersion, params.CurrentOS, source)
}

func canonicalRoot(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", newError(CodeInvalidRoot, "projects folder is required", nil)
	}
	absolute, err := filepath.Abs(raw)
	if err != nil {
		return "", newError(CodeInvalidRoot, "could not resolve projects folder", err)
	}
	canonical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", newError(CodeInvalidRoot, "projects folder does not exist", err)
	}
	info, err := os.Stat(canonical)
	if err != nil {
		return "", newError(CodeInvalidRoot, "could not inspect projects folder", err)
	}
	if !info.IsDir() {
		return "", newError(CodeInvalidRoot, "projects folder is not a directory", nil)
	}
	return filepath.Clean(canonical), nil
}

// lockContext acquires a mutex while still allowing request cancellation.
func lockContext(ctx context.Context, mutex *sync.Mutex) error {
	acquired := make(chan struct{})
	go func() {
		mutex.Lock()
		close(acquired)
	}()
	select {
	case <-acquired:
		return nil
	case <-ctx.Done():
		// The waiter must eventually acquire and release the mutex.
		go func() {
			<-acquired
			mutex.Unlock()
		}()
		return ctx.Err()
	}
}

func installedViaHomebrew() bool {
	for _, prefix := range []string{"/opt/homebrew", "/usr/local"} {
		if info, err := os.Stat(filepath.Join(prefix, "Caskroom", "monogrove")); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

func preferredInstallDirs(architecture string) []string {
	if architecture == "arm64" {
		return []string{"/opt/homebrew/bin", "/usr/local/bin"}
	}
	return []string{"/usr/local/bin", "/opt/homebrew/bin"}
}

func (h *Host) installCLI(ctx context.Context) (any, error) {
	if err := lockContext(ctx, &h.session); err != nil {
		return nil, err
	}
	defer h.session.Unlock()

	source, err := h.deps.executablePath()
	if err != nil {
		return nil, newError(CodeInstallInvalidSource, "could not locate the bundled helper", err)
	}
	source, err = validateInstallSource(source, h.deps.testSource)
	if err != nil {
		return nil, err
	}
	destination, err := chooseInstallDestination(h.deps.installDirs)
	if err != nil {
		return nil, err
	}
	if err := installSymlink(source, destination); err != nil {
		return nil, err
	}
	return desktopprotocol.InstallCLIResult{Destination: destination}, nil
}

func validateInstallSource(raw string, testInjected bool) (string, error) {
	absolute, err := filepath.Abs(raw)
	if err != nil {
		return "", newError(CodeInstallInvalidSource, "invalid bundled helper path", err)
	}
	info, err := os.Lstat(absolute)
	if err != nil {
		return "", newError(CodeInstallInvalidSource, "the bundled helper was not found", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
		return "", newError(CodeInstallInvalidSource, "the bundled helper must be a non-symlinked executable file", nil)
	}
	canonical, err := filepath.EvalSymlinks(absolute)
	if err != nil || canonical != filepath.Clean(absolute) {
		return "", newError(CodeInstallInvalidSource, "the bundled helper path is not canonical", err)
	}
	resources := filepath.Dir(canonical)
	contents := filepath.Dir(resources)
	app := filepath.Dir(contents)
	validShape := filepath.Base(canonical) == "monogrove" &&
		filepath.Base(resources) == "Resources" &&
		filepath.Base(contents) == "Contents" &&
		strings.HasSuffix(filepath.Base(app), ".app")
	if !validShape {
		return "", newError(CodeInstallInvalidSource, "the helper is outside the application resources", nil)
	}
	if !testInjected {
		running, runningErr := os.Executable()
		if runningErr != nil {
			return "", newError(CodeInstallInvalidSource, "could not verify the running helper", runningErr)
		}
		runningAbs, runningErr := filepath.Abs(running)
		if runningErr != nil || filepath.Clean(runningAbs) != canonical {
			return "", newError(CodeInstallInvalidSource, "the helper source is not the running bundled helper", runningErr)
		}
	}
	return canonical, nil
}

func chooseInstallDestination(dirs []string) (string, error) {
	for _, dir := range dirs {
		clean := filepath.Clean(dir)
		if info, err := os.Stat(clean); err == nil && info.IsDir() {
			return filepath.Join(clean, "monogrove"), nil
		}
	}
	if len(dirs) == 0 {
		return "", newError(CodeInstallInvalidTarget, "no fixed CLI install destination is available", nil)
	}
	return filepath.Join(filepath.Clean(dirs[0]), "monogrove"), nil
}

func installSymlink(source, destination string) error {
	// Revalidate immediately before mutation to narrow symlink-swap windows.
	if _, err := validateInstallSource(source, true); err != nil {
		return err
	}
	dir := filepath.Dir(destination)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return installError(err)
	}
	// Only replace a link, which is what an earlier install or Homebrew made.
	if info, err := os.Lstat(destination); err == nil && info.Mode()&os.ModeSymlink == 0 {
		return newError(CodeInstallInvalidTarget, fmt.Sprintf("%s already exists and isn't a link; move it, then try again", destination), nil)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return installError(err)
	}

	// Symlink fails if the name is taken, so nothing is overwritten.
	temp := filepath.Join(dir, ".monogrove-link-"+rand.Text())
	if err := os.Symlink(source, temp); err != nil {
		return installError(err)
	}
	if err := os.Rename(temp, destination); err != nil {
		_ = os.Remove(temp)
		return installError(err)
	}
	return nil
}

func installError(err error) error {
	if errors.Is(err, os.ErrPermission) {
		return newError(CodeInstallPermission, "permission is required to install the command line tool", err)
	}
	return newError(CodeInstallFailed, "could not install the command line tool", err)
}
