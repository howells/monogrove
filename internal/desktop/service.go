// Package desktop provides Monogrove's scan, review and update workflows to the
// Mac app and the command line.
package desktop

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/howells/monogrove/internal/advisory"
	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/config"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
)

// Service owns the current desktop session state.
type Service struct {
	rootDir string
	reg     *registry.Client
	adv     *advisory.Client

	mu         sync.Mutex
	last       *groveapp.LoadResult
	lastFilter []string
	lastPlan   *UpdatePlan
	generation uint64
}

// NewService creates the desktop service for a filesystem root such as ~/Sites.
func NewService(rootDir string) *Service {
	return &Service{
		rootDir: rootDir,
		reg:     registry.New(registry.WithNPMConfigFromRoot(rootDir)),
		adv:     advisory.New(),
	}
}

// RootDir returns the current workspace root.
func (s *Service) RootDir() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rootDir
}

// SetRootDir replaces the workspace root. It also clears the cached snapshot
// and the project filter, which belong to the old root.
func (s *Service) SetRootDir(dir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rootDir = dir
	s.reg = registry.New(registry.WithNPMConfigFromRoot(dir))
	s.last = nil
	s.lastFilter = nil
	s.lastPlan = nil
	s.generation++
}

// LoadProgress is emitted while registry metadata is being fetched.
type LoadProgress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

// ServiceErrorCode is a stable, namespaced desktop error identifier. The
// private IPC host maps these codes without parsing human-readable messages.
type ServiceErrorCode string

const (
	ErrorCodeReviewRequired ServiceErrorCode = "desktop/review-required"
	ErrorCodeStalePlan      ServiceErrorCode = "desktop/stale-plan"
	ErrorCodePlanMismatch   ServiceErrorCode = "desktop/plan-mismatch"
	ErrorCodeUnsafePath     ServiceErrorCode = "desktop/unsafe-path"
	// ErrorCodeRefused covers every other reason a request can't be carried out.
	// The message says why, and is meant to be shown.
	ErrorCodeRefused ServiceErrorCode = "desktop/refused"
)

// ServiceError is returned for stable desktop workflow failures.
type ServiceError struct {
	Code    ServiceErrorCode
	Message string
}

func (e *ServiceError) Error() string { return e.Message }

// ErrorCode exposes the protocol-safe identifier without coupling callers to
// the concrete ServiceError type.
func (e *ServiceError) ErrorCode() string { return string(e.Code) }

// explained gives an uncoded error the code that lets its message reach the Mac
// app. Cancellation stays as it is.
func explained(err error) error {
	var coded *ServiceError
	if err == nil || errors.As(err, &coded) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return &ServiceError{Code: ErrorCodeRefused, Message: err.Error()}
}

func newServiceError(code ServiceErrorCode, format string, args ...any) error {
	return &ServiceError{Code: code, Message: fmt.Sprintf(format, args...)}
}

const maxAggregateUpdateOutputBytes = 8 * 1024 * 1024

// Load scans the root, fetches registry metadata, analyzes dependency drift, and
// stores the result for later update planning.
//
// projectFilter narrows analysis to the named projects. An empty filter
// loads everything.
func (s *Service) Load(ctx context.Context, projectFilter []string, progress func(LoadProgress)) (*Snapshot, error) {
	result, err := s.load(ctx, projectFilter, progress, true)
	if err != nil {
		return nil, err
	}
	prefs, err := config.LoadReviewPreferences()
	if err != nil {
		return nil, err
	}
	return NewSnapshot(result, projectFilter, prefs), nil
}

// LoadPackages is Load without the release notes, for callers that only plan
// updates.
func (s *Service) LoadPackages(ctx context.Context, projectFilter []string, progress func(LoadProgress)) (*groveapp.LoadResult, error) {
	return s.load(ctx, projectFilter, progress, false)
}

// Loaded returns what the last load found, or nil before the first.
func (s *Service) Loaded() *groveapp.LoadResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

func (s *Service) load(ctx context.Context, projectFilter []string, progress func(LoadProgress), releases bool) (*groveapp.LoadResult, error) {
	rootDir, reg, adv, generation := s.loadState()
	result, err := groveapp.Load(ctx, rootDir, reg, adv, projectFilter, func(done, total int) {
		if progress != nil {
			progress(LoadProgress{Done: done, Total: total})
		}
	})
	if err != nil {
		return nil, err
	}

	if releases {
		groveapp.LoadCheckouts(ctx, result)
		groveapp.LoadReleases(ctx, reg, result)
	}
	s.storeLoadResult(generation, result, projectFilter)
	return result, nil
}

func (s *Service) loadState() (string, *registry.Client, *advisory.Client, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rootDir, s.reg, s.adv, s.generation
}

func (s *Service) storeLoadResult(generation uint64, result *groveapp.LoadResult, projectFilter []string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if generation != s.generation {
		return false
	}
	s.last = result
	s.lastFilter = append([]string(nil), projectFilter...)
	s.lastPlan = nil
	return true
}

func (s *Service) ensureLoaded(ctx context.Context) (*groveapp.LoadResult, error) {
	s.mu.Lock()
	current := s.last
	filter := append([]string(nil), s.lastFilter...)
	s.mu.Unlock()
	if current != nil {
		return current, nil
	}
	_, err := s.Load(ctx, filter, nil)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last == nil {
		return nil, fmt.Errorf("workspace load was superseded before it could be stored")
	}
	return s.last, nil
}

// SetAdvisoryPermission records whether this package's name may be sent to the
// public advisory service.
func (s *Service) SetAdvisoryPermission(name string, allowed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if allowed && !s.reg.HasProjects() {
		// The permission is for the registry that the projects get it from.
		scan, err := scanner.New(s.rootDir).Scan()
		if err != nil {
			return err
		}
		s.reg.UseProjects(scan.Projects, scanner.ResolvedGraph(scan.Projects).Nodes)
	}
	if err := s.reg.SetAdvisoryPermission(name, allowed); err != nil {
		return explained(err)
	}
	s.last = nil
	s.lastPlan = nil
	s.generation++
	return nil
}
