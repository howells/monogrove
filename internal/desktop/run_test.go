package desktop

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/howells/monogrove/internal/advisory"
	"github.com/howells/monogrove/internal/registry"
)

// The tests here run whole updates against a pretend package manager: a shell
// script that notes each call and then does what the test needs.

type fakeUpdate struct {
	*testing.T
	service *Service
	root    string
	calls   string // the file each call is noted in
}

// newFakeUpdate makes a project for each name that depends on lib ^1.0.0. npm
// says the latest lib is 2.0.0.
func newFakeUpdate(t *testing.T, manager, script string, projects ...string) *fakeUpdate {
	t.Helper()
	npm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"dist-tags":{"latest":"2.0.0"},"versions":{"1.0.0":{},"2.0.0":{}}}`)
	}))
	t.Cleanup(npm.Close)
	bin := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	f := &fakeUpdate{T: t, root: t.TempDir(), calls: filepath.Join(bin, "calls")}
	f.write(filepath.Join(bin, manager), "#!/bin/sh\necho \"$PWD $*\" >> '"+f.calls+"'\n"+script+"\n")
	for _, project := range projects {
		f.write(f.path(project, "package.json"), `{"dependencies":{"lib":"^1.0.0"},"packageManager":"`+manager+`@9.0.0"}`)
	}
	f.service = NewService(f.root)
	f.service.reg = registry.New(registry.WithBaseURL(npm.URL), registry.WithoutCache())
	f.service.adv = advisory.New(advisory.WithBaseURL(npm.URL), advisory.WithoutCache())
	return f
}

func (f *fakeUpdate) path(parts ...string) string {
	return filepath.Join(append([]string{f.root}, parts...)...)
}

func (f *fakeUpdate) write(path, contents string) {
	f.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		f.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o700); err != nil {
		f.Fatal(err)
	}
}

func (f *fakeUpdate) read(path string) string {
	contents, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		f.Fatal(err)
	}
	return string(contents)
}

func (f *fakeUpdate) scan() {
	f.Helper()
	if _, err := f.service.Load(f.Context(), nil, nil); err != nil {
		f.Fatal(err)
	}
}

func (f *fakeUpdate) plan(req UpdateRequest) UpdateRequest {
	f.Helper()
	plan, err := f.service.DryRunUpdate(f.Context(), req)
	if err != nil {
		f.Fatal(err)
	}
	if plan.Count == 0 {
		f.Fatal("the plan is empty")
	}
	req.PlanID = plan.PlanID
	return req
}

func (f *fakeUpdate) run(req UpdateRequest) *UpdateRun {
	f.Helper()
	run, err := f.service.RunUpdate(f.Context(), req, nil)
	if err != nil {
		f.Fatal(err)
	}
	return run
}

func TestACatalogUpdateChangesTheCatalogThenInstalls(t *testing.T) {
	f := newFakeUpdate(t, "pnpm", "")
	catalog := f.path("app", "pnpm-workspace.yaml")
	f.write(f.path("app", "package.json"), `{"packageManager":"pnpm@9.0.0","dependencies":{"lib":"catalog:"}}`)
	f.write(catalog, "catalog:\n  lib: ^1.0.0 # note\n")
	f.scan()
	f.run(f.plan(UpdateRequest{Package: "lib"}))
	if got := f.read(catalog); got != "catalog:\n  lib: ^2.0.0 # note\n" {
		t.Errorf("catalog = %q", got)
	}
	if !strings.Contains(f.read(f.calls), "install") {
		t.Errorf("calls = %q, want an install", f.read(f.calls))
	}
}

func TestAProjectChangedByAnEarlierUpdateIsLeftAlone(t *testing.T) {
	f := newFakeUpdate(t, "npm", `[ "${PWD##*/}" = a ] && echo '{}' > ../b/package.json`, "a", "b")
	f.scan()
	f.run(f.plan(UpdateRequest{Package: "lib"}))
	if calls := f.read(f.calls); strings.Contains(calls, "/b ") {
		t.Errorf("updated b after a had changed it: %s", calls)
	}
}

func TestAProjectInsideAnotherIsLeftAloneWhenChanged(t *testing.T) {
	f := newFakeUpdate(t, "npm", `[ -d site ] && echo '{}' > site/package.json`, ".", "site")
	f.scan()
	f.run(f.plan(UpdateRequest{Package: "lib"}))
	if calls := f.read(f.calls); strings.Contains(calls, "/site ") || calls == "" {
		t.Errorf("calls = %q, want one, for the outer project", calls)
	}
}

func TestSettingsChangedByAnUpdateStopTheNext(t *testing.T) {
	f := newFakeUpdate(t, "npm", "echo registry=https://elsewhere.invalid/ > .npmrc")
	f.write(f.path("a", "package.json"), `{"dependencies":{"lib":"^1.0.0","other":"^1.0.0"}}`)
	f.scan()
	plan, err := f.service.DryRunProjectUpdateAll(t.Context(), ProjectUpdateRequest{Projects: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.RunProjectUpdateAll(t.Context(), ProjectUpdateRequest{PlanID: plan.PlanID, Projects: []string{"a"}}, nil); err != nil {
		t.Fatal(err)
	}
	if calls := f.read(f.calls); strings.Count(calls, "\n") != 1 {
		t.Errorf("calls = %q, want only the first update", calls)
	}
}

func TestAPlanSaysWhenThePackageManagerIsMissing(t *testing.T) {
	f := newFakeUpdate(t, "npm", "", "a")
	f.scan()
	missing := func() string {
		t.Helper()
		plan, err := f.service.DryRunUpdate(t.Context(), UpdateRequest{Package: "lib"})
		if err != nil {
			t.Fatal(err)
		}
		return plan.Projects[0].MissingPackageManager
	}
	if got := missing(); got != "" {
		t.Errorf("missing = %q while npm is installed", got)
	}
	t.Setenv("PATH", "/usr/bin:/bin")
	if got := missing(); got != "npm" {
		t.Errorf("missing = %q, want npm", got)
	}
}

func TestAPlanNeedsAFreshScan(t *testing.T) {
	for file, contents := range map[string]string{
		"a/package.json":      `{"packageManager":"yarn@4.0.0"}`,
		"a/package-lock.json": `{"lockfileVersion":3,"packages":{}}`,
		"a/pnpm-lock.yaml":    "lockfileVersion: '9.0'\n",
		"a/.yarnrc.yml":       "npmRegistryServer: https://elsewhere.invalid/\n",
		".yarnrc.yml":         "npmRegistryServer: https://elsewhere.invalid/\n",
	} {
		f := newFakeUpdate(t, "npm", "", "a")
		f.scan()
		f.write(f.path(file), contents)
		if _, err := f.service.DryRunUpdate(t.Context(), UpdateRequest{Package: "lib"}); err == nil {
			t.Errorf("planned although %s changed after the scan", file)
		}
	}
}

func TestAPlanStopsWhenTheRegistrySettingsChange(t *testing.T) {
	for _, file := range []string{"a/.yarnrc.yml", ".yarnrc.yml"} { // Yarn reads both
		f := newFakeUpdate(t, "yarn", "", "a")
		f.write(f.path(file), "enableTelemetry: false\n")
		f.scan()
		req := f.plan(UpdateRequest{Package: "lib"})
		f.write(f.path(file), "npmRegistryServer: https://elsewhere.invalid/\n")
		if _, err := f.service.RunUpdate(t.Context(), req, nil); err == nil || f.read(f.calls) != "" {
			t.Errorf("%s: error = %v, calls = %q, want it refused", file, err, f.read(f.calls))
		}
	}
}

func TestTwoUpdatesNeverRunInOneProject(t *testing.T) {
	started, finish := make(chan struct{}, 1), make(chan struct{})
	manager := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		started <- struct{}{}
		<-finish
	}))
	defer manager.Close()
	f := newFakeUpdate(t, "npm", "curl -s --max-time 10 "+manager.URL, "a")
	f.scan()
	savedPlan := func() UpdateRequest {
		req := f.plan(UpdateRequest{Package: "lib"})
		if err := f.service.SaveReviewedPlan(req.PlanID); err != nil {
			t.Fatal(err)
		}
		return req
	}
	first, second := savedPlan(), savedPlan()
	done := make(chan error, 1)
	go func() {
		_, err := f.service.RunSavedPlan(t.Context(), first, nil)
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the first update never started")
	}
	// Another copy of Monogrove, as when the app and the command line are both used.
	_, err := NewService(f.root).RunSavedPlan(t.Context(), second, nil)
	close(finish)
	if err == nil || strings.Count(f.read(f.calls), "\n") != 1 {
		t.Errorf("second update: error = %v, calls = %q", err, f.read(f.calls))
	}
	if err := <-done; err != nil {
		t.Errorf("first update: %v", err)
	}
}

func TestAnUpdateThatChangesNothingIsNotCounted(t *testing.T) {
	f := newFakeUpdate(t, "npm", "echo >> package.json", "a") // reformatting is not updating
	f.write(f.path("a", "package-lock.json"), `{"lockfileVersion":3,"packages":{"":{"dependencies":{"lib":"^1.0.0"}},"node_modules/lib":{"version":"1.0.0"}}}`)
	f.scan()
	run := f.run(f.plan(UpdateRequest{Package: "lib"}))
	if run.Updated != 0 || run.Projects[0].Success {
		t.Errorf("updated = %d, success = %v, although lib is still 1.0.0", run.Updated, run.Projects[0].Success)
	}
}

func TestUpdatingAWholeProjectHasNoSecurityStrategy(t *testing.T) {
	f := newFakeUpdate(t, "npm", "", "a")
	f.scan()
	_, err := f.service.DryRunProjectUpdateAll(t.Context(), ProjectUpdateRequest{Strategy: StrategySecurity, Projects: []string{"a"}})
	if err == nil {
		t.Fatal("planned a security update without choosing a finding")
	}
}

func TestSecurityIsNotConfirmedWhileAnAffectedVersionIsLeft(t *testing.T) {
	// The update moves lib to 1.0.1. The fix is 1.0.2.
	lockfile := func(version string) string {
		return fmt.Sprintf(`{"lockfileVersion":3,"packages":{"":{"dependencies":{"parent":"^1.0.0"}},"node_modules/parent":{"version":"1.1.0","dependencies":{"lib":"^1.0.0"}},"node_modules/lib":{"version":%q}}}`, version)
	}
	testSecurityNotConfirmed(t, lockfile("1.0.0"), lockfile("1.0.1"))
}

func TestSecurityIsNotConfirmedWhenACopyIsReplacedByAnotherAffectedOne(t *testing.T) {
	// parent loses its own lib 1.0.0 and shares the project's 1.0.1.
	lockfile := func(own string) string {
		return `{"lockfileVersion":3,"packages":{"":{"dependencies":{"parent":"^1.0.0","lib":"^1.0.0"}},"node_modules/lib":{"version":"1.0.1"},` + own + `"node_modules/parent":{"version":"1.1.0","dependencies":{"lib":"^1.0.0"}}}}`
	}
	testSecurityNotConfirmed(t, lockfile(`"node_modules/parent/node_modules/lib":{"version":"1.0.0"},`), lockfile(""))
}

func testSecurityNotConfirmed(t *testing.T, before, after string) {
	t.Helper()
	f := newFakeUpdate(t, "npm", "cp after.json package-lock.json")
	for name, lockfile := range map[string]string{"a": before, "b": after} {
		f.write(f.path(name, "package.json"), `{"dependencies":{"parent":"^1.0.0"}}`)
		f.write(f.path(name, "package-lock.json"), lockfile)
		f.write(f.path(name, "after.json"), after)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.Contains(string(body), `"lib"`):
			io.WriteString(w, `{"vulns":[{"id":"GHSA-1","database_specific":{"severity":"HIGH"},"affected":[{"package":{"ecosystem":"npm","name":"lib"},"ranges":[{"type":"SEMVER","events":[{"introduced":"0"},{"fixed":"1.0.2"}]}]}]}]}`)
		case r.URL.Path == "/parent/1.1.0":
			io.WriteString(w, `{"dependencies":{"lib":"^1.0.0"}}`)
		default:
			io.WriteString(w, `{"dist-tags":{"latest":"1.1.0"},"versions":{"1.1.0":{}}}`)
		}
	}))
	defer server.Close()
	f.service.reg = registry.New(registry.WithBaseURL(server.URL), registry.WithoutCache())
	f.service.adv = advisory.New(advisory.WithBaseURL(server.URL), advisory.WithoutCache())
	for _, name := range []string{"parent", "lib"} {
		if err := f.service.reg.SetAdvisoryPermission(name, true); err != nil {
			t.Fatal(err)
		}
	}
	f.scan()
	run := f.run(f.plan(UpdateRequest{Package: "lib", Version: "1.0.0", Projects: []string{"a"}, Strategy: StrategySecurity}))
	if result := run.Projects[0]; result.SecurityVerified {
		t.Errorf("confirmed as fixed with %+v installed", result.Observed)
	}
}

func TestAPrivateNameStaysPrivateAfterAFailedUpdate(t *testing.T) {
	// The failed update also removes the lines that said lib is private.
	f := newFakeUpdate(t, "npm", "echo '{}' > package.json; rm .npmrc; exit 1", "a")
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"dist-tags":{"latest":"2.0.0"},"versions":{"2.0.0":{}}}`)
	}))
	defer private.Close()
	f.write(f.path("a", ".npmrc"), "registry="+private.URL+"\n")
	osv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		t.Errorf("sent to the advisory service: %s", body)
		io.WriteString(w, `{}`)
	}))
	defer osv.Close()
	f.service.reg = registry.New(registry.WithoutCache())
	f.service.adv = advisory.New(advisory.WithBaseURL(osv.URL), advisory.WithoutCache())
	f.scan()
	if reason := f.service.reg.AdvisoryLookupSkipReason("lib"); !errors.Is(reason, registry.ErrAdvisoryCustomRegistry) {
		t.Fatalf("skip reason = %v", reason)
	}
	f.run(f.plan(UpdateRequest{Package: "lib"}))
}

