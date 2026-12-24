// Package desktop exposes Monogrove's core workflows in shapes that are convenient
// for a graphical desktop app.
package desktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/howells/monogrove/internal/advisory"
	"github.com/howells/monogrove/internal/analyzer"
	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/guidance"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
	"github.com/howells/monogrove/internal/updater"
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

// SetRootDir replaces the workspace root and invalidates any cached snapshot.
// The project filter is also reset — a filter scoped to one root is
// meaningless under another.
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

// GraphSummary is the load-response view of the resolved graph: per-project
// coverage only. The full node list stays inside the helper, where findings
// and investigation prompts already carry their own introducing paths;
// serialising every resolved instance made the response exceed the
// protocol frame limit on real workspace roots.
type GraphSummary struct {
	Coverage []scanner.GraphCoverage `json:"coverage"`
}

// Snapshot is the complete data model needed by the first desktop screen.
//
// Projects holds the analyzed (filtered) subset; AvailableProjects holds
// every project under the root so the picker UI can present the full list
// regardless of the active filter.
type Snapshot struct {
	Graph             *GraphSummary            `json:"graph,omitempty"`
	Findings          []SecurityFinding        `json:"findings,omitempty"`
	Releases          []registry.Release       `json:"releases,omitempty"`
	AdvisoryChecks    map[string]scanner.Check `json:"advisoryChecks,omitempty"`
	RootDir           string                   `json:"rootDir"`
	Stats             Stats                    `json:"stats"`
	Packages          []PackageSpread          `json:"packages"`
	Projects          []Project                `json:"projects"`
	AvailableProjects []ProjectListing         `json:"availableProjects"`
	ProjectFilter     []string                 `json:"projectFilter"`
	RegistryErrors    int                      `json:"registryErrors"`
	RegistryErrorList []RegistryError          `json:"registryErrorDetails"`
	AdvisoryErrors    int                      `json:"advisoryErrors"`
	AdvisoryErrorList []RegistryError          `json:"advisoryErrorDetails"`
}

type RegistryError struct {
	Package string `json:"package"`
	Reason  string `json:"reason"`
}

// ProjectListing is the lightweight project shape used for the project picker.
// Unlike Project, it doesn't require analysis — just enumeration.
//
// MonorepoRoot is the path to the parent monorepo root, empty for standalone
// projects. IsMonorepoRoot is true when this listing IS itself a monorepo
// root — its workspace packages reference its path via MonorepoRoot.
// Together these let the picker render a hierarchical tree.
type ProjectListing struct {
	Name           string `json:"name"`
	Path           string `json:"path"`
	PackageManager string `json:"packageManager"`
	MonorepoRoot   string `json:"monorepoRoot,omitempty"`
	IsMonorepoRoot bool   `json:"isMonorepoRoot,omitempty"`
	Group          string `json:"group,omitempty"`
}

type Stats struct {
	TotalProjects int   `json:"totalProjects"`
	TotalDeps     int   `json:"totalDependencies"`
	UniqueDeps    int   `json:"uniqueDependencies"`
	CurrentCount  int   `json:"currentCount"`
	PatchCount    int   `json:"patchCount"`
	MinorCount    int   `json:"minorCount"`
	MajorCount    int   `json:"majorCount"`
	CriticalCount int   `json:"criticalCount"`
	ScanTimeMs    int64 `json:"scanTimeMs"`
}

type Project struct {
	Name            string `json:"name"`
	Path            string `json:"path"`
	PackageManager  string `json:"packageManager"`
	DependencyCount int    `json:"dependencyCount"`
	OutdatedCount   int    `json:"outdatedCount"`
}

type PackageSpread struct {
	RegistryName  string                     `json:"registryName,omitempty"`
	Checks        []analyzer.DependencyCheck `json:"checks,omitempty"`
	Name          string                     `json:"name"`
	LatestVersion string                     `json:"latestVersion"`
	ProjectCount  int                        `json:"projectCount"`
	IsInternal    bool                       `json:"isInternal"`
	IsCatalog     bool                       `json:"isCatalog,omitempty"`
	WorstSeverity string                     `json:"worstSeverity"`
	VersionSpread []VersionUsage             `json:"versionSpread"`
	// Advisories is the deduped list of CVE/GHSA advisories for this package.
	// Populated when any project's installed version is in the affected range.
	// Drives the shield icon + advisory list in the detail pane.
	Advisories []AdvisoryRef `json:"advisories,omitempty"`
	// Guidance is a small set of editorial, non-security notes: deprecated
	// packages, stable platform replacements, or common modern alternatives.
	// These are intentionally dismissible in the frontend.
	Guidance []DependencyGuidance `json:"guidance,omitempty"`
}

// AdvisoryRef is the lightweight per-package advisory shape exposed to the UI.
type AdvisoryRef struct {
	ID       string `json:"id"`       // GHSA-... or CVE-...
	Summary  string `json:"summary"`  // one-line description
	Severity string `json:"severity"` // "LOW" | "MODERATE" | "HIGH" | "CRITICAL"
	URL      string `json:"url,omitempty"`
}

// DependencyGuidance is a lightweight, dismissible editorial note exposed to the UI.
type DependencyGuidance struct {
	ID             string `json:"id"`
	Category       string `json:"category"`
	Title          string `json:"title"`
	Package        string `json:"package"`
	Suggested      string `json:"suggested"`
	Reason         string `json:"reason"`
	Confidence     string `json:"confidence"`
	Effort         string `json:"effort"`
	WhenToIgnore   string `json:"whenToIgnore"`
	Recommendation string `json:"recommendation"`
	Prompt         string `json:"prompt"`
	ReviewedAt     string `json:"reviewedAt"`
}

type VersionUsage struct {
	Version  string   `json:"version"`
	Source   string   `json:"source"`
	Projects []string `json:"projects"`
	Severity string   `json:"severity"`
}

// UpdateStrategy controls how target versions are picked for major bumps.
//   - "currentRange" — ask the package manager for the newest version allowed by package.json
//   - "nextMajor"    — stair-step to the next available major's latest patch
//   - "latest"       — go straight to the newest version
type UpdateStrategy string

const (
	StrategyCurrentRange UpdateStrategy = "currentRange"
	StrategySecurity     UpdateStrategy = "security"
	StrategyLatest       UpdateStrategy = "latest"
	StrategyNextMajor    UpdateStrategy = "nextMajor"
)

