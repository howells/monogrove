package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/howells/monogrove/internal/analyzer"
	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/config"
	"github.com/howells/monogrove/internal/guidance"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
)

func TestBuildUpdatePlanTargetsSelectedOutdatedProjects(t *testing.T) {
	result := &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Name:           "alpha",
				Path:           "/tmp/alpha",
				PackageManager: scanner.PNPM,
				Dependencies: []scanner.Dependency{
					{Name: "react", Current: "18.2.0", Latest: "19.2.5", Severity: scanner.Major},
				},
			},
			{
				Name:           "beta",
				Path:           "/tmp/beta",
				PackageManager: scanner.NPM,
				Dependencies: []scanner.Dependency{
					{Name: "react", Current: "19.2.5", Latest: "19.2.5", Severity: scanner.Current},
				},
			},
		},
	}

	targets, err := BuildUpdatePlan(result, nil, "react", []string{"alpha"}, "")
	if err != nil {
		t.Fatalf("BuildUpdatePlan returned error: %v", err)
	}
	if len(targets) != 1 {
		t.Fatalf("expected 1 target, got %d", len(targets))
	}
	if targets[0].Project != "alpha" {
		t.Fatalf("expected alpha target, got %q", targets[0].Project)
	}
	if targets[0].Command != "pnpm add react@19.2.5" {
		t.Fatalf("expected pnpm command, got %q", targets[0].Command)
	}
}

func TestNewSnapshotIncludesRegistryErrorDetails(t *testing.T) {
	result := &groveapp.LoadResult{
		Scan: &scanner.ScanResult{RootDir: "/tmp/sites"},
		RegistryErrors: map[string]error{
			"z-private": errors.New("404 Not Found"),
			"a-private": errors.New("authentication required"),
		},
	}

	snapshot := NewSnapshot(result, nil, &config.ReviewPreferences{})

	if snapshot.RegistryErrors != 2 {
		t.Fatalf("RegistryErrors = %d, want 2", snapshot.RegistryErrors)
	}
	if len(snapshot.RegistryErrorList) != 2 {
		t.Fatalf("RegistryErrorList length = %d, want 2", len(snapshot.RegistryErrorList))
	}
	if snapshot.RegistryErrorList[0].Package != "a-private" {
		t.Fatalf("first registry error package = %q, want sorted a-private", snapshot.RegistryErrorList[0].Package)
	}
	if snapshot.RegistryErrorList[0].Reason != "authentication required" {
		t.Fatalf("first registry error reason = %q", snapshot.RegistryErrorList[0].Reason)
	}
}

func TestNewSnapshotIncludesDependencyGuidance(t *testing.T) {
	result := &groveapp.LoadResult{
		Scan: &scanner.ScanResult{RootDir: "/tmp/sites"},
		Spreads: []analyzer.PackageSpread{{
			Name:          "lodash",
			LatestVersion: "4.17.21",
			ProjectCount:  1,
			VersionSpread: []analyzer.VersionUsage{{
				Version:  "4.17.21",
				Source:   scanner.VersionSourceManifest,
				Projects: []string{"web"},
				Severity: scanner.Current,
			}},
			Guidance: []guidance.Note{{
				ID:             "lodash-esm-tree-shaking",
				Category:       "Bundle note",
				Title:          "Lodash can be hard to tree-shake",
				Package:        "lodash",
				Suggested:      "lodash-es",
				Reason:         "Browser ESM apps often bundle less with ESM-first utility packages.",
				Confidence:     "high",
				Effort:         "small",
				WhenToIgnore:   "CJS-only Node tooling can ignore this.",
				Recommendation: "In browser ESM apps, lodash-es can tree-shake better.",
			}},
		}},
	}

	snapshot := NewSnapshot(result, nil, &config.ReviewPreferences{})
	if len(snapshot.Packages) != 1 {
		t.Fatalf("Packages length = %d, want 1", len(snapshot.Packages))
	}
	notes := snapshot.Packages[0].Guidance
	if len(notes) != 1 {
		t.Fatalf("Guidance length = %d, want 1", len(notes))
	}
	if notes[0].ID != "lodash-esm-tree-shaking" {
		t.Fatalf("Guidance ID = %q, want lodash-esm-tree-shaking", notes[0].ID)
	}
	if notes[0].Recommendation == "" || notes[0].WhenToIgnore == "" {
		t.Fatalf("Guidance missing editorial copy: %#v", notes[0])
	}
}