func TestAnEditMadeDuringARunStopsTheRestOfIt(t *testing.T) {
	f := newFakeUpdate(t, "npm", "")
	f.write(f.path("a", "package.json"), `{"dependencies":{"lib":"^1.0.0","other":"^1.0.0"}}`)
	f.scan()
	plan, err := f.service.DryRunProjectUpdateAll(t.Context(), ProjectUpdateRequest{Projects: []string{"a"}})
	if err != nil || plan.Count != 2 {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
	edited := false
	run, err := f.service.RunProjectUpdateAll(t.Context(), ProjectUpdateRequest{Projects: []string{"a"}, PlanID: plan.PlanID}, func(UpdateProgress) {
		if !edited {
			edited = true
			f.write(f.path("a", "package.json"), `{"dependencies":{"lib":"^1.0.0","other":"^1.0.0","extra":"^1.0.0"}}`)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls := f.read(f.calls); calls != "" || run.Updated != 0 {
		t.Errorf("updated %d, calls = %q", run.Updated, calls)
	}
}

func TestAPackageManagersOwnWorkspaceIsRespected(t *testing.T) {
	const member = `{"packageManager":"pnpm@9.0.0","dependencies":{"lib":"^1.0.0"}}`
	const packages = "packages:\n  - packages/*\n"
	const lock = "lockfileVersion: '9.0'\nimporters:\n  .:\n    dependencies:\n      lib: {specifier: ^1.0.0, version: 1.0.0}\npackages:\n  lib@1.0.0: {}\nsnapshots:\n  lib@1.0.0: {}\n"
	for name, files := range map[string]map[string]string{
		"a pattern leads outside":     {"mono/package.json": member, "mono/pnpm-workspace.yaml": "packages:\n  - ../other\n"},
		"a brace leads outside":       {"mono/package.json": member, "mono/pnpm-workspace.yaml": "packages:\n  - '{packages,..}/other'\n"},
		"numbers in braces":           {"mono/package.json": member, "mono/pnpm-workspace.yaml": "packages:\n  - 'apps/test-{1..3}'\n"},
		"a choice in brackets":        {"mono/package.json": member, "mono/pnpm-workspace.yaml": "packages:\n  - 'apps/@(one|two)'\n"},
		"numbers in an exclusion":     {"mono/package.json": member, "mono/pnpm-workspace.yaml": "packages:\n  - packages/*\n  - '!packages/test-{1..3}'\n"},
		"pnpm leaves the package out": {"mono/package.json": "{}", "mono/pnpm-workspace.yaml": "packages:\n  - packages/*\n  - '!packages/web'\n", "mono/packages/web/package.json": member},
		"a member has a linked lock":  {"mono/package.json": member, "mono/pnpm-workspace.yaml": packages, "mono/packages/ui/package.json": member, "mono/packages/ui/pnpm-lock.yaml": "linked"},
		"a workspace is in another":   {"mono/package.json": member, "mono/pnpm-workspace.yaml": "packages:\n  - tools/*\n", "mono/tools/web/package.json": member, "mono/tools/web/pnpm-workspace.yaml": packages},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeUpdate(t, "pnpm", "")
			f.write(f.path("mono", "pnpm-lock.yaml"), lock)
			for file, contents := range files {
				f.write(f.path(file), contents)
				if contents == "linked" {
					if err := os.Link(f.path(file), filepath.Join(t.TempDir(), "other")); err != nil {
						t.Fatal(err)
					}
				}
			}
			f.scan()
			if _, err := f.service.DryRunUpdate(t.Context(), UpdateRequest{Package: "lib"}); !hasCode(err, ErrorCodeRefused) && !hasCode(err, ErrorCodeUnsafePath) {
				t.Errorf("error = %v", err)
			}
		})
	}
}

func TestAPackageItsManagerCountsElsewhereIsNotUpdated(t *testing.T) {
	const lock = `{"lockfileVersion":3,"packages":{"":{"dependencies":{"lib":"^1.0.0"}},"node_modules/lib":{"version":"1.0.0"}}}`
	for name, files := range map[string]map[string]string{
		"a choice in the pattern above":  {"package.json": `{"workspaces":["packages/@(ui|web)"]}`},
		"numbers in the pattern above":   {"package.json": `{"workspaces":["packages/web-{1..3}"]}`},
		"pnpm leaves out what npm lists": {"package.json": `{"packageManager":"pnpm@9.0.0","workspaces":["packages/*"]}`, "pnpm-workspace.yaml": "packages: ['apps/*']\n"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeUpdate(t, "npm", "", "packages/web")
			f.write(f.path("packages", "web", "package-lock.json"), lock)
			for file, contents := range files {
				f.write(f.path(file), contents)
			}
			f.scan()
			if _, err := f.service.DryRunUpdate(t.Context(), UpdateRequest{Package: "lib"}); !hasCode(err, ErrorCodeRefused) {
				t.Errorf("error = %v", err)
			}
		})
	}
}

func TestAPackageThatCouldBeASiblingIsNotLookedUp(t *testing.T) {
	const sibling = `{"name":"secret","version":"1.0.0"}`
	for name, files := range map[string]map[string]string{
		"a choice in the pattern":  {"mono/package.json": `{"workspaces":["apps/*","packages/@(ui|core)"]}`, "mono/packages/ui/package.json": sibling},
		"numbers in the pattern":   {"mono/package.json": `{"workspaces":["apps/*","packages/lib-{1..3}"]}`, "mono/packages/lib-1/package.json": sibling},
		"brackets in a name":       {"mono/package.json": `{"workspaces":["apps/*","packages/(internal)/*"]}`, "mono/packages/(internal)/ui/package.json": sibling},
		"lists that differ":        {"mono/package.json": `{"workspaces":["apps/*","packages/*"]}`, "mono/pnpm-workspace.yaml": "packages: ['apps/*']\n", "mono/packages/ui/package.json": sibling},
		"no manifest at the root":  {"mono/pnpm-workspace.yaml": "packages: ['apps/*','deep/down/packages/*']\n", "mono/deep/down/packages/ui/package.json": sibling},
		"a hidden folder":          {"mono/package.json": `{"workspaces":["apps/*",".config/ui"]}`, "mono/.config/ui/package.json": sibling},
		"a link to elsewhere":      {"mono/package.json": `{"workspaces":["apps/*","packages/*"]}`, "mono/packages/ui": "linked"},
		"a link on the way":        {"mono/package.json": `{"workspaces":["apps/*","packages/*/*"]}`, "mono/components/shared/ui/package.json": sibling, "mono/packages/sub": "../components/shared"},
		"a link in the same place": {"mono/package.json": `{"workspaces":["apps/*","packages/**/src/*"]}`, "mono/packages/shared/ui/package.json": sibling, "mono/packages/box/src": "../shared", "mono/packages/box/loop": "../box"},
		"a link further up":        {"mono/package.json": `{"workspaces":["apps/*","packages/**/src/*"]}`, "mono/packages/shared/package.json": sibling, "mono/packages/box/src": ".."},
		"a hidden folder's class":  {"mono/package.json": `{"workspaces":["apps/*","packages/[.]*"]}`, "mono/packages/.storybook/package.json": sibling},
		"all but some letters":     {"mono/package.json": `{"workspaces":["apps/*","packages/[^_]*"]}`, "mono/packages/.storybook/package.json": sibling},
		"a named class":            {"mono/package.json": `{"workspaces":["apps/*","packages/[[:alpha:]]*"]}`, "mono/packages/ui/package.json": sibling},
		"braces in a name":         {"mono/package.json": `{"workspaces":["apps/*","packages/{{name}}"]}`, "mono/packages/{{name}}/package.json": sibling},
		"braces left in":           {"mono/package.json": `{"workspaces":["apps/*","packages/*","!packages/{ui}"]}`, "mono/packages/ui/package.json": sibling},
		"a name in another case":   {"mono/package.json": `{"workspaces":["apps/*","packages/UI","packages/b*/ui"]}`, "mono/packages/Box/ui/package.json": sibling},
		"a hidden folder below":    {"mono/package.json": `{"workspaces":["apps/*","packages/**/.storybook/"]}`, "mono/packages/box/.storybook/package.json": sibling},
		"a link below a pattern":   {"mono/package.json": `{"workspaces":["apps/*","packages/**"]}`, "mono/components/shared/ui/package.json": sibling, "mono/packages/sub": "../components/shared"},
		"a workspace in a package": {"mono/package.json": `{"workspaces":["apps/*"]}`, "mono/apps/web/pnpm-workspace.yaml": "packages: ['packages/*']\n", "mono/apps/web/packages/ui/package.json": sibling},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeUpdate(t, "npm", "")
			f.write(f.path("mono", "apps", "web", "package.json"), `{"dependencies":{"secret":"^1.0.0"}}`)
			for file, contents := range files {
				if contents == "linked" {
					elsewhere := t.TempDir()
					f.write(filepath.Join(elsewhere, "package.json"), sibling)
					if err := errors.Join(os.MkdirAll(filepath.Dir(f.path(file)), 0o700), os.Symlink(elsewhere, f.path(file))); err != nil {
						t.Fatal(err)
					}
					continue
				}
				if strings.HasPrefix(contents, "..") {
					if err := errors.Join(os.MkdirAll(filepath.Dir(f.path(file)), 0o700), os.Symlink(contents, f.path(file))); err != nil {
						t.Fatal(err)
					}
					continue
				}
				f.write(f.path(file), contents)
			}
			server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { t.Errorf("asked %s", r.URL) }))
			defer server.Close()
			f.service.reg = registry.New(registry.WithoutCache(), registry.WithBaseURL(server.URL))
			f.service.adv = advisory.New(advisory.WithoutCache(), advisory.WithBaseURL(server.URL))
			f.scan()
		})
	}
}

