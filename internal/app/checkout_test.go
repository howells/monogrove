package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/howells/monogrove/internal/scanner"
)

func TestProjectsAreGroupedByGitCheckout(t *testing.T) {
	root := t.TempDir()
	in := func(parts ...string) string { return filepath.Join(append([]string{root}, parts...)...) }
	for _, folder := range []string{in("market", "apps", "web"), in("tool", "site"), in("client", "loose")} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Env = append(os.Environ(), "GIT_COMMITTER_DATE=1700000000 +0000", "GIT_AUTHOR_DATE=1600000000 +0000")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	git("init", in("market"))
	git("-C", in("market"), "-c", "user.name=a", "-c", "user.email=a@example.com", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "first")
	git("init", in("tool")) // no commits, and no package.json at its top

	result := &LoadResult{Scan: &scanner.ScanResult{RootDir: root, Projects: []scanner.Project{
		{Name: "market", Path: in("market"), MonorepoRoot: in("market"), IsMonorepoRoot: true},
		{Name: "market/apps/web", Path: in("market", "apps", "web"), MonorepoRoot: in("market")},
		{Name: "site", Path: in("tool", "site")},
		{Name: "loose", Path: in("client", "loose")},
	}}}
	LoadCheckouts(context.Background(), result)

	want := []Checkout{
		{Name: "loose", Path: in("client", "loose"), Projects: []string{"loose"}},
		{Name: "market", Path: in("market"), InGit: true, Projects: []string{"market", "market/apps/web"}, LastCommit: 1700000000},
		{Name: "tool", Path: in("tool"), InGit: true, Projects: []string{"site"}},
	}
	if len(result.Checkouts) != len(want) {
		t.Fatalf("got %+v", result.Checkouts)
	}
	for i, got := range result.Checkouts {
		if got.Name != want[i].Name || got.Path != want[i].Path || got.InGit != want[i].InGit ||
			got.LastCommit != want[i].LastCommit || len(got.Projects) != len(want[i].Projects) {
			t.Errorf("got %+v, want %+v", got, want[i])
		}
	}
}