func TestBuildUpdatePlanRejectsSelectedCurrentProject(t *testing.T) {
	result := &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Name:           "beta",
				Path:           "/tmp/beta",
				PackageManager: scanner.NPM,
				Dependencies: []scanner.Dependency{
					{Name: "react", Current: "19.2.5", Latest: "19.2.5", Severity: scanner.Current},
				},
			},
		},
	}

	_, err := BuildUpdatePlan(result, nil, "react", []string{"beta"}, "")
	if err == nil {
		t.Fatal("expected current selected project to be rejected")
	}
}

func TestBuildUpdatePlanPreservesDependencyKindInCommand(t *testing.T) {
	result := &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Name:           "alpha",
				Path:           "/tmp/alpha",
				PackageManager: scanner.PNPM,
				Dependencies: []scanner.Dependency{
					{Name: "typescript", Current: "5.0.0", Latest: "6.0.3", Kind: scanner.Dev, Severity: scanner.Major},
				},
			},
		},
	}

	targets, err := BuildUpdatePlan(result, nil, "typescript", []string{"alpha"}, "")
	if err != nil {
		t.Fatalf("BuildUpdatePlan returned error: %v", err)
	}
	if targets[0].Kind != "dev" {
		t.Fatalf("Kind = %q, want dev", targets[0].Kind)
	}
	if targets[0].Command != "pnpm add -D typescript@6.0.3" {
		t.Fatalf("Command = %q, want pnpm add -D typescript@6.0.3", targets[0].Command)
	}
}

func TestBuildUpdatePlanPreservesNpmAliasSpec(t *testing.T) {
	result := &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Name:           "alpha",
				Path:           "/tmp/alpha",
				PackageManager: scanner.PNPM,
				Dependencies: []scanner.Dependency{
					{
						Name:         "palette",
						RegistryName: "@acme/palette",
						Current:      "0.10.0",
						Latest:       "0.11.0",
						Severity:     scanner.Minor,
					},
				},
			},
		},
	}

	targets, err := BuildUpdatePlan(result, nil, "palette", []string{"alpha"}, "")
	if err != nil {
		t.Fatalf("BuildUpdatePlan returned error: %v", err)
	}
	if targets[0].Command != "pnpm add palette@npm:@acme/palette@0.11.0" {
		t.Fatalf("Command = %q, want alias-preserving pnpm add", targets[0].Command)
	}
}

func TestBuildProjectUpdatePlanTargetsEveryOutdatedDependency(t *testing.T) {
	result := &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Name:           "alpha",
				Path:           "/tmp/alpha",
				PackageManager: scanner.PNPM,
				Dependencies: []scanner.Dependency{
					{Name: "react", Current: "18.2.0", Latest: "19.2.5", Severity: scanner.Major},
					{Name: "typescript", Current: "5.0.0", Latest: "6.0.3", Kind: scanner.Dev, Severity: scanner.Major},
					{Name: "zod", Current: "4.0.0", Latest: "4.0.0", Severity: scanner.Current},
				},
			},
		},
	}

	targets, err := BuildProjectUpdatePlan(result, nil, []string{"alpha"}, StrategyLatest)
	if err != nil {
		t.Fatalf("BuildProjectUpdatePlan returned error: %v", err)
	}
	if len(targets) != 2 {
		t.Fatalf("expected 2 targets, got %d", len(targets))
	}
	if targets[0].Package != "react" || targets[0].Command != "pnpm add react@19.2.5" {
		t.Fatalf("first target = %+v, want react production update", targets[0])
	}
	if targets[1].Package != "typescript" || targets[1].Command != "pnpm add -D typescript@6.0.3" {
		t.Fatalf("second target = %+v, want typescript dev update", targets[1])
	}
}

func TestBuildProjectUpdatePlanCanStairStepMajorUpdates(t *testing.T) {
	result := &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Name:           "alpha",
				Path:           "/tmp/alpha",
				PackageManager: scanner.PNPM,
				Dependencies: []scanner.Dependency{
					{Name: "react", Current: "17.0.2", Latest: "19.2.5", Severity: scanner.Major},
					{Name: "lodash", Current: "4.17.20", Latest: "4.17.21", Severity: scanner.Patch},
				},
			},
		},
	}
	registryData := map[string]*registry.PackageInfo{
		"react": {
			LatestVersion: "19.2.5",
			MajorTips: map[int]string{
				18: "18.3.1",
				19: "19.2.5",
			},
		},
	}

	targets, err := BuildProjectUpdatePlan(result, registryData, []string{"alpha"}, StrategyNextMajor)
	if err != nil {
		t.Fatalf("BuildProjectUpdatePlan returned error: %v", err)
	}
	if len(targets) != 2 {
		t.Fatalf("expected 2 targets, got %d", len(targets))
	}
	for _, target := range targets {
		switch target.Package {
		case "react":
			if target.NewVersion != "18.3.1" || target.Command != "pnpm add react@18.3.1" {
				t.Fatalf("react target = %+v, want next major tip", target)
			}
		case "lodash":
			if target.NewVersion != "4.17.21" || target.Command != "pnpm add lodash@4.17.21" {
				t.Fatalf("lodash target = %+v, want latest patch", target)
			}
		default:
			t.Fatalf("unexpected target: %+v", target)
		}
	}
}