// npm doesn't go by these lists, so the package has its own lockfile and settings.
func TestAPackageOnlyAnotherToolListsIsOnItsOwn(t *testing.T) {
	for file, contents := range map[string]string{"pnpm-workspace.yaml": "packages: ['examples/*']\n", "lerna.json": `{"packages":["examples/*"]}`} {
		t.Run(file, func(t *testing.T) {
			f := newFakeUpdate(t, "npm", "", "mono/examples/demo")
			f.write(f.path("mono", "package.json"), `{"packageManager":"npm@11.0.0","workspaces":["packages/*"]}`)
			f.write(f.path("mono", "package-lock.json"), `{"lockfileVersion":3,"packages":{"":{}}}`)
			f.write(f.path("mono", "packages", "ui", "package.json"), `{}`)
			f.write(f.path("mono", file), contents)
			f.write(f.path("mono", "examples", "demo", "package-lock.json"), `{"lockfileVersion":3,"packages":{"":{"dependencies":{"lib":"^1.0.0"}},"node_modules/lib":{"version":"1.0.0","resolved":"https://npm.private.invalid/lib/-/lib-1.0.0.tgz"}}}`)
			f.write(f.path("mono", "examples", "demo", ".npmrc"), "registry=https://npm.private.invalid/\n")
			f.scan()
			if reason := f.service.reg.AdvisoryLookupSkipReason("lib"); !errors.Is(reason, registry.ErrAdvisoryCustomRegistry) {
				t.Errorf("skip reason = %v, but lib is from a private registry", reason)
			}
			for _, project := range f.service.last.Scan.Projects {
				if strings.HasSuffix(project.Path, "demo") && project.MonorepoRoot != "" {
					t.Errorf("demo counts as part of %s", project.MonorepoRoot)
				}
			}
		})
	}
}