// ServiceErrorCode is a stable, namespaced desktop error identifier. The
// private IPC host maps these codes without parsing human-readable messages.
type ServiceErrorCode string

const (
	ErrorCodeReviewRequired ServiceErrorCode = "desktop/review-required"
	ErrorCodeStalePlan      ServiceErrorCode = "desktop/stale-plan"
	ErrorCodePlanMismatch   ServiceErrorCode = "desktop/plan-mismatch"
	ErrorCodeUnsafePath     ServiceErrorCode = "desktop/unsafe-path"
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

// IsServiceErrorCode reports whether err carries the requested stable code.
func IsServiceErrorCode(err error, code ServiceErrorCode) bool {
	var serviceErr *ServiceError
	return errors.As(err, &serviceErr) && serviceErr.Code == code
}

func newServiceError(code ServiceErrorCode, format string, args ...any) error {
	return &ServiceError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// UpdateRequest describes a selected package update from the GUI.
type UpdateRequest struct {
	PlanID   string         `json:"planId,omitempty"`
	Package  string         `json:"package"`
	Version  string         `json:"version,omitempty"` // the affected version a security fix is for; every one when empty
	Projects []string       `json:"projects"`
	Strategy UpdateStrategy `json:"strategy,omitempty"`
}

// ProjectUpdateRequest describes a project-scoped bulk update — every
// outdated dependency across one or more projects is moved according to the
// requested strategy. Single-project requests pass a one-element Projects list.
type ProjectUpdateRequest struct {
	PlanID   string         `json:"planId,omitempty"`
	Projects []string       `json:"projects"`
	Strategy UpdateStrategy `json:"strategy,omitempty"`
}

// UpdatePlan describes a reviewed dry-run. ProjectScope is set for
// project-scoped bulk plans (one entry per project the user picked); it's
// the discriminator the runner uses to tell project-scoped from
// per-package plans.
type UpdatePlan struct {
	GitStatus        map[string]string `json:"gitStatus,omitempty"`
	Baseline         map[string]string `json:"baseline,omitempty"`
	ImpactedProjects []string          `json:"impactedProjects,omitempty"`
	Verification     string            `json:"verification,omitempty"`
	Selection        []string          `json:"selection"`
	ReviewNonce      string            `json:"reviewNonce,omitempty"`
	PlanID           string            `json:"planId"`
	Package          string            `json:"package"`
	ProjectScope     []string          `json:"projectScope,omitempty"`
	Strategy         UpdateStrategy    `json:"strategy,omitempty"`
	Count            int               `json:"count"`
	Projects         []UpdateTarget    `json:"projects"`
}

type UpdateTarget struct {
	SecurityObserved []ObservedDependency `json:"securityObserved,omitempty"`
	SecurityVerified bool                 `json:"securityVerified,omitempty"`
	Consumers        []string             `json:"consumers,omitempty"`
	LockRefresh      bool                 `json:"lockRefresh,omitempty"`
	SecurityPackage  string               `json:"securityPackage,omitempty"`
	OtherVersions    []string             `json:"otherVersions,omitempty"` // affected versions this fix was not asked for
	ChangedFiles     []string             `json:"changedFiles,omitempty"`
	Observed         []ObservedDependency `json:"observed,omitempty"`
	Package          string               `json:"package,omitempty"`
	Project          string               `json:"project"`
	Path             string               `json:"path"`
	PackageManager   string               `json:"packageManager"`
	Kind             string               `json:"kind"`
	RegistryName     string               `json:"registryName,omitempty"`
	OldVersion       string               `json:"oldVersion"`
	NewVersion       string               `json:"newVersion"`
	Severity         string               `json:"severity"`
	Command          string               `json:"command"`

	// CatalogFile/CatalogName are set when this target updates a pnpm catalog
	// entry rather than a package.json dependency. The runner edits the entry
	// in CatalogFile and runs `pnpm install` at Path instead of `pnpm add`.
	CatalogFile string `json:"catalogFile,omitempty"`
	CatalogName string `json:"catalogName,omitempty"`

	Success bool   `json:"success,omitempty"`
	Error   string `json:"error,omitempty"`
	Output  string `json:"output,omitempty"`

	OutputTruncated bool `json:"outputTruncated,omitempty"`
	OutputOmitted   bool `json:"outputOmitted,omitempty"`
	MutationApplied bool `json:"mutationApplied,omitempty"`
	OutcomeUnknown  bool `json:"outcomeUnknown,omitempty"`

	// MissingPackageManager is the PM binary name when this target failed
	// because the binary wasn't on $PATH. The frontend uses this to group
	// identical failures into a single banner.
	MissingPackageManager string `json:"missingPackageManager,omitempty"`
}

type UpdateProgress struct {
	Package  string        `json:"package"`
	Done     int           `json:"done"`
	Total    int           `json:"total"`
	Current  *UpdateTarget `json:"current,omitempty"`
	Finished *UpdateTarget `json:"finished,omitempty"`
}

type UpdateRun struct {
	Verification string         `json:"verification,omitempty"`
	Package      string         `json:"package"`
	Count        int            `json:"count"`
	Updated      int            `json:"updated"`
	Projects     []UpdateTarget `json:"projects"`
}

const maxAggregateUpdateOutputBytes = 8 * 1024 * 1024

// Load scans the root, fetches registry metadata, analyzes dependency drift, and
// stores the result for later update planning.
//
// projectFilter narrows analysis to the named projects. An empty filter
// loads everything.
func (s *Service) Load(ctx context.Context, projectFilter []string, progress func(LoadProgress)) (*Snapshot, error) {
	rootDir, reg, adv, generation := s.loadState()
	result, err := groveapp.Load(ctx, rootDir, reg, adv, projectFilter, func(done, total int) {
		if progress != nil {
			progress(LoadProgress{Done: done, Total: total})
		}
	})
	if err != nil {
		return nil, err
	}

	s.storeLoadResult(generation, result, projectFilter)

	return NewSnapshot(result, projectFilter), nil
}

// DryRunUpdate returns the exact project commands that would be executed. The
// GUI uses this as the mandatory safety step before enabling mutation.
func (s *Service) DryRunUpdate(ctx context.Context, req UpdateRequest) (*UpdatePlan, error) {
	result, err := s.ensureLoaded(ctx)
	if err != nil {
		return nil, err
	}
	strategy := normalizeUpdateStrategy(req.Strategy)
	var targets []UpdateTarget
	if strategy == StrategySecurity {
		targets, err = securityTargets(result, req.Package, req.Version, req.Projects)
		if err == nil {
			var transitive []UpdateTarget
			transitive, err = s.transitiveSecurityTargets(ctx, result, req.Package, req.Version, req.Projects)
			// pnpm leaves transitive copies alone once a direct one is up to date.
			targets = append(transitive, targets...)
		}
		for _, finding := range result.Findings {
			if req.Version == "" || finding.Package != req.Package || finding.Version == req.Version {
				continue
			}
			for i := range targets {
				targets[i].OtherVersions = append(targets[i].OtherVersions, finding.Version)
			}
		}
	} else {
		targets, err = BuildUpdatePlan(result.Scan, result.RegistryData, req.Package, req.Projects, strategy)
	}
	if err != nil {
		return nil, err
	}
	plan := &UpdatePlan{
		Package:   req.Package,
		Selection: append([]string{}, req.Projects...),
		Strategy:  strategy,
		Count:     len(targets),
		Projects:  targets,
	}
	if err := attachBaseline(ctx, plan, result); err != nil {
		return nil, err
	}
	plan.ReviewNonce = rand.Text()
	plan.PlanID = updatePlanID(plan)

	s.mu.Lock()
	s.lastPlan = cloneUpdatePlan(plan)
	s.mu.Unlock()

	return plan, nil
}

// DryRunProjectUpdateAll returns one reviewed command per outdated dependency
// across the selected project list. Nothing mutates until
// RunProjectUpdateAll consumes the returned plan ID.
func (s *Service) DryRunProjectUpdateAll(ctx context.Context, req ProjectUpdateRequest) (*UpdatePlan, error) {
	result, err := s.ensureLoaded(ctx)
	if err != nil {
		return nil, err
	}
	if len(req.Projects) == 0 {
		return nil, fmt.Errorf("at least one project is required")
	}
	strategy := normalizeUpdateStrategy(req.Strategy)
	targets, err := BuildProjectUpdatePlan(result.Scan, result.RegistryData, req.Projects, strategy)
	if err != nil {
		return nil, err
	}
	scope := append([]string(nil), req.Projects...)
	sort.Strings(scope)
	plan := &UpdatePlan{
		Package:      "all packages",
		ProjectScope: scope,
		Strategy:     strategy,
		Count:        len(targets),
		Projects:     targets,
	}
	if err := attachBaseline(ctx, plan, result); err != nil {
		return nil, err
	}
	plan.ReviewNonce = rand.Text()
	plan.PlanID = updatePlanID(plan)

	s.mu.Lock()
	s.lastPlan = cloneUpdatePlan(plan)
	s.mu.Unlock()

	return plan, nil
}

// RunUpdate executes the selected update plan and reports project-by-project
// progress. Call DryRunUpdate first and show the returned commands to the user.
func (s *Service) RunUpdate(ctx context.Context, req UpdateRequest, progress func(UpdateProgress)) (*UpdateRun, error) {
	plan, err := s.reviewedPlan(req)
	if err != nil {
		return nil, err
	}
	return s.runPlan(ctx, plan, progress)
}

// RunProjectUpdateAll executes a previously reviewed project-wide update plan.
func (s *Service) RunProjectUpdateAll(ctx context.Context, req ProjectUpdateRequest, progress func(UpdateProgress)) (*UpdateRun, error) {
	plan, err := s.reviewedProjectPlan(req)
	if err != nil {
		return nil, err
	}
	return s.runPlan(ctx, plan, progress)
}

func (s *Service) runPlan(ctx context.Context, plan *UpdatePlan, progress func(UpdateProgress)) (*UpdateRun, error) {
	if ctx.Err() == nil {
		if err := checkBaseline(ctx, plan.Baseline, true); err != nil {
			return nil, err
		}
	}
	targets := plan.Projects
	root, err := canonicalWorkspaceRoot(s.RootDir())
	if err != nil {
		return nil, err
	}

	run := &UpdateRun{Package: plan.Package, Count: len(targets)}
	budget := newOutputBudget(maxAggregateUpdateOutputBytes)
	for i, target := range targets {
		targetPackage := target.Package
		if targetPackage == "" {
			targetPackage = plan.Package
		}
		target.Package = targetPackage
		if err := ctx.Err(); err != nil {
			target.Error = err.Error()
			target.OutcomeUnknown = false
			run.Projects = append(run.Projects, target)
			if progress != nil {
				progress(UpdateProgress{Package: targetPackage, Done: i + 1, Total: len(targets), Finished: &target})
			}
			for _, pending := range targets[i+1:] {
				pending.Error = "Not attempted: operation cancelled"
				run.Projects = append(run.Projects, pending)
			}
			break
		}
		if progress != nil {
			progress(UpdateProgress{
				Package: targetPackage,
				Done:    i,
				Total:   len(targets),
				Current: &target,
			})
		}

		if target.CatalogFile != "" {
			// Catalog update: edit pnpm-workspace.yaml, then install at the
			// workspace root. Never `pnpm add` (that would de-catalog the ref).
			validate := func() error {
				if err := checkBaseline(ctx, plan.Baseline, false); err != nil {
					return err
				}
				return validateCatalogTarget(root, target.Path, target.CatalogFile)
			}
			res := updater.RunCatalogUpdateValidated(
				ctx, target.Path, target.CatalogFile, target.CatalogName, targetPackage, target.NewVersion,
				validate,
			)
			applyUpdateResult(&target, res)
			recordChanges(&target, plan.Baseline)
			budget.apply(&target)
			if target.Success {
				run.Updated++
			}
			run.Projects = append(run.Projects, target)
			if progress != nil {
				progress(UpdateProgress{Package: targetPackage, Done: i + 1, Total: len(targets), Finished: &target})
			}
			continue
		}

		command, err := updater.BuildUpdateCommandForDependencySpec(
			packageManagerFromString(target.PackageManager),
			dependencyKindFromString(target.Kind),
			targetPackage,
			target.RegistryName,
			target.NewVersion,
		)
		if target.LockRefresh {
			command, err = refreshCommand(target.PackageManager, targetPackage)
		}
		if err != nil {
			target.Error = err.Error()
			run.Projects = append(run.Projects, target)
			if progress != nil {
				progress(UpdateProgress{Package: targetPackage, Done: i + 1, Total: len(targets), Finished: &target})
			}
			continue
		}
		target.Command = command.String()
		validate := func() error {
			if err := checkBaseline(ctx, plan.Baseline, false); err != nil {
				return err
			}
			return validateManifestTarget(root, target.Path)
		}
		res := updater.RunUpdateValidated(ctx, target.Path, command, validate)
		applyUpdateResult(&target, res)
		recordChanges(&target, plan.Baseline)
		budget.apply(&target)
		if target.Success {
			run.Updated++
		}
		run.Projects = append(run.Projects, target)

		if progress != nil {
			progress(UpdateProgress{
				Package:  targetPackage,
				Done:     i + 1,
				Total:    len(targets),
				Finished: &target,
			})
		}
	}

	if ctx.Err() == nil {
		s.observeRun(ctx, run)
	} else {
		observationCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		s.observeRun(observationCtx, run)
		cancel()
	}
	return run, nil
}

func (s *Service) reviewedPlan(req UpdateRequest) (*UpdatePlan, error) {
	if req.PlanID == "" {
		return nil, newServiceError(ErrorCodeReviewRequired, "run a dry run before updating")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.lastPlan == nil || s.lastPlan.PlanID != req.PlanID {
		return nil, newServiceError(ErrorCodeStalePlan, "this dry-run plan is out of date; run a new dry run before updating")
	}
	if s.lastPlan.Package != req.Package {
		return nil, newServiceError(ErrorCodePlanMismatch, "dry-run plan package mismatch")
	}
	if len(s.lastPlan.ProjectScope) != 0 {
		return nil, newServiceError(ErrorCodePlanMismatch, "dry-run plan type mismatch")
	}
	if normalizeUpdateStrategy(s.lastPlan.Strategy) != normalizeUpdateStrategy(req.Strategy) {
		return nil, newServiceError(ErrorCodePlanMismatch, "dry-run plan strategy mismatch")
	}
	if (s.lastPlan.Selection != nil && !sameStringSet(s.lastPlan.Selection, req.Projects)) || (s.lastPlan.Selection == nil && !sameProjectSet(s.lastPlan.Projects, req.Projects)) {
		return nil, newServiceError(ErrorCodePlanMismatch, "dry-run plan project selection mismatch")
	}

	plan := cloneUpdatePlan(s.lastPlan)
	s.lastPlan = nil
	return plan, nil
}

func (s *Service) reviewedProjectPlan(req ProjectUpdateRequest) (*UpdatePlan, error) {
	if req.PlanID == "" {
		return nil, newServiceError(ErrorCodeReviewRequired, "run a dry run before updating")
	}
	if len(req.Projects) == 0 {
		return nil, fmt.Errorf("at least one project is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.lastPlan == nil || s.lastPlan.PlanID != req.PlanID {
		return nil, newServiceError(ErrorCodeStalePlan, "this dry-run plan is out of date; run a new dry run before updating")
	}
	if !sameStringSet(s.lastPlan.ProjectScope, req.Projects) {
		return nil, newServiceError(ErrorCodePlanMismatch, "dry-run plan project mismatch")
	}
	if normalizeUpdateStrategy(s.lastPlan.Strategy) != normalizeUpdateStrategy(req.Strategy) {
		return nil, newServiceError(ErrorCodePlanMismatch, "dry-run plan strategy mismatch")
	}

	plan := cloneUpdatePlan(s.lastPlan)
	s.lastPlan = nil
	return plan, nil
}

// sameStringSet returns true when both slices contain the same names,
// independent of order. Used to validate that a project-scoped run hits
// exactly the same projects the dry-run reviewed.
func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	counts := make(map[string]int, len(a))
	for _, v := range a {
		counts[v]++
	}
	for _, v := range b {
		counts[v]--
		if counts[v] < 0 {
			return false
		}
	}
	return true
}

func normalizeUpdateStrategy(strategy UpdateStrategy) UpdateStrategy {
	if strategy == StrategySecurity {
		return strategy
	}
	if strategy == StrategyCurrentRange {
		return StrategyCurrentRange
	}
	if strategy == StrategyNextMajor {
		return StrategyNextMajor
	}
	return StrategyLatest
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

func (s *Service) clearReviewedPlan(planID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastPlan != nil && s.lastPlan.PlanID == planID {
		s.lastPlan = nil
	}
}

func applyUpdateResult(target *UpdateTarget, result *updater.UpdateResult) {
	target.Success = result.Success
	target.Error = result.Error
	target.Output = result.Output
	target.OutputTruncated = result.OutputTruncated
	target.MutationApplied = result.MutationApplied
	target.OutcomeUnknown = result.OutcomeUnknown
	target.MissingPackageManager = result.MissingPackageManager
}

type outputBudget struct {
	remaining int
}

func newOutputBudget(maxBytes int) *outputBudget {
	if maxBytes < 0 {
		maxBytes = 0
	}
	return &outputBudget{remaining: maxBytes}
}

func (b *outputBudget) apply(target *UpdateTarget) {
	if len(target.Output) <= b.remaining {
		b.remaining -= len(target.Output)
		return
	}
	if b.remaining > 0 {
		target.Output = target.Output[:b.remaining]
		b.remaining = 0
	} else {
		target.Output = ""
	}
	target.OutputOmitted = true
}

func canonicalWorkspaceRoot(root string) (string, error) {
	if root == "" {
		return "", newServiceError(ErrorCodeUnsafePath, "projects folder is empty")
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return "", newServiceError(ErrorCodeUnsafePath, "resolve projects folder: %v", err)
	}
	canonical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", newServiceError(ErrorCodeUnsafePath, "resolve projects folder: %v", err)
	}
	info, err := os.Lstat(canonical)
	if err != nil {
		return "", newServiceError(ErrorCodeUnsafePath, "inspect projects folder: %v", err)
	}
	if !info.IsDir() {
		return "", newServiceError(ErrorCodeUnsafePath, "projects folder is not a directory")
	}
	return filepath.Clean(canonical), nil
}

func validateManifestTarget(root, projectDir string) error {
	canonicalDir, err := validateDirectoryWithinRoot(root, projectDir, "project directory")
	if err != nil {
		return err
	}
	return validateRegularFileWithinRoot(root, filepath.Join(canonicalDir, "package.json"), "project manifest")
}

func validateCatalogTarget(root, installDir, catalogFile string) error {
	if _, err := validateDirectoryWithinRoot(root, installDir, "catalog install directory"); err != nil {
		return err
	}
	return validateRegularFileWithinRoot(root, catalogFile, "catalog file")
}

func validateDirectoryWithinRoot(root, path, label string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", newServiceError(ErrorCodeUnsafePath, "%s must be absolute", label)
	}
	clean := filepath.Clean(path)
	info, err := os.Lstat(clean)
	if err != nil {
		return "", newServiceError(ErrorCodeUnsafePath, "inspect %s: %v", label, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", newServiceError(ErrorCodeUnsafePath, "%s must not be a symlink", label)
	}
	if !info.IsDir() {
		return "", newServiceError(ErrorCodeUnsafePath, "%s is not a directory", label)
	}
	canonical, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", newServiceError(ErrorCodeUnsafePath, "resolve %s: %v", label, err)
	}
	if !pathIsWithinRoot(root, canonical) {
		return "", newServiceError(ErrorCodeUnsafePath, "%s is outside the projects folder", label)
	}
	return canonical, nil
}

func validateRegularFileWithinRoot(root, path, label string) error {
	if !filepath.IsAbs(path) {
		return newServiceError(ErrorCodeUnsafePath, "%s must be absolute", label)
	}
	clean := filepath.Clean(path)
	info, err := os.Lstat(clean)
	if err != nil {
		return newServiceError(ErrorCodeUnsafePath, "inspect %s: %v", label, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return newServiceError(ErrorCodeUnsafePath, "%s must not be a symlink", label)
	}
	if !info.Mode().IsRegular() {
		return newServiceError(ErrorCodeUnsafePath, "%s is not a regular file", label)
	}
	if hasMultipleHardLinks(info) {
		return newServiceError(
			ErrorCodeUnsafePath,
			"%s must not be hard-linked outside the workspace",
			label,
		)
	}
	canonical, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return newServiceError(ErrorCodeUnsafePath, "resolve %s: %v", label, err)
	}
	if !pathIsWithinRoot(root, canonical) {
		return newServiceError(ErrorCodeUnsafePath, "%s is outside the projects folder", label)
	}
	return nil
}

func pathIsWithinRoot(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func updatePlanID(plan *UpdatePlan) string {
	copy := *plan
	copy.PlanID = ""
	body, _ := json.Marshal(copy)
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])[:24]
}

func cloneUpdatePlan(plan *UpdatePlan) *UpdatePlan {
	if plan == nil {
		return nil
	}
	clone := *plan
	if plan.Baseline != nil {
		clone.Baseline = make(map[string]string, len(plan.Baseline))
		for k, v := range plan.Baseline {
			clone.Baseline[k] = v
		}
	}
	clone.ImpactedProjects = append([]string(nil), plan.ImpactedProjects...)
	clone.Projects = append([]UpdateTarget(nil), plan.Projects...)
	if plan.Selection != nil {
		clone.Selection = append([]string{}, plan.Selection...)
	}
	clone.ProjectScope = append([]string(nil), plan.ProjectScope...)
	return &clone
}

func sameProjectSet(targets []UpdateTarget, projects []string) bool {
	if len(targets) != len(projects) {
		return false
	}
	counts := make(map[string]int, len(targets))
	for _, target := range targets {
		counts[target.Project]++
	}
	for _, project := range projects {
		counts[project]--
		if counts[project] < 0 {
			return false
		}
	}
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

// BuildProjectUpdatePlan returns one update command per outdated dependency
// across the named projects. Targets are sorted by severity (worst first)
// then project then package so the dry-run preview presents the riskiest
// changes up top regardless of how many projects the user picked.
func BuildProjectUpdatePlan(
	result *scanner.ScanResult,
	registryData map[string]*registry.PackageInfo,
	projectNames []string,
	strategy UpdateStrategy,
) ([]UpdateTarget, error) {
	if result == nil {
		return nil, fmt.Errorf("no scan result available")
	}
	if len(projectNames) == 0 {
		return nil, fmt.Errorf("at least one project is required")
	}

	wanted := make(map[string]struct{}, len(projectNames))
	for _, name := range projectNames {
		if name == "" {
			return nil, fmt.Errorf("project name cannot be blank")
		}
		wanted[name] = struct{}{}
	}

	matched := make(map[string]struct{}, len(wanted))
	seenCatalog := make(map[string]struct{})
	targets := make([]UpdateTarget, 0)
	for _, project := range result.Projects {
		if _, ok := wanted[project.Name]; !ok {
			continue
		}
		matched[project.Name] = struct{}{}

		for _, dep := range project.Dependencies {
			if dep.Severity <= scanner.Current {
				continue
			}
			var pkgInfo *registry.PackageInfo
			if registryData != nil {
				pkgInfo = registryData[dep.RegistryPackageName()]
			}
			// Cataloged deps are updated by editing pnpm-workspace.yaml, never
			// by `pnpm add` (which would replace the catalog: ref with a pin).
			if dep.IsCatalog {
				if target, ok := newCatalogTarget(project, dep, pkgInfo, strategy, seenCatalog); ok {
					targets = append(targets, target)
				}
				continue
			}
			targetVersion := resolveTargetVersion(dep, pkgInfo, strategy)
			if targetVersion == "" {
				if strategy == StrategyCurrentRange {
					continue
				}
				targetVersion = "latest"
			}
			command, err := updater.BuildUpdateCommandForDependencySpec(project.PackageManager, dep.Kind, dep.Name, dep.RegistryName, targetVersion)
			if err != nil {
				return nil, err
			}
			targets = append(targets, UpdateTarget{
				Package:        dep.Name,
				Project:        project.Name,
				Path:           project.Path,
				PackageManager: project.PackageManager.String(),
				Kind:           dep.Kind.String(),
				RegistryName:   dep.RegistryName,
				OldVersion:     dep.Current,
				NewVersion:     targetVersion,
				Severity:       dep.Severity.String(),
				Command:        command.String(),
			})
		}
	}

	if len(matched) != len(wanted) {
		var missing []string
		for name := range wanted {
			if _, ok := matched[name]; !ok {
				missing = append(missing, name)
			}
		}
		sort.Strings(missing)
		return nil, fmt.Errorf("project(s) not found: %v", missing)
	}

	sort.SliceStable(targets, func(i, j int) bool {
		if targets[i].Severity != targets[j].Severity {
			return severityRank(targets[i].Severity) > severityRank(targets[j].Severity)
		}
		if targets[i].Project != targets[j].Project {
			return targets[i].Project < targets[j].Project
		}
		return targets[i].Package < targets[j].Package
	})

	if len(targets) == 0 {
		return nil, fmt.Errorf("no outdated packages found in selected project(s)")
	}
	return targets, nil
}

// BuildUpdatePlan finds outdated package usages in the selected project subset.
//
// The strategy controls major-bump targeting: "latest" jumps to the newest
// version (default behavior); "nextMajor" picks the latest patch of the next
// available major above the project's current version (stair-step upgrade).
// For patch and minor severities, strategy is ignored — there's no risk
// asymmetry to manage.
func BuildUpdatePlan(
	result *scanner.ScanResult,
	registryData map[string]*registry.PackageInfo,
	packageName string,
	projects []string,
	strategy UpdateStrategy,
) ([]UpdateTarget, error) {
	if result == nil {
		return nil, fmt.Errorf("no scan result available")
	}
	if err := updater.ValidatePackageName(packageName); err != nil {
		return nil, err
	}

	projectFilter := make(map[string]struct{}, len(projects))
	for _, project := range projects {
		projectFilter[project] = struct{}{}
	}

	var targets []UpdateTarget
	matched := make(map[string]struct{})
	seenCatalog := make(map[string]struct{})
	for _, project := range result.Projects {
		if len(projectFilter) > 0 {
			if _, ok := projectFilter[project.Name]; !ok {
				continue
			}
		}
		for _, dep := range project.Dependencies {
			if dep.Name != packageName || dep.Severity <= scanner.Current {
				continue
			}
			var pkgInfo *registry.PackageInfo
			if registryData != nil {
				pkgInfo = registryData[dep.RegistryPackageName()]
			}
			// Cataloged deps update the catalog once (deduped) rather than each
			// consuming package.json, so a shared package resolves to one edit.
			if dep.IsCatalog {
				matched[project.Name] = struct{}{}
				if target, ok := newCatalogTarget(project, dep, pkgInfo, strategy, seenCatalog); ok {
					targets = append(targets, target)
				}
				continue
			}
			targetVersion := resolveTargetVersion(dep, pkgInfo, strategy)
			if targetVersion == "" && strategy == StrategyCurrentRange {
				continue
			}
			command, err := updater.BuildUpdateCommandForDependencySpec(project.PackageManager, dep.Kind, dep.Name, dep.RegistryName, targetVersion)
			if err != nil {
				return nil, err
			}
			matched[project.Name] = struct{}{}
			targets = append(targets, UpdateTarget{
				Package:        dep.Name,
				Project:        project.Name,
				Path:           project.Path,
				PackageManager: project.PackageManager.String(),
				Kind:           dep.Kind.String(),
				RegistryName:   dep.RegistryName,
				OldVersion:     dep.Current,
				NewVersion:     targetVersion,
				Severity:       dep.Severity.String(),
				Command:        command.String(),
			})
		}
	}

	if len(projectFilter) > 0 {
		var missing []string
		for project := range projectFilter {
			if _, ok := matched[project]; !ok {
				missing = append(missing, project)
			}
		}
		if len(missing) > 0 {
			sort.Strings(missing)
			return nil, fmt.Errorf("package %q is not outdated in selected project(s): %v", packageName, missing)
		}
	}

	sort.SliceStable(targets, func(i, j int) bool {
		if targets[i].Severity != targets[j].Severity {
			return severityRank(targets[i].Severity) > severityRank(targets[j].Severity)
		}
		return targets[i].Project < targets[j].Project
	})
	return targets, nil
}

func NewSnapshot(result *groveapp.LoadResult, projectFilter []string) *Snapshot {
	projects := make([]Project, 0, len(result.Scan.Projects))
	for _, project := range result.Scan.Projects {
		projects = append(projects, Project{
			Name:            project.Name,
			Path:            project.Path,
			PackageManager:  project.PackageManager.String(),
			DependencyCount: len(project.Dependencies),
			OutdatedCount:   project.TotalOutdated(),
		})
	}
	sort.Slice(projects, func(i, j int) bool {
		return projects[i].Name < projects[j].Name
	})

	available := make([]ProjectListing, 0, len(result.AllProjects))
	for _, project := range result.AllProjects {
		available = append(available, ProjectListing{
			Name:           project.Name,
			Path:           project.Path,
			PackageManager: project.PackageManager.String(),
			MonorepoRoot:   project.MonorepoRoot,
			IsMonorepoRoot: project.IsMonorepoRoot,
			Group:          project.GroupDir,
		})
	}
	sort.Slice(available, func(i, j int) bool {
		return available[i].Name < available[j].Name
	})

	packages := make([]PackageSpread, 0, len(result.Spreads))
	for _, spread := range result.Spreads {
		packages = append(packages, newPackageSpread(spread, result.AdvisoryData))
	}

	registryErrors := make([]RegistryError, 0, len(result.RegistryErrors))
	for packageName, err := range result.RegistryErrors {
		reason := "unknown registry error"
		if err != nil {
			reason = err.Error()
		}
		registryErrors = append(registryErrors, RegistryError{
			Package: packageName,
			Reason:  reason,
		})
	}
	sort.Slice(registryErrors, func(i, j int) bool {
		return registryErrors[i].Package < registryErrors[j].Package
	})

	// The native snapshot predates the distinction between a failed advisory
	// request and an intentional privacy skip. Keep its wire contract stable by
	// exposing both as "not checked" details; the reason tells the UI which case
	// occurred, while CLI/TUI presentation can label them separately.
	advisoryErrors := make([]RegistryError, 0, len(result.AdvisoryErrors)+len(result.AdvisorySkips))
	appendAdvisoryDetails := func(entries map[string]error, fallback string) {
		for packageName, err := range entries {
			reason := fallback
			if err != nil {
				reason = err.Error()
			}
			advisoryErrors = append(advisoryErrors, RegistryError{
				Package: packageName,
				Reason:  reason,
			})
		}
	}
	appendAdvisoryDetails(result.AdvisoryErrors, "unknown advisory error")
	appendAdvisoryDetails(result.AdvisorySkips, "skipped to keep private package names private")
	sort.Slice(advisoryErrors, func(i, j int) bool {
		return advisoryErrors[i].Package < advisoryErrors[j].Package
	})

	filter := append([]string(nil), projectFilter...)
	if filter == nil {
		filter = []string{} // serialize as `[]`, not `null`
	}

	return &Snapshot{Graph: &GraphSummary{Coverage: result.Coverage}, Findings: securityFindings(result.Findings), Releases: result.Releases, AdvisoryChecks: result.AdvisoryChecks,
		RootDir: result.Scan.RootDir,
		Stats: Stats{
			TotalProjects: result.Stats.TotalProjects,
			TotalDeps:     result.Stats.TotalDeps,
			UniqueDeps:    result.Stats.UniqueDeps,
			CurrentCount:  result.Stats.CurrentCount,
			PatchCount:    result.Stats.PatchCount,
			MinorCount:    result.Stats.MinorCount,
			MajorCount:    result.Stats.MajorCount,
			CriticalCount: result.Stats.CriticalCount,
			ScanTimeMs:    result.Stats.ScanTimeMs,
		},
		Packages:          packages,
		Projects:          projects,
		AvailableProjects: available,
		ProjectFilter:     filter,
		RegistryErrors:    len(result.RegistryErrors),
		RegistryErrorList: registryErrors,
		AdvisoryErrors:    len(advisoryErrors),
		AdvisoryErrorList: advisoryErrors,
	}
}

func newPackageSpread(spread analyzer.PackageSpread, advisoryData map[string][]advisory.Advisory) PackageSpread {
	usages := make([]VersionUsage, 0, len(spread.VersionSpread))
	for _, usage := range spread.VersionSpread {
		projects := append([]string(nil), usage.Projects...)
		sort.Strings(projects)
		usages = append(usages, VersionUsage{
			Version:  usage.Version,
			Source:   string(usage.Source),
			Projects: projects,
			Severity: usage.Severity.String(),
		})
	}

	// Filter advisories down to the ones that actually affect a version we
	// have installed. The full list from OSV may include advisories for
	// other version ranges that nobody in this workspace uses.
	affecting := map[string]bool{}
	for _, check := range spread.Checks {
		for _, id := range check.Advisories {
			affecting[id] = true
		}
	}
	var advisories []AdvisoryRef
	registryName := spread.RegistryName
	if registryName == "" {
		registryName = spread.Name
	}
	for _, a := range advisoryData[registryName] {
		if affecting[a.ID] {
			delete(affecting, a.ID)
			advisories = append(advisories, AdvisoryRef{
				ID:       a.ID,
				Summary:  a.Summary,
				Severity: string(a.Severity),
				URL:      a.URL,
			})
		}
	}
	// Worst severity first so the UI shows the scariest at the top.
	sort.SliceStable(advisories, func(i, j int) bool {
		return advisorySeverityRank(advisories[i].Severity) > advisorySeverityRank(advisories[j].Severity)
	})

	return PackageSpread{
		Name:          spread.Name,
		RegistryName:  spread.RegistryName,
		Checks:        spread.Checks,
		LatestVersion: spread.LatestVersion,
		ProjectCount:  spread.ProjectCount,
		IsInternal:    spread.IsInternal,
		IsCatalog:     spread.IsCatalog,
		WorstSeverity: spread.WorstSeverity.String(),
		VersionSpread: usages,
		Advisories:    advisories,
		Guidance:      dependencyGuidance(spread.Guidance),
	}
}

func dependencyGuidance(notes []guidance.Note) []DependencyGuidance {
	if len(notes) == 0 {
		return nil
	}
	out := make([]DependencyGuidance, 0, len(notes))
	for _, note := range notes {
		out = append(out, DependencyGuidance{
			ID:             note.ID,
			Category:       note.Category,
			Title:          note.Title,
			Package:        note.Package,
			Suggested:      note.Suggested,
			Reason:         note.Reason,
			Confidence:     note.Confidence,
			Effort:         note.Effort,
			WhenToIgnore:   note.WhenToIgnore,
			Recommendation: note.Recommendation,
			Prompt:         note.Prompt,
			ReviewedAt:     note.ReviewedAt,
		})
	}
	return out
}

func advisorySeverityRank(s string) int {
	switch s {
	case "CRITICAL":
		return 4
	case "HIGH":
		return 3
	case "MODERATE":
		return 2
	case "LOW":
		return 1
	}
	return 0
}

func packageManagerFromString(name string) scanner.PackageManager {
	switch name {
	case "pnpm":
		return scanner.PNPM
	case "yarn":
		return scanner.Yarn
	case "bun":
		return scanner.Bun
	default:
		return scanner.NPM
	}
}

func dependencyKindFromString(name string) scanner.DependencyKind {
	if name == "optional" {
		return scanner.Optional
	}
	if name == "peer" {
		return scanner.Peer
	}
	if name == "dev" {
		return scanner.Dev
	}
	return scanner.Production
}

// resolveTargetVersion picks the install target for a dep based on strategy.
//
// For "currentRange": keep the package.json range and let the package manager
// resolve the newest lockfile version still allowed by that declaration.
//
// For "nextMajor" + a major/critical severity: walk pkgInfo.MajorTips to find
// the smallest major above the dep's current major, and return that major's
// latest patch. This handles skipped majors gracefully — if the package went
// v3 → v5 with no v4, a v3 project's "next" still resolves to v5's tip.
//
// Patch and minor bumps use dep.Latest for "nextMajor" — there's no
// stair-stepping to do, and the user wouldn't expect their patch updates to be
// artificially held back.
//
// If the strategy can't be honored (no MajorTips, no next major found, or
// dep version is unparseable), we fall back to dep.Latest. The user gets the
// safer default behavior rather than an error.
// catalogRootFor returns the workspace root whose pnpm-workspace.yaml holds the
// catalog for this project.
func catalogRootFor(p scanner.Project) string {
	if p.MonorepoRoot != "" {
		return p.MonorepoRoot
	}
	return p.Path
}

// rangePrefix returns the leading semver-range operator of a range:
// "^19.2.5" -> "^", ">=1.2.0" -> ">=", "4.4.0" -> "".
func rangePrefix(r string) string {
	i := 0
	for i < len(r) && (r[i] < '0' || r[i] > '9') {
		i++
	}
	return r[:i]
}

func catalogPrefixLabel(catalogName string) string {
	if catalogName == "" {
		return "catalog: "
	}
	return "catalog[" + catalogName + "]: "
}

// catalogTargetVersion computes the new value to write into the catalog for a
// cataloged dependency, resolved against the catalog's declared range and
// keeping its range operator so the catalog stays a range rather than a pin.
func catalogTargetVersion(dep scanner.Dependency, pkgInfo *registry.PackageInfo, strategy UpdateStrategy) string {
	shadow := dep
	shadow.Range = dep.CatalogRange // currentRange resolves against the catalog's range
	base := resolveTargetVersion(shadow, pkgInfo, strategy)
	if base == "" {
		return ""
	}
	if strategy == StrategyCurrentRange {
		return base
	}
	return rangePrefix(dep.CatalogRange) + base
}

// newCatalogTarget builds a deduped catalog update target. A catalog entry is
// shared by every consuming package, so seen (keyed by file+catalog+package)
// collapses those into a single update. Returns ok=false for a duplicate or
// when no target version can be resolved.
func newCatalogTarget(
	project scanner.Project,
	dep scanner.Dependency,
	pkgInfo *registry.PackageInfo,
	strategy UpdateStrategy,
	seen map[string]struct{},
) (UpdateTarget, bool) {
	root := catalogRootFor(project)
	catalogFile := filepath.Join(root, "pnpm-workspace.yaml")
	key := catalogFile + "\x00" + dep.CatalogName + "\x00" + dep.Name
	if _, dup := seen[key]; dup {
		return UpdateTarget{}, false
	}
	newValue := catalogTargetVersion(dep, pkgInfo, strategy)
	if newValue == "" {
		return UpdateTarget{}, false
	}
	seen[key] = struct{}{}
	return UpdateTarget{
		Package:        dep.Name,
		Project:        filepath.Base(root),
		Path:           root,
		PackageManager: "pnpm",
		Kind:           dep.Kind.String(),
		RegistryName:   dep.RegistryName,
		OldVersion:     dep.CatalogRange,
		NewVersion:     newValue,
		Severity:       dep.Severity.String(),
		Command: fmt.Sprintf(
			"pnpm-workspace.yaml %s%s -> %s, then pnpm install",
			catalogPrefixLabel(dep.CatalogName), dep.Name, newValue,
		),
		CatalogFile: catalogFile,
		CatalogName: dep.CatalogName,
	}, true
}

func resolveTargetVersion(dep scanner.Dependency, pkgInfo *registry.PackageInfo, strategy UpdateStrategy) string {
	if strategy == StrategyCurrentRange {
		return currentRangeTarget(dep)
	}
	if strategy != StrategyNextMajor {
		return dep.Latest
	}
	if dep.Severity != scanner.Major && dep.Severity != scanner.Critical {
		return dep.Latest
	}
	if pkgInfo == nil || len(pkgInfo.MajorTips) == 0 {
		return dep.Latest
	}
	currentMajor, ok := parseMajor(dep.Current)
	if !ok {
		return dep.Latest
	}
	// Walk tips, find smallest major strictly greater than current.
	bestMajor := -1
	for major := range pkgInfo.MajorTips {
		if major > currentMajor && (bestMajor == -1 || major < bestMajor) {
			bestMajor = major
		}
	}
	if bestMajor == -1 {
		return dep.Latest
	}
	return pkgInfo.MajorTips[bestMajor]
}

func currentRangeTarget(dep scanner.Dependency) string {
	r := strings.TrimSpace(dep.Range)
	if r == "" || strings.ContainsAny(r, " \t\r\n") {
		return ""
	}
	if strings.HasPrefix(r, "workspace:") ||
		strings.HasPrefix(r, "file:") ||
		strings.HasPrefix(r, "link:") ||
		strings.HasPrefix(r, "portal:") ||
		strings.HasPrefix(r, "catalog:") ||
		strings.HasPrefix(r, "git:") ||
		strings.HasPrefix(r, "git+") ||
		strings.HasPrefix(r, "http:") ||
		strings.HasPrefix(r, "https:") {
		return ""
	}
	if strings.HasPrefix(r, "npm:") {
		if version, ok := aliasTargetVersion(r); ok {
			return version
		}
		return ""
	}
	return r
}

func aliasTargetVersion(spec string) (string, bool) {
	target := strings.TrimPrefix(strings.TrimSpace(spec), "npm:")
	separator := strings.LastIndex(target, "@")
	if separator <= 0 || separator == len(target)-1 {
		return "", false
	}
	return target[separator+1:], true
}

// parseMajor extracts the major version from a semver string like "4.5.4".
// Returns false for unparseable input (workspace refs, URLs, etc.).
func parseMajor(version string) (int, bool) {
	v := strings.TrimLeft(strings.TrimSpace(version), "^~>=<v ")
	dotIdx := strings.IndexByte(v, '.')
	if dotIdx <= 0 {
		// Single-segment version like "4" — treat the whole thing as major.
		major, err := strconv.Atoi(v)
		if err != nil {
			return 0, false
		}
		return major, true
	}
	major, err := strconv.Atoi(v[:dotIdx])
	if err != nil {
		return 0, false
	}
	return major, true
}

func severityRank(severity string) int {
	switch severity {
	case "critical":
		return 5
	case "major":
		return 4
	case "minor":
		return 3
	case "patch":
		return 2
	case "current":
		return 1
	default:
		return 0
	}
}

// SetAdvisoryPermission records an explicit package-scoped public disclosure decision.
func (s *Service) SetAdvisoryPermission(name string, allowed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.reg.SetAdvisoryPermission(name, allowed); err != nil {
		return err
	}
	s.last = nil
	s.lastPlan = nil
	s.generation++
	return nil
}