func TestBuildProjectUpdatePlanCanStayWithinCurrentRange(t *testing.T) {
	result := &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Name:           "alpha",
				Path:           "/tmp/alpha",
				PackageManager: scanner.PNPM,
				Dependencies: []scanner.Dependency{
					{Name: "react", Range: "^17.0.0", Current: "17.0.2", Latest: "19.2.5", Severity: scanner.Major},
				},
			},
		},
	}

	targets, err := BuildProjectUpdatePlan(result, nil, []string{"alpha"}, StrategyCurrentRange)
	if err != nil {
		t.Fatalf("BuildProjectUpdatePlan returned error: %v", err)
	}
	if len(targets) != 1 {
		t.Fatalf("expected 1 target, got %d", len(targets))
	}
	if targets[0].NewVersion != "^17.0.0" || targets[0].Command != "pnpm add react@^17.0.0" {
		t.Fatalf("target = %+v, want package manager range update", targets[0])
	}
}

func TestBuildProjectUpdatePlanCurrentRangePreservesAliasSpec(t *testing.T) {
	result := &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Name:           "alpha",
				Path:           "/tmp/alpha",
				PackageManager: scanner.PNPM,
				Dependencies: []scanner.Dependency{
					{
						Name:         "palette",
						RegistryName: "@acme/palette",
						Range:        "npm:@acme/palette@^0.10.0",
						Current:      "0.10.0",
						Latest:       "0.11.0",
						Severity:     scanner.Minor,
					},
				},
			},
		},
	}

	targets, err := BuildProjectUpdatePlan(result, nil, []string{"alpha"}, StrategyCurrentRange)
	if err != nil {
		t.Fatalf("BuildProjectUpdatePlan returned error: %v", err)
	}
	if targets[0].NewVersion != "^0.10.0" || targets[0].Command != "pnpm add palette@npm:@acme/palette@^0.10.0" {
		t.Fatalf("target = %+v, want alias-preserving range update", targets[0])
	}
}

func TestBuildProjectUpdatePlanCurrentRangeSkipsUnsupportedSpecs(t *testing.T) {
	result := &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Name:           "alpha",
				Path:           "/tmp/alpha",
				PackageManager: scanner.PNPM,
				Dependencies: []scanner.Dependency{
					{Name: "typescript", Range: "catalog:", Current: "5.0.0", Latest: "6.0.3", Severity: scanner.Major},
				},
			},
		},
	}

	_, err := BuildProjectUpdatePlan(result, nil, []string{"alpha"}, StrategyCurrentRange)
	if err == nil {
		t.Fatal("expected unsupported current-range spec to produce no targets")
	}
}

func TestBuildProjectUpdatePlanUpdatesCatalogOnce(t *testing.T) {
	root := filepath.Join("/tmp", "ws")
	catalogDep := scanner.Dependency{
		Name:         "react",
		Current:      "19.2.5",
		Latest:       "19.3.0",
		Severity:     scanner.Minor,
		IsCatalog:    true,
		CatalogRange: "^19.2.5",
	}
	result := &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Name:           "ws/apps/a",
				Path:           filepath.Join(root, "apps/a"),
				MonorepoRoot:   root,
				PackageManager: scanner.PNPM,
				Dependencies:   []scanner.Dependency{catalogDep},
			},
			{
				Name:           "ws/apps/b",
				Path:           filepath.Join(root, "apps/b"),
				MonorepoRoot:   root,
				PackageManager: scanner.PNPM,
				Dependencies:   []scanner.Dependency{catalogDep},
			},
		},
	}

	targets, err := BuildProjectUpdatePlan(result, nil, []string{"ws/apps/a", "ws/apps/b"}, StrategyLatest)
	if err != nil {
		t.Fatalf("BuildProjectUpdatePlan returned error: %v", err)
	}
	// Both consumers share one catalog entry, so there must be exactly one edit.
	if len(targets) != 1 {
		t.Fatalf("expected 1 deduped catalog target, got %d: %+v", len(targets), targets)
	}
	tg := targets[0]
	if tg.CatalogFile != filepath.Join(root, "pnpm-workspace.yaml") {
		t.Fatalf("CatalogFile = %q, want the workspace pnpm-workspace.yaml", tg.CatalogFile)
	}
	if tg.CatalogName != "" {
		t.Fatalf("CatalogName = %q, want default catalog", tg.CatalogName)
	}
	if tg.Path != root {
		t.Fatalf("Path = %q, want workspace root %q (install dir)", tg.Path, root)
	}
	// Keep the caret so the catalog stays a range, not a pin.
	if tg.OldVersion != "^19.2.5" || tg.NewVersion != "^19.3.0" {
		t.Fatalf("version = %q -> %q, want ^19.2.5 -> ^19.3.0", tg.OldVersion, tg.NewVersion)
	}
	if tg.PackageManager != "pnpm" {
		t.Fatalf("PackageManager = %q, want pnpm", tg.PackageManager)
	}
}