func TestAPnpmWorkspaceNeedsNoManifestAtItsRoot(t *testing.T) {
	f := newFakeUpdate(t, "pnpm", "", "mono/web")
	f.write(f.path("mono", "pnpm-workspace.yaml"), "packages: ['*']\n")
	f.scan()
	f.run(f.plan(UpdateRequest{Package: "lib"}))
	if calls := f.read(f.calls); !strings.Contains(calls, "/mono/web add lib@2.0.0") {
		t.Errorf("calls = %q", calls)
	}
}

func TestSettingsAddedByACommandStopTheNext(t *testing.T) {
	f := newFakeUpdate(t, "pnpm", "echo 'registries: {default: https://elsewhere.invalid}' > pnpm-workspace.yaml")
	f.write(f.path("a", "package.json"), `{"packageManager":"pnpm@9.0.0","dependencies":{"lib":"^1.0.0","other":"^1.0.0"}}`)
	f.scan()
	req := ProjectUpdateRequest{Projects: []string{"a"}}
	plan, err := f.service.DryRunProjectUpdateAll(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	req.PlanID = plan.PlanID
	if _, err := f.service.RunProjectUpdateAll(t.Context(), req, nil); err != nil || strings.Count(f.read(f.calls), "\n") != 1 {
		t.Errorf("error = %v, calls = %q, want only the first", err, f.read(f.calls))
	}
}

func TestPartOfAWorkspaceIsNotOpenedAlone(t *testing.T) {
	// Only the whole workspace shows that @types/node is its own, or whose registry
	// it comes from.
	for name, files := range map[string]map[string]string{
		"npm":  {"package.json": `{"workspaces":["packages/*"]}`, "packages/types/package.json": `{"name":"@types/node","version":"1.0.0"}`},
		"pnpm": {"pnpm-workspace.yaml": "packages: ['packages/*']\n", ".npmrc": "@types:registry=https://private.invalid\n"},
	} {
		f := newFakeUpdate(t, name, "")
		f.write(f.path("packages", "web", "package.json"), `{"dependencies":{"@types/node":"^1.0.0"}}`)
		for file, contents := range files {
			f.write(f.path(file), contents)
		}
		f.service.SetRootDir(f.path("packages", "web"))
		server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { t.Errorf("asked %s", r.URL) }))
		defer server.Close()
		f.service.reg = registry.New(registry.WithoutCache(), registry.WithBaseURL(server.URL))
		f.service.adv = advisory.New(advisory.WithoutCache(), advisory.WithBaseURL(server.URL))
		if _, err := f.service.Load(t.Context(), nil, nil); err == nil || !strings.Contains(err.Error(), "part of the workspace") {
			t.Errorf("%s: error = %v", name, err)
		}
	}
}

