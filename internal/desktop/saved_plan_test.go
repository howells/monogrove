package desktop

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/scanner"
)

func TestReviewedPlanSurvivesNewServiceAndRejectsChangedSelection(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"dependencies":{"react":"18.0.0"}}`), 0600)
	s := NewService(root)
	s.last = &groveapp.LoadResult{Scan: &scanner.ScanResult{Projects: []scanner.Project{{Name: "web", Path: root, Dependencies: []scanner.Dependency{{Name: "react", Current: "18.0.0", Latest: "19.0.0", Severity: scanner.Major}}}}}}
	plan, err := s.DryRunUpdate(context.Background(), UpdateRequest{Package: "react", Projects: []string{"web"}, Strategy: StrategyLatest})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SaveReviewedPlan(plan.PlanID); err != nil {
		t.Fatal(err)
	}
	next := NewService(root)
	req := UpdateRequest{PlanID: plan.PlanID, Package: "react", Projects: []string{"other"}, Strategy: StrategyLatest}
	if _, err = next.RunSavedPlan(context.Background(), req, nil); err == nil {
		t.Fatal("changed selection accepted")
	}
	req.Projects = []string{"web"}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	run, err := next.RunSavedPlan(ctx, req, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Projects) != 1 || run.Projects[0].OldVersion != "18.0.0" {
		t.Fatalf("lost reviewed targets: %+v", run)
	}
	if _, err = NewService(root).RunSavedPlan(ctx, req, nil); err == nil {
		t.Fatal("consumed plan reused")
	}
}
