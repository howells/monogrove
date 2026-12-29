package desktop

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/scanner"
)

func TestReviewedPlanBlocksChangedDependencyFile(t *testing.T) {
	root := t.TempDir()
	manifest := filepath.Join(root, "package.json")
	os.WriteFile(manifest, []byte(`{"dependencies":{"react":"18.0.0"}}`), 0600)
	s := NewService(root)
	s.last = &groveapp.LoadResult{Scan: &scanner.ScanResult{Projects: []scanner.Project{{Name: "web", Path: root, Dependencies: []scanner.Dependency{{Name: "react", Current: "18.0.0", Latest: "19.0.0", Severity: scanner.Major}}}}}}
	plan, err := s.DryRunUpdate(context.Background(), UpdateRequest{Package: "react", Projects: []string{"web"}})
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(manifest, []byte(`{"dependencies":{"react":"17.0.0"}}`), 0600)
	_, err = s.RunUpdate(context.Background(), UpdateRequest{PlanID: plan.PlanID, Package: "react", Projects: []string{"web"}}, nil)
	if err == nil {
		t.Fatal("modified dependency manifest accepted")
	}
}
func TestDirtyDependencyFilesBlockButUnrelatedChangesDoNot(t *testing.T) {
	root := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("%s: %v", b, e)
		}
	}
	os.WriteFile(filepath.Join(root, "package.json"), []byte("{}"), 0600)
	run("init", "-q")
	run("add", "package.json")
	run("-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-qm", "initial")
	os.WriteFile(filepath.Join(root, "notes.txt"), []byte("unrelated"), 0600)
	files := map[string]string{filepath.Join(root, "package.json"): ""}
	if err := checkDependencyGit(context.Background(), root, files); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "package.json"), []byte("{ }"), 0600)
	if err := checkDependencyGit(context.Background(), root, files); err == nil {
		t.Fatal("dirty dependency file accepted")
	}
}