// latestIsTwo answers every request the way npm does in these tests.
type latestIsTwo struct{}

func (latestIsTwo) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Request: r, Body: io.NopCloser(strings.NewReader(`{"dist-tags":{"latest":"2.0.0"},"versions":{"1.0.0":{},"2.0.0":{}}}`))}, nil
}

func TestALockfileWithAnotherNameIsNotChanged(t *testing.T) {
	f := newFakeUpdate(t, "npm", "", "a")
	f.write(f.path("a", "package-lock.json"), `{"lockfileVersion":3,"packages":{"":{"dependencies":{"lib":"^1.0.0"}},"node_modules/lib":{"version":"1.0.0"}}}`)
	if err := os.Link(f.path("a", "package-lock.json"), filepath.Join(t.TempDir(), "other")); err != nil {
		t.Fatal(err)
	}
	f.scan()
	if _, err := f.service.DryRunUpdate(t.Context(), UpdateRequest{Package: "lib"}); !hasCode(err, ErrorCodeUnsafePath) {
		t.Errorf("error = %v", err)
	}
}

// Neither of these is in a file that the update itself would change.
func TestAPlanStopsWhenItsSurroundingsChange(t *testing.T) {
	for name, tc := range map[string]struct{ file, contents string }{
		"a package joins the workspace": {"mono/packages/added/package.json", `{"name":"added"}`},
		"a package joins deeper down":   {"mono/apps/group/added/package.json", `{"name":"added"}`},
		"an unreadable one is repaired": {"mono/packages/broken/package.json", `{"dependencies":{"extra":"1.0.0"}}`},
		"pnpm settings appear above":    {"pnpm-workspace.yaml", "registries:\n  default: https://elsewhere.invalid\n"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeUpdate(t, "pnpm", "", "mono/packages/web")
			f.write(f.path("mono", "package.json"), `{"packageManager":"pnpm@9.0.0"}`)
			f.write(f.path("mono", "pnpm-workspace.yaml"), "packages:\n  - '{packages,tools}/*'\n  - apps/**/*\n")
			f.write(f.path("mono", "packages", "broken", "package.json"), "{")
			f.scan()
			req := f.plan(UpdateRequest{Package: "lib"})
			f.write(f.path(tc.file), tc.contents)
			if _, err := f.service.RunUpdate(t.Context(), req, nil); !hasCode(err, ErrorCodeStalePlan) || f.read(f.calls) != "" {
				t.Errorf("error = %v, calls = %q", err, f.read(f.calls))
			}
		})
	}
}

func TestAPlanStopsWhenItsProjectJoinsAWorkspace(t *testing.T) {
	f := newFakeUpdate(t, "npm", "", "packages/web")
	f.scan()
	req := f.plan(UpdateRequest{Package: "lib"})
	f.write(f.path("package.json"), `{"workspaces":["packages/*"]}`)
	if _, err := f.service.RunUpdate(t.Context(), req, nil); !hasCode(err, ErrorCodeRefused) || f.read(f.calls) != "" {
		t.Errorf("error = %v, calls = %q", err, f.read(f.calls))
	}
}

func TestAPackageTheWorkspaceLeavesOutIsReviewedToo(t *testing.T) {
	for _, manager := range []string{"npm", "bun", "pnpm"} {
		f := newFakeUpdate(t, manager, "", "mono/packages/app", "mono/packages/demo")
		f.write(f.path("mono", "package.json"), `{"packageManager":"`+manager+`@9.0.0","workspaces":["packages/*","!packages/demo"]}`)
		f.write(f.path("mono", "pnpm-workspace.yaml"), "packages: ['packages/*','!packages/demo']\n")
		f.scan()
		req := f.plan(UpdateRequest{Package: "lib", Projects: []string{"mono/packages/app"}})
		f.write(f.path("mono", "packages", "demo", "package.json"), `{"dependencies":{"lib":"^1.0.0","unreviewed":"1.0.0"}}`)
		if _, err := f.service.RunUpdate(t.Context(), req, nil); !hasCode(err, ErrorCodeStalePlan) || f.read(f.calls) != "" {
			t.Errorf("%s: error = %v, calls = %q", manager, err, f.read(f.calls))
		}
	}
}

