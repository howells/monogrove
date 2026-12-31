package desktop

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/howells/monogrove/internal/advisory"
	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/config"
	"github.com/howells/monogrove/internal/scanner"
)

func TestARepositoryListsEachPackageOnceAtItsWorst(t *testing.T) {
	dep := func(name, current, latest string, drift scanner.UpdateSeverity) scanner.Dependency {
		return scanner.Dependency{Name: name, Current: current, Latest: latest, Drift: drift}
	}
	result := &groveapp.LoadResult{
		Scan: &scanner.ScanResult{Projects: []scanner.Project{
			{Name: "market", Path: "/work/market", Dependencies: []scanner.Dependency{
				dep("minimist", "1.2.5", "2.0.0", scanner.Major), dep("next", "15.0.0", "16.0.0", scanner.Major), dep("zod", "4.0.0", "4.0.0", scanner.Current),
			}},
			{Name: "market/web", Path: "/work/market/web", Dependencies: []scanner.Dependency{
				dep("next", "15.9.0", "16.0.0", scanner.Major), dep("react", "19.0.0", "19.0.1", scanner.Patch),
				dep("commander", "14.0.0", "15.0.0", scanner.Major), dep("private", "1.0.0", "", scanner.Unknown),
				{Name: "local", Drift: scanner.Unknown, Unpublished: true},
			}},
		}},
		Findings: []groveapp.Finding{
			{Package: "form-data", Version: "4.0.3", Severity: "HIGH", FixedIn: []string{"4.0.4"}, Advisories: []advisory.Advisory{{Summary: "Predictable boundaries"}},
				Instances: []scanner.ResolvedNode{{Project: "market/web", Path: []string{"axios@1.0.0", "form-data@4.0.3"}}}},
			{Package: "minimist", Version: "1.2.5", Severity: "CRITICAL", FixedIn: []string{"1.2.6"}, Advisories: []advisory.Advisory{{Summary: "Prototype pollution"}},
				Instances: []scanner.ResolvedNode{{Project: "market", Path: []string{"mkdirp@1.0.0", "minimist@1.2.5"}}, {Project: "market", Path: []string{"minimist@1.2.5"}}}},
			{Package: "left", Version: "1.0.0", Instances: []scanner.ResolvedNode{{Project: "market", Path: []string{"left@1.0.0"}}}},
		},
		Coverage:  []scanner.GraphCoverage{{Project: "market", Status: "checked"}, {Project: "market/web", Status: "partial", Reason: "Old lockfile"}},
		Checkouts: []groveapp.Checkout{{Name: "market", Path: "/work/market", InGit: true, LastCommit: 7, WeeklyCommits: []int{0, 3}, Projects: []string{"market", "market/web"}}},
	}
	prefs := &config.ReviewPreferences{
		ProjectMarks:     map[string]config.ProjectMark{"/work/market": config.ProjectStarred},
		ReleaseDeferrals: map[string]bool{config.ReleaseKey("commander", "15.0.0", "/work/market/web"): true},
	}
	got := newRepositories(result, prefs)
	want := []Repository{{
		Name: "market", Path: "/work/market", Mark: "starred", InGit: true, LastCommit: 7, WeeklyCommits: []int{0, 3}, Projects: []string{"market", "market/web"},
		Updates: []RepositoryUpdate{
			{Package: "minimist", Severity: "CRITICAL", Versions: []VersionChange{{"1.2.5", "1.2.6"}}, Projects: []string{"market"}, Summary: "Prototype pollution"},
			{Package: "form-data", Severity: "HIGH", Versions: []VersionChange{{"4.0.3", "4.0.4"}}, Projects: []string{"market/web"}, Summary: "Predictable boundaries", InstalledBy: "axios"},
			{Package: "left", Severity: "UNRATED", Versions: []VersionChange{{"1.0.0", ""}}, Projects: []string{"market"}},
			{Package: "next", Severity: "major", Versions: []VersionChange{{"15.0.0", "16.0.0"}, {"15.9.0", "16.0.0"}}, Projects: []string{"market", "market/web"}},
			{Package: "react", Severity: "patch", Versions: []VersionChange{{"19.0.0", "19.0.1"}}, Projects: []string{"market/web"}},
		},
		Skipped: []RepositoryUpdate{
			{Package: "commander", Severity: "major", Versions: []VersionChange{{"14.0.0", "15.0.0"}}, Projects: []string{"market/web"}},
		},
		LatestUnknown: 1, SecurityGaps: []string{"Old lockfile"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got:\n%+v\nwant:\n%+v", got, want)
	}
}

func TestStarsAndIgnoredProjectsAreSaved(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	web := filepath.Join(root, "market", "web")
	for _, folder := range []string{filepath.Join(root, "market", ".git"), web} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(web, "package.json"), []byte(`{"name":"web"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	service, ctx := NewService(root), context.Background()

	if err := service.StarPackage("react", true); err != nil {
		t.Fatal(err)
	}
	if err := service.StarPackage("--flag", true); err == nil {
		t.Error("starred something that isn't a package name")
	}
	name, err := service.MarkRepository(ctx, "market", config.ProjectStarred)
	if err != nil || name != "market" {
		t.Fatalf("%q, %v", name, err)
	}
	if _, err := service.MarkRepository(ctx, "nowhere", config.ProjectStarred); err == nil || !strings.Contains(err.Error(), "nowhere") {
		t.Errorf("%v", err)
	}
	if _, err := service.MarkRepository(ctx, "market", "favourite"); err == nil {
		t.Error("accepted an unknown mark")
	}
	saved := func() *config.ReviewPreferences {
		prefs, err := config.LoadReviewPreferences()
		if err != nil {
			t.Fatal(err)
		}
		return prefs
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(resolved, "market")
	if prefs := saved(); !prefs.StarredPackages["react"] || prefs.ProjectMarks[folder] != config.ProjectStarred {
		t.Errorf("%+v", prefs)
	}
	if _, err := service.MarkRepository(ctx, folder, config.ProjectIgnored); err != nil {
		t.Fatal(err)
	}
	if mark := saved().ProjectMarks[folder]; mark != config.ProjectIgnored {
		t.Errorf("ignoring a starred project left it %q", mark)
	}
	if _, err := service.MarkRepository(ctx, folder, ""); err != nil {
		t.Fatal(err)
	}
	if prefs := saved(); len(prefs.ProjectMarks) != 0 {
		t.Errorf("%+v", prefs.ProjectMarks)
	}
}
