package desktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os/exec"
	"sort"

	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
	"github.com/howells/monogrove/internal/updater"
)

// UpdateStrategy controls how target versions are picked.
//   - "currentRange": the newest version allowed by package.json
//   - "security": the nearest published version that clears known advisories
//   - "nextMajor": the latest patch of the next available major
//   - "latest": the newest version
//   - "suggested": security where a package is vulnerable, otherwise latest. Only
//     a prompt can use it.
type UpdateStrategy string

const (
	StrategyCurrentRange UpdateStrategy = "currentRange"
	StrategySecurity     UpdateStrategy = "security"
	StrategyLatest       UpdateStrategy = "latest"
	StrategyNextMajor    UpdateStrategy = "nextMajor"
	StrategySuggested    UpdateStrategy = "suggested"
)

// UpdateRequest describes a selected package update from the GUI.
type UpdateRequest struct {
	PlanID   string         `json:"planId,omitempty"`
	Package  string         `json:"package"`
	Version  string         `json:"version,omitempty"` // the affected version a security fix is for; every one when empty
	Projects []string       `json:"projects"`
	Strategy UpdateStrategy `json:"strategy,omitempty"`
}

// ProjectUpdateRequest updates every outdated dependency in one or more
// projects with the same strategy.
type ProjectUpdateRequest struct {
	PlanID   string         `json:"planId,omitempty"`
	Projects []string       `json:"projects"`
	Strategy UpdateStrategy `json:"strategy,omitempty"`
}

// UpdatePlan describes a reviewed dry run. ProjectScope lists the projects a
// bulk plan covers. It is empty for per-package plans, which is how the runner
// tells the two apart.
type UpdatePlan struct {
	GitStatus map[string]string `json:"gitStatus,omitempty"`
	Baseline  map[string]string `json:"baseline,omitempty"`
	// Members has a hash of the list of packages in each workspace. One added
	// later would be installed too, without having been reviewed.
	Members          map[string]string `json:"members,omitempty"`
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
	// Installed is the version each project had installed when the plan was made.
	Installed map[string]string `json:"installed,omitempty"`
	// OtherVersions counts the packages that use each affected version this fix
	// was not asked to change.
	OtherVersions map[string]int `json:"otherVersions,omitempty"`
	// Private lists the packages here that came from a source with private ones
	// when the plan was made.
	Private []string `json:"private,omitempty"`
	// Workspace is the folder whose files the update may change: the monorepo,
	// or the project itself.
	Workspace      string               `json:"workspace,omitempty"`
	ChangedFiles   []string             `json:"changedFiles,omitempty"`
	Observed       []ObservedDependency `json:"observed,omitempty"`
	Package        string               `json:"package,omitempty"`
	Project        string               `json:"project"`
	Path           string               `json:"path"`
	PackageManager string               `json:"packageManager"`
	Kind           string               `json:"kind"`
	RegistryName   string               `json:"registryName,omitempty"`
	OldVersion     string               `json:"oldVersion"`
	NewVersion     string               `json:"newVersion"`
	Severity       string               `json:"severity"`
	Command        string               `json:"command"`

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

	// MissingPackageManager names the package manager when it isn't on $PATH, so
	// a plan can say so before anything runs.
	MissingPackageManager string `json:"missingPackageManager,omitempty"`
}

// DryRunUpdate returns the exact project commands that would be executed. The
// GUI uses this as the mandatory safety step before enabling mutation.
func (s *Service) DryRunUpdate(ctx context.Context, req UpdateRequest) (*UpdatePlan, error) {
	plan, err := s.planUpdate(ctx, req)
	return plan, explained(err)
}

func (s *Service) planUpdate(ctx context.Context, req UpdateRequest) (*UpdatePlan, error) {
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
	if err := s.finishPlan(ctx, plan, result, req.Version); err != nil {
		return nil, err
	}
	return plan, nil
}

// finishPlan adds what a run is checked against, then keeps the plan as the one
// that may be run. fixing is the version a security fix is for, or "" for all.
func (s *Service) finishPlan(ctx context.Context, plan *UpdatePlan, result *groveapp.LoadResult, fixing string) error {
	if err := attachBaseline(ctx, plan, result); err != nil {
		return err
	}
	_, reg, _, _ := s.loadState()
	for i := range plan.Projects {
		target := &plan.Projects[i]
		if target.Package == "" {
			target.Package = plan.Package
		}
		if _, err := exec.LookPath(target.PackageManager); err != nil {
			target.MissingPackageManager = target.PackageManager
		}
		for _, name := range []string{registryName(*target), target.SecurityPackage} {
			if name != "" && reg.MayBePrivate(name) {
				target.Private = append(target.Private, name)
			}
		}
		if fixing == "" {
			continue
		}
		for _, finding := range result.Findings {
			if finding.Package != plan.Package || finding.Version == fixing {
				continue
			}
			for version, count := range usesByVersion(finding.Instances, finding.Package, target.Consumers) {
				if target.OtherVersions == nil {
					target.OtherVersions = map[string]int{}
				}
				target.OtherVersions[version] = count
			}
		}
	}
	plan.ReviewNonce = rand.Text()
	plan.PlanID = updatePlanID(plan)

	s.mu.Lock()
	s.lastPlan = cloneUpdatePlan(plan)
	s.mu.Unlock()
	return nil
}

// DryRunProjectUpdateAll returns one reviewed command per outdated dependency
// across the selected project list. Nothing mutates until
// RunProjectUpdateAll consumes the returned plan ID.
func (s *Service) DryRunProjectUpdateAll(ctx context.Context, req ProjectUpdateRequest) (*UpdatePlan, error) {
	plan, err := s.planProjectUpdateAll(ctx, req)
	return plan, explained(err)
}

func (s *Service) planProjectUpdateAll(ctx context.Context, req ProjectUpdateRequest) (*UpdatePlan, error) {
	if req.Strategy == StrategySecurity {
		return nil, fmt.Errorf("security fixes are planned one package at a time")
	}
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
	if err := s.finishPlan(ctx, plan, result, ""); err != nil {
		return nil, err
	}
	return plan, nil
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
	clone.Baseline = maps.Clone(plan.Baseline)
	clone.Members = maps.Clone(plan.Members)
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

// BuildProjectUpdatePlan returns one update command per outdated dependency
// across the named projects, sorted by severity (worst first), then project,
// then package.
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
			command, err := updater.BuildUpdateCommand(project.PackageManager, dep.Kind, dep.Name, dep.RegistryName, targetVersion)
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
// See resolveTargetVersion for how each strategy picks a version.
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

	targets := []UpdateTarget{}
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
			command, err := updater.BuildUpdateCommand(project.PackageManager, dep.Kind, dep.Name, dep.RegistryName, targetVersion)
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