func TestYarnOnlyRunsOnALockfileOfItsOwnGeneration(t *testing.T) {
	const yarn1, yarn4 = "# yarn lockfile v1\n\nlib@^1.0.0:\n  version \"1.0.0\"\n", "__metadata:\n  version: 8\n"
	for _, test := range []struct {
		lock, version string
		runs          bool
	}{
		{yarn1, "1.22.22", true},
		{yarn1, "4.9.2", false},
		{yarn4, "1.22.22", false},
		{yarn4, "! Corepack is about to download yarn\n4.9.2", true},
		{yarn4, "not a version", false},
		{"", "4.9.2", true},
	} {
		f := newFakeUpdate(t, "yarn", `[ "$1" = --version ] && printf '%s\n' '`+test.version+`'; exit 0`, "a")
		f.write(f.path("a", "yarn.lock"), test.lock)
		f.scan()
		run := f.run(f.plan(UpdateRequest{Package: "lib"}))
		if ran := strings.Contains(f.read(f.calls), " add "); ran != test.runs || !ran && !strings.Contains(run.Projects[0].Error, "Yarn") {
			t.Errorf("%q with Yarn %q: ran = %v, error = %q", test.lock, test.version, ran, run.Projects[0].Error)
		}
	}
}

func TestAPackageThatMayBeLeftOutStillHasAPrivateName(t *testing.T) {
	f := newFakeUpdate(t, "npm", "")
	f.write(f.path("mono", "package.json"), `{"packageManager":"yarn@1.22.22","workspaces":["packages/*","!packages/demo"]}`)
	f.write(f.path("mono", "packages", "demo", "package.json"), `{"name":"secret","version":"1.0.0"}`)
	f.write(f.path("other", "package.json"), `{"dependencies":{"secret":"^1.0.0"}}`)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { t.Errorf("asked %s", r.URL) }))
	defer server.Close()
	f.service.reg = registry.New(registry.WithoutCache(), registry.WithBaseURL(server.URL))
	f.service.adv = advisory.New(advisory.WithoutCache(), advisory.WithBaseURL(server.URL))
	f.scan()
}

func TestSettingsAboveTheProjectsFolderAreReviewedToo(t *testing.T) {
	f := newFakeUpdate(t, "yarn", "", "projects/web")
	f.service.SetRootDir(f.path("projects"))
	f.service.reg = registry.New(registry.WithoutCache(), registry.WithHTTPClient(&http.Client{Transport: latestIsTwo{}}))
	f.scan()
	req := f.plan(UpdateRequest{Package: "lib"})
	f.write(f.path(".yarnrc.yml"), "npmRegistryServer: https://elsewhere.invalid/\n")
	if _, err := f.service.RunUpdate(t.Context(), req, nil); !hasCode(err, ErrorCodeStalePlan) || f.read(f.calls) != "" {
		t.Errorf("error = %v, calls = %q", err, f.read(f.calls))
	}
}

func TestOnlyTheUpdateItselfIsExpectedInAManifest(t *testing.T) {
	const before = `{"name":"web","dependencies":{"lib":"^1.0.0","other":"1.0.0"}}`
	for _, tc := range []struct {
		version, after string
		want           bool
	}{
		{"2.0.0", `{"name":"web","dependencies":{"lib":"^2.0.0","other":"1.0.0"}}`, true},
		{"2.0.0", `{"name":"web","dependencies":{"lib":"npm:@acme/lib@^2.0.0","other":"1.0.0"}}`, false},
		{"2.0.0", `{"name":"web","dependencies":{"other":"1.0.0"},"devDependencies":{"lib":"2.0.0"}}`, true},
		{"^1.0.0", `{"name":"web","dependencies":{"lib":"^1.0.1","other":"1.0.0"}}`, true},
		{"1.x", `{"name":"web","dependencies":{"lib":"~1.4.0","other":"1.0.0"}}`, true},
		{"*", before, true},
		{"<2", `{"name":"web","dependencies":{"lib":"^1.4.0","other":"1.0.0"}}`, true},
		{"latest", `{"name":"web","dependencies":{"lib":"^7.0.0","other":"1.0.0"}}`, true},
		{"latest", `{"name":"web","dependencies":{"lib":"npm:elsewhere@^7.0.0","other":"1.0.0"}}`, false},
		{"v1.2", `{"name":"web","dependencies":{"lib":"^7.0.0","other":"1.0.0"}}`, false},
		{"^1.0.0", `{"name":"web","dependencies":{"lib":"^2.0.0","other":"1.0.0"}}`, false},
		{"2.0.0", `{"name":"web","dependencies":{"lib":"^12.0.0","other":"1.0.0"}}`, false},
		{"2.0.0", `{"name":"web","dependencies":{"lib":"1.0.0","other":"1.0.0"}}`, false},
		{"2.0.0", `{"name":"web","dependencies":{"lib":"^2.0.0","other":"1.1.0"}}`, false},
		{"2.0.0", `{"name":"web","dependencies":{"lib":"^2.0.0","other":"1.0.0","extra":"1.0.0"}}`, false},
		{"2.0.0", `{"name":"web","dependencies":{"other":"1.0.0"}}`, false},
		{"2.0.0", `{"name":"web","scripts":{"x":"y"},"dependencies":{"lib":"^2.0.0","other":"1.0.0"}}`, false},
		{"2.0.0", `{"name":"web","private":true,"dependencies":{"lib":"^2.0.0","other":"1.0.0"}}`, false},
		{"2.0.0", `{"name":"web","bin":"./x.js","dependencies":{"lib":"^2.0.0","other":"1.0.0"}}`, false},
		{"2.0.0", `{"name":"web","dependencies":{"lib":"catalog:","other":"1.0.0"}}`, false},
		{"2.0.0", `{"name":"web","private":false,"resolutions":{},"dependencies":{"lib":"^2.0.0","other":"1.0.0"}}`, true},
		{"2.0.0", `{"name":"web","resolutions":{"other":"2.0.0"},"dependencies":{"lib":"^2.0.0","other":"1.0.0"}}`, false},
		{"2.0.0", `{`, false},
	} {
		if got := onlyUpdates(UpdateTarget{Package: "lib", NewVersion: tc.version}, []byte(before), []byte(tc.after), nil); got != tc.want {
			t.Errorf("onlyUpdates to %s with %s = %v", tc.version, tc.after, got)
		}
	}
}

