package desktop

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/howells/monogrove/internal/scanner"
	"github.com/howells/monogrove/internal/updater"
)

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

// RunUpdate executes the selected update plan and reports project-by-project
// progress. Call DryRunUpdate first and show the returned commands to the user.
func (s *Service) RunUpdate(ctx context.Context, req UpdateRequest, progress func(UpdateProgress)) (*UpdateRun, error) {
	plan, err := s.reviewedPlan(req)
	if err != nil {
		return nil, err
	}
	run, err := s.runPlan(ctx, plan, progress)
	return run, explained(err)
}

// RunProjectUpdateAll executes a previously reviewed project-wide update plan.
func (s *Service) RunProjectUpdateAll(ctx context.Context, req ProjectUpdateRequest, progress func(UpdateProgress)) (*UpdateRun, error) {
	plan, err := s.reviewedProjectPlan(req)
	if err != nil {
		return nil, err
	}
	run, err := s.runPlan(ctx, plan, progress)
	return run, explained(err)
}

func (s *Service) runPlan(ctx context.Context, plan *UpdatePlan, progress func(UpdateProgress)) (*UpdateRun, error) {
	root, err := canonicalWorkspaceRoot(s.RootDir())
	if err != nil {
		return nil, err
	}
	release, err := lockWorkspaces(plan)
	if err != nil {
		return nil, err
	}
	defer release()
	if ctx.Err() == nil {
		if err := checkBaseline(ctx, root, plan, plan.Projects, true); err != nil {
			return nil, err
		}
	}
	if progress == nil {
		progress = func(UpdateProgress) {}
	}

	workspaces := []string{}
	for _, target := range plan.Projects {
		workspaces = append(workspaces, target.Workspace)
	}
	run := &UpdateRun{Package: plan.Package, Count: len(plan.Projects)}
	budget := newOutputBudget(maxAggregateUpdateOutputBytes)
	for i, target := range plan.Projects {
		if err := ctx.Err(); err != nil {
			target.Error = err.Error()
			run.Projects = append(run.Projects, target)
			progress(UpdateProgress{Package: target.Package, Done: i + 1, Total: run.Count, Finished: &target})
			for _, pending := range plan.Projects[i+1:] {
				pending.Error = "Not attempted: operation cancelled"
				run.Projects = append(run.Projects, pending)
			}
			break
		}
		progress(UpdateProgress{Package: target.Package, Done: i, Total: run.Count, Current: &target})
		contents := map[string][]byte{}
		for file := range plan.Baseline {
			if name := filepath.Base(file); name == "package.json" || name == "pnpm-workspace.yaml" {
				contents[file], _ = os.ReadFile(file) // the run checks that it's the reviewed one
			}
		}
		// If no command ran, any other change is someone else's, and wasn't reviewed.
		if runTarget(ctx, root, plan, &target) {
			recordChanges(&target, contents, plan.Baseline, workspaces)
		}
		budget.apply(&target)
		run.Projects = append(run.Projects, target)
		progress(UpdateProgress{Package: target.Package, Done: i + 1, Total: run.Count, Finished: &target})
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

// runTarget makes one reviewed change, and reports whether it got as far as
// running a command.
func runTarget(ctx context.Context, root string, plan *UpdatePlan, target *UpdateTarget) bool {
	if target.CatalogFile != "" {
		// Edit pnpm-workspace.yaml, then install at the workspace root. `pnpm add`
		// would replace the catalog reference with a version.
		validate := func() error {
			if err := checkBaseline(ctx, root, plan, []UpdateTarget{*target}, false); err != nil {
				return err
			}
			return validateCatalogTarget(root, target.Path, target.CatalogFile)
		}
		edited, err := updater.WriteCatalogVersion(ctx, target.CatalogFile, target.CatalogName, target.Package, target.NewVersion, validate)
		if err != nil {
			target.Error = err.Error()
			return false
		}
		plan.Baseline[target.CatalogFile] = scanner.InputHash(edited)
		result := updater.RunUpdate(ctx, target.Path, updater.PnpmInstall(), validate)
		result.MutationApplied = true
		result.OutcomeUnknown = !result.Success
		applyUpdateResult(target, result)
		target.ChangedFiles = []string{target.CatalogFile}
		return result.Started
	}

	command, err := targetCommand(ctx, *target)
	if err != nil {
		target.Error = err.Error()
		return false
	}
	validate := func() error {
		if err := checkBaseline(ctx, root, plan, []UpdateTarget{*target}, false); err != nil {
			return err
		}
		if target.LockRefresh { // a workspace's root needs no package.json
			_, err := validateDirectoryWithinRoot(root, target.Path, "workspace")
			return err
		}
		return validateManifestTarget(root, target.Path)
	}
	if err := checkYarn(ctx, *target, validate); err != nil {
		target.Error = err.Error()
		return false
	}
	result := updater.RunUpdate(ctx, target.Path, command, validate)
	applyUpdateResult(target, result)
	return result.Started
}

// targetCommand rebuilds a target's command from its parts, and refuses to
// return anything but the command that was reviewed.
func targetCommand(ctx context.Context, target UpdateTarget) (updater.Command, error) {
	var command updater.Command
	var err error
	if target.LockRefresh {
		command, err = refreshCommand(ctx, target.PackageManager, target.Package, target.Path)
	} else {
		command, err = updater.BuildUpdateCommand(packageManagerFromString(target.PackageManager), dependencyKindFromString(target.Kind),
			target.Package, target.RegistryName, target.NewVersion)
	}
	if err == nil && command.String() != target.Command {
		err = newServiceError(ErrorCodePlanMismatch, "the command would be %q, but %q was reviewed", command.String(), target.Command)
	}
	return command, err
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