func TestBuildProjectUpdatePlanCoversMultipleProjects(t *testing.T) {
	result := &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Name:           "alpha",
				Path:           "/tmp/alpha",
				PackageManager: scanner.PNPM,
				Dependencies: []scanner.Dependency{
					{Name: "react", Current: "18.2.0", Latest: "19.2.5", Severity: scanner.Major},
				},
			},
			{
				Name:           "beta",
				Path:           "/tmp/beta",
				PackageManager: scanner.PNPM,
				Dependencies: []scanner.Dependency{
					{Name: "lodash", Current: "4.17.20", Latest: "4.17.21", Severity: scanner.Patch},
				},
			},
			{
				Name:           "gamma",
				Path:           "/tmp/gamma",
				PackageManager: scanner.PNPM,
				Dependencies: []scanner.Dependency{
					{Name: "leftpad", Current: "1.0.0", Latest: "1.0.1", Severity: scanner.Patch},
				},
			},
		},
	}

	targets, err := BuildProjectUpdatePlan(result, nil, []string{"alpha", "beta"}, StrategyLatest)
	if err != nil {
		t.Fatalf("multi-project BuildProjectUpdatePlan returned error: %v", err)
	}
	if len(targets) != 2 {
		t.Fatalf("expected 2 targets across alpha+beta, got %d", len(targets))
	}
	for _, target := range targets {
		if target.Project == "gamma" {
			t.Fatalf("gamma should not be touched: %+v", target)
		}
	}
}

func TestBuildProjectUpdatePlanRejectsMissingProject(t *testing.T) {
	result := &scanner.ScanResult{
		Projects: []scanner.Project{
			{Name: "alpha", Path: "/tmp/alpha", PackageManager: scanner.PNPM},
		},
	}

	_, err := BuildProjectUpdatePlan(result, nil, []string{"alpha", "ghost"}, StrategyLatest)
	if err == nil {
		t.Fatal("expected missing project to surface as error")
	}
}

func TestBuildProjectUpdatePlanPreservesAliasSpec(t *testing.T) {
	result := &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Name:           "alpha",
				Path:           "/tmp/alpha",
				PackageManager: scanner.PNPM,
				Dependencies: []scanner.Dependency{
					{
						Name:         "palette",
						RegistryName: "@acme/palette",
						Current:      "0.10.0",
						Latest:       "0.11.0",
						Severity:     scanner.Minor,
					},
				},
			},
		},
	}

	targets, err := BuildProjectUpdatePlan(result, nil, []string{"alpha"}, StrategyLatest)
	if err != nil {
		t.Fatalf("BuildProjectUpdatePlan returned error: %v", err)
	}
	if targets[0].Command != "pnpm add palette@npm:@acme/palette@0.11.0" {
		t.Fatalf("Command = %q, want alias-preserving pnpm add", targets[0].Command)
	}
}

func TestReviewedPlanRequiresDryRunPlanID(t *testing.T) {
	svc := NewService(t.TempDir())

	_, err := svc.reviewedPlan(UpdateRequest{
		Package:  "react",
		Projects: []string{"alpha"},
	})
	if err == nil {
		t.Fatal("expected missing plan ID to be rejected")
	}
	if !hasCode(err, ErrorCodeReviewRequired) {
		t.Fatalf("error = %v, want %s", err, ErrorCodeReviewRequired)
	}
}

func TestReviewedPlanRejectsChangedSelection(t *testing.T) {
	svc := NewService(t.TempDir())
	plan := &UpdatePlan{
		Package:  "react",
		Strategy: StrategyNextMajor,
		Projects: []UpdateTarget{
			{Project: "alpha", Path: "/tmp/alpha", PackageManager: "pnpm", Kind: "production", OldVersion: "18.2.0", NewVersion: "19.2.5", Severity: "major", Command: "pnpm add react@19.2.5"},
		},
	}
	plan.Count = len(plan.Projects)
	plan.PlanID = updatePlanID(plan)
	svc.lastPlan = plan

	_, err := svc.reviewedPlan(UpdateRequest{
		PlanID:   plan.PlanID,
		Package:  "react",
		Projects: []string{"beta"},
		Strategy: StrategyNextMajor,
	})
	if err == nil {
		t.Fatal("expected changed project selection to be rejected")
	}
	if !hasCode(err, ErrorCodePlanMismatch) {
		t.Fatalf("error = %v, want %s", err, ErrorCodePlanMismatch)
	}
}