func TestOnlyTheUpdateItselfIsExpectedInACatalog(t *testing.T) {
	const before = "packages: ['packages/*']\ncatalog:\n  other: 1.0.0\n  shared: ^1.0.0\n"
	for _, tc := range []struct {
		name, after string
		references  string
		want        bool
	}{
		{"lib", "packages: ['packages/*'] # kept\ncatalog:\n  lib: ^2.0.0\n  other: 1.0.0\n  shared: ^1.0.0\n", "catalog:", true},
		{"lib", before + "catalogs:\n  tools:\n    lib: ^2.0.0\n", "catalog:tools", true},
		{"lib", before, "", true},
		{"lib", before + "  lib: ^3.0.0\n", "", false},
		{"lib", before + "  lib: ^2.0.0\n  extra: 1.0.0\n", "catalog:", false},
		{"lib", before + "  lib: ^2.0.0\noverrides:\n  other: 2.0.0\n", "catalog:", false},
		{"shared", strings.Replace(before, "shared: ^1.0.0", "shared: ^2.0.0", 1), "catalog:", false}, // others can use it
	} {
		references, onlyAdds := catalogsWith(UpdateTarget{Package: tc.name, NewVersion: "2.0.0"}, []byte(before), []byte(tc.after))
		if strings.Join(references, " ") != tc.references || onlyAdds != tc.want {
			t.Errorf("%s in %q: %q, %v", tc.name, tc.after, references, onlyAdds)
		}
	}
}

func TestTidyDoesNotHideAnotherCommand(t *testing.T) {
	const before = `{"name":"@acme/web","bin":{"web":"./a.js"},"exports":{"require":"./a.js"}}`
	for after, want := range map[string]bool{
		`{"name":"@acme/web","exports":{"require":"./a.js"},"bin":"./a.js"}`:       true,
		`{"name":"@acme/web","exports":{"require":"./a.js"},"bin":"./b.js"}`:       false,
		`{"name":"@acme/web","exports":{"require":"./a.js"},"bin":{"x":"./a.js"}}`: false,
		`{"name":"@acme/web","exports":{},"bin":{"web":"./a.js"}}`:                 false,
		`{"name":"@acme/web","exports":{"require":"./a.js"}}`:                      false,
	} {
		if got := onlyUpdates(UpdateTarget{}, []byte(before), []byte(after), nil); got != want {
			t.Errorf("%s: %v", after, got)
		}
	}
}

func TestAnAliasKeepsThePackageItStandsFor(t *testing.T) {
	target := UpdateTarget{Package: "lib", RegistryName: "@acme/lib", NewVersion: "^1.0.0"}
	for wanted, want := range map[string]bool{"npm:@acme/lib@^1.0.1": true, "npm:other@^1.0.1": false, "^1.0.1": false, "npm:@acme/lib@^2.0.0": false} {
		after := `{"dependencies":{"lib":"` + wanted + `"}}`
		if got := onlyUpdates(target, []byte(`{"dependencies":{"lib":"npm:@acme/lib@^1.0.0"}}`), []byte(after), nil); got != want {
			t.Errorf("onlyUpdates with %s = %v", wanted, got)
		}
	}
}

// Checked against npm's own semver.
func TestRangesAllowWhatNpmAllows(t *testing.T) {
	for wanted, versions := range map[string][2]string{ // one allowed, one not
		"<2":              {"1.9.9", "2.0.0"},
		"<=1":             {"1.9.9", "2.0.0"},
		">1":              {"2.0.0", "1.9.9"},
		">=1.2":           {"1.2.0", "1.1.0"},
		"^1.x":            {"1.9.9", "2.0.0"},
		"~1.x":            {"1.9.9", "2.0.0"},
		"^0.1.0":          {"0.1.5", "0.2.0"},
		"^0.0.1":          {"0.0.1", "0.0.2"},
		"1 - 2":           {"2.1.0", "3.0.0"},
		"1.x || >=2.1":    {"2.1.0", "2.0.1"},
		">= 1.0.0 <1.2.0": {"1.1.0", "1.2.0"},
		"v1.2.3":          {"1.2.3", "1.2.4"},
		"~0.0.0":          {"0.0.9", "0.1.0"},
		"~1.0 || ~ 0.0.0": {"0.0.9", "1.1.0"},
		"~>0.0.0-beta.1":  {"0.0.9", "2.0.0"},
		"~>*":             {"2.0.0", "2.0.0-beta"},
	} {
		if !satisfiesRange(versions[0], wanted) || satisfiesRange(versions[1], wanted) {
			t.Errorf("%q: %s is %v, %s is %v", wanted, versions[0], satisfiesRange(versions[0], wanted), versions[1], satisfiesRange(versions[1], wanted))
		}
	}
	for _, wanted := range []string{"", " ", ">*", "1.0.x || >x", "latest", "workspace:*", ">=1.0.0,<2.0.0", "https://example.com/a.tgz"} {
		if satisfiesRange("1.0.0", wanted) {
			t.Errorf("%q isn't a range", wanted)
		}
	}
}

func TestAnEditToTheSamePackageDuringACommandStopsTheNext(t *testing.T) {
	f := newFakeUpdate(t, "npm", `[ "${PWD##*/}" = a ] && echo '{"dependencies":{"lib":"^2.0.0","extra":"1.0.0"}}' > package.json`, "mono/packages/a", "mono/packages/b")
	f.write(f.path("mono", "package.json"), `{"workspaces":["packages/*"],"packageManager":"npm@11.0.0"}`)
	f.scan()
	f.run(f.plan(UpdateRequest{Package: "lib"}))
	if calls := f.read(f.calls); strings.Contains(calls, "/b ") || calls == "" {
		t.Errorf("calls = %q, want only a's", calls)
	}
}

