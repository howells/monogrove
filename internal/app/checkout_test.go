package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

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
		{Name: "market", Path: in("market"), MonorepoRoot: in("market")},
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

func TestCommitsAreCountedByWeek(t *testing.T) {
	now := time.Now()
	commit := func(path string, ago time.Duration) {
		t.Helper()
		date := now.Add(-ago).Format(time.RFC3339)
		cmd := exec.Command("git", "-C", path, "-c", "user.name=a", "-c", "user.email=a@example.com", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "work")
		cmd.Env = append(os.Environ(), "GIT_COMMITTER_DATE="+date, "GIT_AUTHOR_DATE="+date)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	checkout := func(ages ...time.Duration) string {
		path := t.TempDir()
		if out, err := exec.Command("git", "init", path).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		for _, ago := range ages {
			commit(path, ago)
		}
		return path
	}
	const day = 24 * time.Hour

	last, weeks := recentCommits(context.Background(), checkout(400*day, 360*day, 8*day, 2*day, day, -2*day), now)
	want := make([]int, 52)
	want[0], want[50], want[51] = 1, 1, 3
	if last != now.Add(2*day).Unix() || !slices.Equal(weeks, want) {
		t.Errorf("a busy project: got %d, %v", last, weeks)
	}

	last, weeks = recentCommits(context.Background(), checkout(400*day), now)
	if last != now.Add(-400*day).Unix() || !slices.Equal(weeks, make([]int, 52)) {
		t.Errorf("a quiet project: got %d, %v", last, weeks)
	}

	if last, weeks = recentCommits(context.Background(), checkout(), now); last != 0 || weeks != nil {
		t.Errorf("a project with no commits: got %d, %v", last, weeks)
	}
}