func TestReviewedProjectPlanRejectsChangedProject(t *testing.T) {
	svc := NewService(t.TempDir())
	plan := &UpdatePlan{
		Package:      "all packages",
		ProjectScope: []string{"alpha"},
		Strategy:     StrategyLatest,
		Projects: []UpdateTarget{
			{Package: "react", Project: "alpha", Path: "/tmp/alpha", PackageManager: "pnpm", Kind: "production", OldVersion: "18.2.0", NewVersion: "19.2.5", Severity: "major", Command: "pnpm add react@19.2.5"},
		},
	}
	plan.Count = len(plan.Projects)
	plan.PlanID = updatePlanID(plan)
	svc.lastPlan = plan

	_, err := svc.reviewedProjectPlan(ProjectUpdateRequest{
		PlanID:   plan.PlanID,
		Projects: []string{"beta"},
		Strategy: StrategyLatest,
	})
	if err == nil {
		t.Fatal("expected changed project to be rejected")
	}
}

func TestReviewedProjectPlanRejectsChangedStrategy(t *testing.T) {
	svc := NewService(t.TempDir())
	plan := &UpdatePlan{
		Package:      "all packages",
		ProjectScope: []string{"alpha"},
		Strategy:     StrategyNextMajor,
		Projects: []UpdateTarget{
			{Package: "react", Project: "alpha", Path: "/tmp/alpha", PackageManager: "pnpm", Kind: "production", OldVersion: "17.0.2", NewVersion: "18.3.1", Severity: "major", Command: "pnpm add react@18.3.1"},
		},
	}
	plan.Count = len(plan.Projects)
	plan.PlanID = updatePlanID(plan)
	svc.lastPlan = plan

	_, err := svc.reviewedProjectPlan(ProjectUpdateRequest{
		PlanID:   plan.PlanID,
		Projects: []string{"alpha"},
		Strategy: StrategyLatest,
	})
	if err == nil {
		t.Fatal("expected changed project strategy to be rejected")
	}
}

func TestReviewedPlanRejectsProjectWidePlan(t *testing.T) {
	svc := NewService(t.TempDir())
	plan := &UpdatePlan{
		Package:      "all packages",
		ProjectScope: []string{"alpha"},
		Projects: []UpdateTarget{
			{Package: "react", Project: "alpha", Path: "/tmp/alpha", PackageManager: "pnpm", Kind: "production", OldVersion: "18.2.0", NewVersion: "19.2.5", Severity: "major", Command: "pnpm add react@19.2.5"},
		},
	}
	plan.Count = len(plan.Projects)
	plan.PlanID = updatePlanID(plan)
	svc.lastPlan = plan

	_, err := svc.reviewedPlan(UpdateRequest{
		PlanID:   plan.PlanID,
		Package:  "all packages",
		Projects: []string{"alpha"},
	})
	if err == nil {
		t.Fatal("expected package update request to reject project-wide plan")
	}
}

func TestReviewedPlanReturnsStoredTargets(t *testing.T) {
	svc := NewService(t.TempDir())
	plan := &UpdatePlan{
		Package: "react",
		Projects: []UpdateTarget{
			{Project: "alpha", Path: "/tmp/alpha", PackageManager: "pnpm", Kind: "production", OldVersion: "18.2.0", NewVersion: "19.2.5", Severity: "major", Command: "pnpm add react@19.2.5"},
		},
	}
	plan.Count = len(plan.Projects)
	plan.PlanID = updatePlanID(plan)
	svc.lastPlan = plan

	got, err := svc.reviewedPlan(UpdateRequest{
		PlanID:   plan.PlanID,
		Package:  "react",
		Projects: []string{"alpha"},
	})
	if err != nil {
		t.Fatalf("reviewedPlan returned error: %v", err)
	}
	if got == plan {
		t.Fatal("reviewedPlan should return a clone")
	}
	if got.Projects[0].Command != plan.Projects[0].Command {
		t.Fatalf("Command = %q, want %q", got.Projects[0].Command, plan.Projects[0].Command)
	}
}

