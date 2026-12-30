package main

import (
	"errors"
	"slices"
	"strings"
	"testing"

	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/desktop"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
)

func TestSplitFlagsLeavesValuesAlone(t *testing.T) {
	got := splitFlags([]string{"update", "--projects=a,b", "--payload-json", `{"package":"x=y"}`, "--fields=a=b"})
	want := []string{"update", "--projects", "a,b", "--payload-json", `{"package":"x=y"}`, "--fields", "a=b"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestEveryCommandKnowsItsOwnFields(t *testing.T) {
	for _, tc := range []struct {
		result any
		field  string
	}{
		{scanResponse{}, "skipped"},
		{packageSpreadResponse{}, "worstSeverity"},
		{checkResponse{}, "health"},
		{reviewResponse{}, "findings"},
		{projectsResponse{}, "starredPackages"},
		{starResponse{}, "starred"},
		{ignoreResponse{}, "ignored"},
		{desktop.Prompt{}, "text"},
		{deferResponse{}, "deferred"},
		{permissionResponse{}, "allowed"},
		{desktop.UpdatePlan{}, "planId"},
		{desktop.UpdateRun{}, "updated"},
		{commandSchemaResponse{}, "commands"},
	} {
		if err := checkFields(tc.result, []string{tc.field}); err != nil {
			t.Errorf("%T: %v", tc.result, err)
		}
		if err := checkFields(tc.result, []string{tc.field, "nmae"}); err == nil || !strings.Contains(err.Error(), `"nmae"`) {
			t.Errorf("%T accepted a misspelt field: %v", tc.result, err)
		}
	}
}

func TestCheckLoadedRejectsWhatWouldReadAsUpToDate(t *testing.T) {
	loaded := &groveapp.LoadResult{
		AllProjects:    []scanner.Project{{Name: "web"}},
		RegistryErrors: map[string]error{"react": errors.New("offline")},
	}
	if err := checkLoaded(loaded, nil); err == nil || !strings.Contains(err.Error(), "none of the 1 package") {
		t.Errorf("every lookup failed, got %v", err)
	}
	loaded.RegistryData = map[string]*registry.PackageInfo{"next": {}}
	if err := checkLoaded(loaded, []string{"web"}); err != nil {
		t.Errorf("one lookup worked, got %v", err)
	}
	if err := checkLoaded(loaded, []string{"web", "wbe"}); err == nil || !strings.Contains(err.Error(), `"wbe"`) {
		t.Errorf("unknown project, got %v", err)
	}
}

func TestUpdateNeedsAPackageAndAReviewedPlan(t *testing.T) {
	for _, tc := range []struct{ args, want string }{
		{"--dry-run --all", "usage"},
		{"react", "refusing to change projects"},
		{"react --yes --all", "requires --plan"},
		{"react --dry-run", "select --projects or --all"},
		{"--dry-run --all --fields nmae react", `unknown field "nmae"`},
		{"--dry-run --all react", ""},
	} {
		opts, err := parseUpdateOptions(strings.Fields(tc.args))
		if err != nil {
			t.Fatalf("%s: %v", tc.args, err)
		}
		err = opts.check()
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: got %v, want %q", tc.args, err, tc.want)
		}
	}
}

func TestPayloadKeepsThePlanGivenAsAFlag(t *testing.T) {
	opts, err := parseUpdateOptions([]string{"--plan", "abc", "--strategy", "nextMajor", "--yes", "--payload-json", `{"package":"react"}`})
	if err != nil {
		t.Fatal(err)
	}
	if opts.planID != "abc" || opts.strategy != desktop.StrategyNextMajor || opts.packageName != "react" {
		t.Errorf("opts = %+v", opts)
	}
}

func TestReviewListsFindingsUpgradesAndGaps(t *testing.T) {
	snapshot := &desktop.Snapshot{
		Findings: []desktop.SecurityFinding{
			{Package: "next", Version: "14.1.0", Severity: "HIGH", FixedIn: []string{"14.2.1", "15.0.2"}, Exposures: []desktop.Exposure{{Project: "docs"}, {Project: "web"}}},
			{Package: "left", Version: "1.0.0", Exposures: []desktop.Exposure{{Project: "web"}}},
		},
		Releases: []registry.Release{
			{Package: "react", Version: "19.0.0", ReviewCandidate: true, Projects: []string{"docs", "web"}, DeferredProjects: []string{"docs"}},
			{Package: "vite", Version: "7.0.0", ReviewCandidate: true, Projects: []string{"web"}, DeferredProjects: []string{"web"}},
			{Package: "zod", Version: "4.1.2", Projects: []string{"web"}},
		},
		Graph: &desktop.GraphSummary{Coverage: []scanner.GraphCoverage{{Project: "web", Status: "checked"}, {Project: "old", Status: "missing", Reason: "No lockfile found"}}},
	}
	var out strings.Builder
	writeReview(&out, snapshot)
	want := `2 security findings:
  [HIGH] next 14.1.0, fixed in 14.2.1 or 15.0.2
    docs, web
  [UNRATED] left 1.0.0, no fixed version
    web

1 upgrade to review:
  react 19.0.0
    web

1 smaller update. Run monogrove outdated to list them.

1 project not fully checked for security problems:
  old: No lockfile found
`
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestSchemaListsEveryCommand(t *testing.T) {
	var listed []string
	for _, command := range schemaResponse().Commands {
		listed = append(listed, command.Name)
	}
	for name := range folderCommands {
		if !slices.Contains(listed, name) {
			t.Errorf("schema is missing %q", name)
		}
		if !strings.Contains(helpText(), "monogrove "+name) {
			t.Errorf("help is missing %q", name)
		}
	}
	if !slices.Contains(listed, "config") {
		t.Error("schema is missing config")
	}
}

func TestProjectsSaysWhatEachOneNeeds(t *testing.T) {
	var out strings.Builder
	writeProjects(&out, []desktop.Repository{
		{Name: "garden", Mark: "ignored", Updates: []desktop.RepositoryUpdate{{Package: "qs", Severity: "CRITICAL"}}},
		{Name: "market", Mark: "starred", Updates: []desktop.RepositoryUpdate{{Package: "qs", Severity: "CRITICAL"}, {Package: "next", Severity: "major"}}},
		{Name: "museum"},
		{Name: "offline", LatestUnknown: 2, SecurityGaps: []string{"No lockfile"}},
	}, []string{"next"})
	want := `★ market                         1 critical, 2 updates, behind on next
  museum                         up to date
  offline                        2 with no latest version found, not fully checked for security problems

1 project ignored, 1 with critical problems.
`
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}