func TestARefreshIsNotExpectedToChangeAManifest(t *testing.T) {
	root := t.TempDir()
	manifest, lock := filepath.Join(root, "package.json"), filepath.Join(root, "pnpm-lock.yaml")
	baseline := map[string]string{manifest: "reviewed", lock: "reviewed"}
	for _, file := range []string{manifest, lock} {
		if err := os.WriteFile(file, []byte(`{"dependencies":{"lib":"1.0.0"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	recordChanges(&UpdateTarget{Package: "lib", Path: root, Workspace: root, LockRefresh: true, NewVersion: "compatible refresh"}, nil, baseline, []string{root})
	if baseline[manifest] != "reviewed" || baseline[lock] == "reviewed" {
		t.Errorf("baseline = %v, want only the lockfile accepted", baseline)
	}
}

func TestAnotherPackageEditedDuringACommandStopsTheNext(t *testing.T) {
	f := newFakeUpdate(t, "npm", `[ "${PWD##*/}" = a ] && echo '{"dependencies":{"lib":"^1.0.0","extra":"1.0.0"}}' > ../b/package.json`, "mono/packages/a", "mono/packages/b")
	f.write(f.path("mono", "package.json"), `{"workspaces":["packages/*"],"packageManager":"npm@11.0.0"}`)
	f.scan()
	f.run(f.plan(UpdateRequest{Package: "lib"}))
	if calls := f.read(f.calls); strings.Contains(calls, "/b ") || calls == "" {
		t.Errorf("calls = %q, want only a's", calls)
	}
}

func TestReformattingAnotherManifestDoesNotStopTheNext(t *testing.T) {
	f := newFakeUpdate(t, "npm", `[ "${PWD##*/}" = a ] && printf '{\n  "dependencies": {\n    "lib": "^1.0.0"\n  }\n}\n' > ../b/package.json`, "mono/packages/a", "mono/packages/b")
	f.write(f.path("mono", "package.json"), `{"workspaces":["packages/*"],"packageManager":"npm@11.0.0"}`)
	f.write(f.path("mono", "packages", "b", "package.json"), `{"private":false,"devDependencies":{},"dependencies":{"lib":"^1.0.0"}}`)
	f.scan()
	f.run(f.plan(UpdateRequest{Package: "lib"}))
	if calls := f.read(f.calls); !strings.Contains(calls, "/b ") {
		t.Errorf("calls = %q, want both", calls)
	}
}

func TestAnotherManagersWorkspaceFileIsIgnored(t *testing.T) {
	f := newFakeUpdate(t, "npm", "", "mono/packages/a")
	f.write(f.path("mono", "package.json"), `{"workspaces":["packages/*"],"packageManager":"npm@11.0.0"}`)
	f.write(f.path("mono", "packages", "a", "pnpm-workspace.yaml"), "packages: ['.']\n")
	f.scan()
	f.run(f.plan(UpdateRequest{Package: "lib"}))
	if f.read(f.calls) == "" {
		t.Error("the update didn't run")
	}
}

func TestAnotherPackageUnderTheSameNameIsNotAnUpdate(t *testing.T) {
	for _, wanted := range []string{"npm:replacement@^2.0.0", "^2.0.0"} { // the second is what an override leaves
		f := newFakeUpdate(t, "npm", `echo '{"dependencies":{"lib":"`+wanted+`"}}' > package.json
echo '{"lockfileVersion":3,"packages":{"":{"dependencies":{"lib":"`+wanted+`"}},"node_modules/lib":{"name":"replacement","version":"2.0.0"}}}' > package-lock.json`, "a")
		f.scan()
		if run := f.run(f.plan(UpdateRequest{Package: "lib"})); run.Updated != 0 {
			t.Errorf("%s: run = %+v", wanted, run.Projects)
		}
	}
}

func TestARevokedPermissionCoversAFailedUpdate(t *testing.T) {
	f := newFakeUpdate(t, "npm", "echo '{}' > package.json; rm .npmrc; exit 1", "a")
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"dist-tags":{"latest":"2.0.0"},"versions":{"2.0.0":{}}}`)
	}))
	defer private.Close()
	f.write(f.path("a", ".npmrc"), "registry="+private.URL+"\n")
	revoked := false
	osv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if revoked {
			t.Error("sent to the advisory service after being revoked")
		}
		io.WriteString(w, `{}`)
	}))
	defer osv.Close()
	f.service.reg = registry.New(registry.WithNPMConfigFromRoot(f.root), registry.WithoutCache())
	f.service.adv = advisory.New(advisory.WithBaseURL(osv.URL), advisory.WithoutCache())
	f.scan()
	if err := f.service.SetAdvisoryPermission("lib", true); err != nil {
		t.Fatal(err)
	}
	f.scan()
	req := f.plan(UpdateRequest{Package: "lib"})
	if err := NewService(f.root).SetAdvisoryPermission("lib", false); err != nil {
		t.Fatal(err)
	}
	revoked = true
	f.run(req)
}

func TestAnEditDuringACatalogUpdateIsNotAccepted(t *testing.T) {
	// The catalog changes, but then pnpm can't start.
	f := newFakeUpdate(t, "pnpm", "")
	root, err := filepath.EvalSymlinks(f.root)
	if err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(root, "app", "package.json")
	f.write(manifest, `{"packageManager":"pnpm@9.0.0","dependencies":{"lib":"catalog:","other":"^1.0.0"}}`)
	f.write(f.path("app", "pnpm-workspace.yaml"), "catalog:\n  lib: ^1.0.0\n")
	f.scan()
	plan, err := f.service.DryRunProjectUpdateAll(t.Context(), ProjectUpdateRequest{Projects: []string{"app"}})
	if err != nil || plan.Count != 2 || plan.Projects[0].CatalogFile == "" {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
	t.Setenv("PATH", "/usr/bin:/bin")
	before := plan.Baseline[manifest]
	if runTarget(t.Context(), root, plan, &plan.Projects[0]) {
		t.Error("counted as run, so edits made meanwhile would be accepted")
	}
	if !strings.Contains(f.read(plan.Projects[0].CatalogFile), "^2.0.0") || plan.Baseline[manifest] != before || before == "" {
		t.Errorf("catalog = %q", f.read(plan.Projects[0].CatalogFile))
	}
}

func TestIsRequested(t *testing.T) {
	for _, tc := range []struct {
		version, wanted string
		want            bool
	}{
		{"2.0.0-beta.1", "2.0.0-beta.1", true},
		{"2.0.0-beta.1", "^2.0.0-beta.1", true},
		{"2.0.0-beta.2", "2.0.0-beta.1", false},
		{"2.1.0", "^2.0.0", true},
		{"1.0.0", "2.0.0", false},
		{"1.0.0", ">1.0.0", false},
		{"1.0.0", ">=1.0.0", true},
	} {
		if got := isRequested(tc.version, tc.wanted); got != tc.want {
			t.Errorf("isRequested(%q, %q) = %v", tc.version, tc.wanted, got)
		}
	}
}