func TestRunUpdateRejectsReusedReviewedPlan(t *testing.T) {
	svc := NewService(t.TempDir())
	plan := &UpdatePlan{
		PlanID:  "plan-1",
		Package: "react",
		Count:   1,
		Projects: []UpdateTarget{
			{
				Project:        "alpha",
				Path:           t.TempDir(),
				PackageManager: "missing-test-pm",
				Kind:           "production",
				OldVersion:     "18.2.0",
				NewVersion:     "19.0.0",
				Severity:       "major",
				Command:        "missing-test-pm add react@19.0.0",
			},
		},
	}
	svc.lastPlan = plan

	_, _ = svc.RunUpdate(context.Background(), UpdateRequest{
		PlanID:   "plan-1",
		Package:  "react",
		Projects: []string{"alpha"},
	}, nil)

	_, err := svc.RunUpdate(context.Background(), UpdateRequest{
		PlanID:   "plan-1",
		Package:  "react",
		Projects: []string{"alpha"},
	}, nil)
	if err == nil {
		t.Fatal("expected consumed dry-run plan to be rejected")
	}
}

func TestRunUpdateAtomicallyConsumesReviewedPlan(t *testing.T) {
	root := t.TempDir()
	projectDir := filepath.Join(root, "alpha")
	if err := os.Mkdir(projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "package.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	started := filepath.Join(root, "started")
	release := filepath.Join(root, "release")
	defer func() { _ = os.WriteFile(release, []byte("release\n"), 0o644) }()
	npm := filepath.Join(binDir, "npm")
	script := "#!/bin/sh\n: > \"" + started + "\"\nwhile [ ! -f \"" + release + "\" ]; do sleep 0.02; done\n"
	if err := os.WriteFile(npm, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	svc := NewService(root)
	plan := testUpdatePlan("plan-atomic", projectDir, "alpha")
	svc.lastPlan = plan
	req := UpdateRequest{PlanID: plan.PlanID, Package: "react", Projects: []string{"alpha"}}

	var wg sync.WaitGroup
	wg.Add(1)
	var firstErr error
	go func() {
		defer wg.Done()
		_, firstErr = svc.RunUpdate(context.Background(), req, nil)
	}()
	waitForFile(t, started)

	_, secondErr := svc.RunUpdate(context.Background(), req, nil)
	if !hasCode(secondErr, ErrorCodeStalePlan) {
		t.Fatalf("second RunUpdate error = %v, want %s", secondErr, ErrorCodeStalePlan)
	}
	if err := os.WriteFile(release, []byte("go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if firstErr != nil {
		t.Fatalf("first RunUpdate returned error: %v", firstErr)
	}
}

func TestRunUpdateRejectsProjectSymlinkEscapeAtMutationTime(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "package.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	escaped := filepath.Join(root, "escaped")
	if err := os.Symlink(outside, escaped); err != nil {
		t.Fatal(err)
	}

	svc := NewService(root)
	plan := testUpdatePlan("plan-escape", escaped, "escaped")
	svc.lastPlan = plan

	run, err := svc.RunUpdate(context.Background(), UpdateRequest{
		PlanID: plan.PlanID, Package: "react", Projects: []string{"escaped"},
	}, nil)
	if err != nil {
		t.Fatalf("RunUpdate returned top-level error: %v", err)
	}
	if len(run.Projects) != 1 {
		t.Fatalf("result count = %d, want 1", len(run.Projects))
	}
	if !strings.Contains(run.Projects[0].Error, "symlink") && !strings.Contains(run.Projects[0].Error, "outside") {
		t.Fatalf("target error = %q, want unsafe-path rejection", run.Projects[0].Error)
	}
}

func TestRunUpdateCancellationPreventsLaterTargets(t *testing.T) {
	root := t.TempDir()
	binDir := t.TempDir()
	calls := filepath.Join(root, "calls")
	npm := filepath.Join(binDir, "npm")
	if err := os.WriteFile(npm, []byte("#!/bin/sh\necho call >> \""+calls+"\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	var targets []UpdateTarget
	for _, name := range []string{"alpha", "beta"} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		targets = append(targets, UpdateTarget{
			Package: "react", Workspace: dir, Project: name, Path: dir, PackageManager: "npm", Kind: "production",
			OldVersion: "18.0.0", NewVersion: "19.0.0", Command: "npm install react@19.0.0",
		})
	}
	plan := &UpdatePlan{PlanID: "plan-cancel", Package: "react", Count: 2, Projects: targets, Members: map[string]string{}}
	for _, target := range targets {
		plan.Members[target.Workspace] = membersHash(nil)
	}
	svc := NewService(root)
	svc.lastPlan = plan
	ctx, cancel := context.WithCancel(context.Background())

	run, err := svc.RunUpdate(ctx, UpdateRequest{
		PlanID: plan.PlanID, Package: "react", Projects: []string{"alpha", "beta"},
	}, func(progress UpdateProgress) {
		if progress.Done == 1 {
			cancel()
		}
	})
	if err != nil {
		t.Fatalf("RunUpdate returned error: %v", err)
	}
	got, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(string(got), "call"); count != 1 {
		t.Fatalf("package manager invocation count = %d, want 1", count)
	}
	if len(run.Projects) != 2 || !strings.Contains(run.Projects[1].Error, context.Canceled.Error()) {
		t.Fatalf("second target = %+v, want preserved cancellation result", run.Projects)
	}
}

func TestOutputBudgetMarksOmittedOutputAndPreservesMetadata(t *testing.T) {
	budget := newOutputBudget(maxAggregateUpdateOutputBytes)
	firstOutput := strings.Repeat("x", maxAggregateUpdateOutputBytes-1)
	first := UpdateTarget{Project: "alpha", Command: "npm install a", Success: true, Output: firstOutput}
	second := UpdateTarget{Project: "beta", Command: "npm install b", Error: "exit status 1", Output: "abcdef"}

	budget.apply(&first)
	budget.apply(&second)

	if first.Output != firstOutput || first.OutputOmitted {
		t.Fatalf("first target = %+v, want fully retained output", first)
	}
	if second.Output != "a" || !second.OutputOmitted {
		t.Fatalf("second target = %+v, want budgeted output with omission marker", second)
	}
	if second.Error != "exit status 1" || second.Command != "npm install b" {
		t.Fatalf("second target lost outcome metadata: %+v", second)
	}
}

func TestOutputBudgetBoundsTenThousandTargetsAndPreservesOutcomes(t *testing.T) {
	const targetCount = 10_000
	budget := newOutputBudget(maxAggregateUpdateOutputBytes)
	targets := make([]UpdateTarget, targetCount)
	retainedBytes := 0

	for i := range targets {
		targets[i] = UpdateTarget{
			Project:               "project",
			Command:               "npm install package",
			Error:                 "exit status 1",
			Output:                strings.Repeat("x", 16*1024),
			OutputTruncated:       true,
			MutationApplied:       i%2 == 0,
			OutcomeUnknown:        i%7 == 0,
			MissingPackageManager: "npm",
		}
		budget.apply(&targets[i])
		retainedBytes += len(targets[i].Output)
	}

	if retainedBytes > maxAggregateUpdateOutputBytes {
		t.Fatalf("retained output = %d bytes, want <= %d", retainedBytes, maxAggregateUpdateOutputBytes)
	}
	if !targets[len(targets)-1].OutputOmitted {
		t.Fatal("last target did not record that output was omitted")
	}
	for i, target := range targets {
		if target.Error != "exit status 1" || target.Command != "npm install package" {
			t.Fatalf("target %d lost status metadata: %+v", i, target)
		}
		if target.MutationApplied != (i%2 == 0) || target.OutcomeUnknown != (i%7 == 0) {
			t.Fatalf("target %d lost mutation metadata: %+v", i, target)
		}
		if target.MissingPackageManager != "npm" || !target.OutputTruncated {
			t.Fatalf("target %d lost tool/output metadata: %+v", i, target)
		}
	}
}

func TestValidateRegularFileWithinRootRejectsHardLinkAlias(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside-package.json")
	inside := filepath.Join(root, "package.json")
	if err := os.WriteFile(outside, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, inside); err != nil {
		t.Skipf("hard links are unavailable on this filesystem: %v", err)
	}

	err := validateRegularFileWithinRoot(root, inside, "project manifest")
	if err == nil {
		t.Fatal("hard-linked manifest was accepted")
	}
	var serviceErr *ServiceError
	if !errors.As(err, &serviceErr) || serviceErr.Code != ErrorCodeUnsafePath {
		t.Fatalf("error = %v, want %s", err, ErrorCodeUnsafePath)
	}
	if !strings.Contains(err.Error(), "hard-linked") {
		t.Fatalf("error = %q, want hard-link rejection", err)
	}
}

func testUpdatePlan(id, projectDir, projectName string) *UpdatePlan {
	return &UpdatePlan{
		Members: map[string]string{projectDir: membersHash(nil)},
		PlanID:  id, Package: "react", Count: 1,
		Projects: []UpdateTarget{{
			Package: "react", Workspace: projectDir, Project: projectName, Path: projectDir, PackageManager: "npm", Kind: "production",
			OldVersion: "18.0.0", NewVersion: "19.0.0", Severity: "major",
			Command: "npm install react@19.0.0",
		}},
	}
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", path)
}

func TestNewSnapshotIncludesAdvisoryErrorDetails(t *testing.T) {
	result := &groveapp.LoadResult{
		Scan: &scanner.ScanResult{RootDir: "/tmp/sites"},
		AdvisoryErrors: map[string]error{
			"z-private": errors.New("OSV returned 500"),
			"a-private": errors.New("advisory skipped for private registry"),
		},
		AdvisorySkips: map[string]error{
			"m-authenticated": registry.ErrAdvisoryAuthenticatedRegistry,
		},
	}

	snapshot := NewSnapshot(result, nil, &config.ReviewPreferences{})

	// The skipped package is not a failure.
	if snapshot.AdvisoryErrors != 2 {
		t.Fatalf("AdvisoryErrors = %d, want 2", snapshot.AdvisoryErrors)
	}
	if len(snapshot.AdvisoryErrorList) != 2 {
		t.Fatalf("AdvisoryErrorList length = %d, want 2", len(snapshot.AdvisoryErrorList))
	}
	if snapshot.AdvisoryErrorList[0].Package != "a-private" {
		t.Fatalf("first advisory error package = %q, want sorted a-private", snapshot.AdvisoryErrorList[0].Package)
	}
	if snapshot.AdvisoryErrorList[1].Package != "z-private" {
		t.Fatalf("second advisory error package = %q, want sorted z-private", snapshot.AdvisoryErrorList[1].Package)
	}
}

func TestLoadResultOnlyStoredForCurrentRootGeneration(t *testing.T) {
	svc := NewService("/old")
	startRoot, _, _, generation := svc.loadState()
	if startRoot != "/old" {
		t.Fatalf("start root = %q, want /old", startRoot)
	}

	svc.SetRootDir("/new")
	stored := svc.storeLoadResult(generation, &groveapp.LoadResult{
		Scan: &scanner.ScanResult{RootDir: "/old"},
	}, nil)
	if stored {
		t.Fatal("stale load generation should not be stored")
	}
	if svc.last != nil {
		t.Fatal("stale load result should not replace last snapshot")
	}

	_, _, _, currentGeneration := svc.loadState()
	stored = svc.storeLoadResult(currentGeneration, &groveapp.LoadResult{
		Scan:         &scanner.ScanResult{RootDir: "/new"},
		RegistryData: map[string]*registry.PackageInfo{},
	}, nil)
	if !stored {
		t.Fatal("current load generation should be stored")
	}
	if svc.last == nil || svc.last.Scan.RootDir != "/new" {
		t.Fatalf("last root = %v, want /new", svc.last)
	}
}

func hasCode(err error, code ServiceErrorCode) bool {
	var coded *ServiceError
	return errors.As(err, &coded) && coded.Code == code
}

func TestACatalogAliasKeepsItsRange(t *testing.T) {
	dep := scanner.Dependency{Name: "palette", RegistryName: "@acme/palette", CatalogRange: "npm:@acme/palette@^1.0.0", Latest: "2.0.0"}
	info := &registry.PackageInfo{Versions: []string{"1.0.0", "1.4.0", "2.0.0"}}
	for _, tc := range []struct {
		installed string
		strategy  UpdateStrategy
		want      string
	}{
		{"1.0.0", StrategyLatest, "^2.0.0"},
		{"1.0.0", StrategyCurrentRange, "^1.4.0"},
		{"1.4.0", StrategyCurrentRange, ""},
	} {
		dep.Current = tc.installed
		if got := catalogTargetVersion(dep, info, tc.strategy); got != tc.want {
			t.Errorf("%s with %s installed: got %q, want %q", tc.strategy, tc.installed, got, tc.want)
		}
	}
}

func TestARangeOfSeveralPartsIsNeverWidened(t *testing.T) {
	for wanted, prefix := range map[string]string{
		"^1.0.0": "^", ">=1.0.0": ">=", ">=1.0.0 <2.0.0": "", "^1.0.0 || ^2.0.0": "", "npm:lib@~1.0.0": "~",
	} {
		if got := rangePrefix(wanted); got != prefix {
			t.Errorf("rangePrefix(%q) = %q, want %q", wanted, got, prefix)
		}
	}
}

func TestTheNewestVersionInRangeIsNotAnUpdate(t *testing.T) {
	info := &registry.PackageInfo{Versions: []string{"1.0.0", "1.4.0", "2.0.0"}}
	for installed, want := range map[string]string{"1.0.0": "^1.0.0", "1.4.0": ""} {
		dep := scanner.Dependency{Name: "lib", Range: "^1.0.0", Current: installed, Latest: "2.0.0", Severity: scanner.Major}
		if got := resolveTargetVersion(dep, info, StrategyCurrentRange); got != want {
			t.Errorf("with %s installed: got %q, want %q", installed, got, want)
		}
	}
}
