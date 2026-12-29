package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/config"
	"github.com/howells/monogrove/internal/desktop"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
)

func TestDesktopServeInvocationMustBeExact(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{args: []string{"desktop-serve", "--stdio"}, want: true},
		{args: []string{"desktop-serve"}, want: false},
		{args: []string{"desktop-serve", "--stdio", "--root", "/tmp"}, want: false},
		{args: []string{"--root", "/tmp", "desktop-serve", "--stdio"}, want: false},
		{args: []string{"Desktop-serve", "--stdio"}, want: false},
	} {
		if got := isDesktopServeInvocation(tc.args); got != tc.want {
			t.Errorf("isDesktopServeInvocation(%q) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestDesktopServeIsAbsentFromPublicSchemaAndHelp(t *testing.T) {
	t.Parallel()
	raw, err := json.Marshal(schemaResponse())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "desktop-serve") {
		t.Fatalf("private mode leaked into schema: %s", raw)
	}
	if strings.Contains(helpText(), "desktop-serve") {
		t.Fatal("private mode leaked into help")
	}
}

func TestRunDesktopServeHandlesMalformedInputAndEOF(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	var output bytes.Buffer
	var stderr bytes.Buffer
	err := runDesktopServe(context.Background(), bytes.NewBufferString("{bad json}\n"), &output, &stderr)
	if err != nil {
		t.Fatalf("runDesktopServe malformed input: %v", err)
	}
	if !strings.Contains(output.String(), `"code":"protocol/invalid-request"`) {
		t.Fatalf("output = %q, want structured invalid request", output.String())
	}

	output.Reset()
	stderr.Reset()
	if err := runDesktopServe(context.Background(), bytes.NewReader(nil), &output, &stderr); err != nil {
		t.Fatalf("runDesktopServe EOF: %v", err)
	}
	if output.Len() != 0 {
		t.Fatalf("EOF output = %q, want empty", output.String())
	}
}

func TestWriteLoadDiagnosticsSeparatesPrivacySkipsFromFailures(t *testing.T) {
	t.Parallel()

	result := &groveapp.LoadResult{
		RegistryErrors: map[string]error{"registry-failure": context.DeadlineExceeded},
		AdvisoryErrors: map[string]error{"osv-failure": context.DeadlineExceeded},
		AdvisorySkips: map[string]error{
			"private-one": registry.ErrAdvisoryAuthenticatedRegistry,
			"private-two": registry.ErrAdvisoryAuthenticatedRegistry,
			"custom":      registry.ErrAdvisoryCustomRegistry,
			"unsafe":      errors.New("do not expose secret-package.example"),
		},
	}

	var output bytes.Buffer
	writeLoadDiagnostics(&output, result)
	got := output.String()
	for _, want := range []string{
		"Warning: 1 package could not be checked against the registry.",
		"Warning: 1 security lookup failed.",
		"Notice: 4 packages were not sent to OSV.dev for security checks",
		"2: you are signed in to the package registry, so the name may be private",
		"1: the package registry is not the public npm registry",
		"1: skipped to keep private package names private",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("diagnostics = %q, want %q", got, want)
		}
	}
	for _, secret := range []string{"registry-failure", "osv-failure", "private-one", "private-two", "custom", "unsafe", "secret-package.example"} {
		if strings.Contains(got, secret) {
			t.Fatalf("diagnostics exposed package name %q: %s", secret, got)
		}
	}
}

func TestTheProjectsFolderComesFromTheFlagThenTheEnvironmentThenTheSettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, tc := range []struct{ flag, env, saved, want string }{
		{"", "", "", ""}, // nobody has chosen one yet
		{"", "", "/srv/saved", "/srv/saved"},
		{"", "/srv/env", "/srv/saved", "/srv/env"},
		{"/srv/flag", "/srv/env", "/srv/saved", "/srv/flag"},
		{"~/oss", "", "", filepath.Join(home, "oss")},
	} {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("MONOGROVE_ROOT", tc.env)
		if tc.saved != "" {
			if err := config.Save(&config.Config{RootPath: tc.saved}); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := findRoot(tc.flag); err != nil || got != tc.want {
			t.Errorf("%+v: got %q, %v", tc, got, err)
		}
	}
}

func TestTakeRoot(t *testing.T) {
	for _, tc := range []struct{ args, root, rest string }{
		{"scan --json", "", "scan --json"},
		{"--root /tmp/work outdated", "/tmp/work", "outdated"},
		{"scan --root=/tmp/work --json", "/tmp/work", "scan --json"},
	} {
		root, rest, err := takeRoot(strings.Fields(tc.args))
		if err != nil || root != tc.root || strings.Join(rest, " ") != tc.rest {
			t.Errorf("%s: got %q, %q, %v", tc.args, root, rest, err)
		}
	}
	for _, args := range []string{"--root", "--root=", "--root --json scan"} {
		if _, _, err := takeRoot(strings.Fields(args)); err == nil {
			t.Errorf("%s was accepted", args)
		}
	}
}

func TestParseUpdateOptionsRequiresKnownFlags(t *testing.T) {
	t.Parallel()

	if _, err := parseUpdateOptions([]string{"--bogus"}); err == nil {
		t.Fatal("parseUpdateOptions returned nil error for unknown flag")
	}
}

func TestParseUpdateOptionsRejectsYesAndDryRun(t *testing.T) {
	t.Parallel()

	if _, err := parseUpdateOptions([]string{"--yes", "--dry-run"}); err == nil {
		t.Fatal("parseUpdateOptions returned nil error for --yes with --dry-run")
	}
}

func TestParseUpdateOptionsAcceptsAllYes(t *testing.T) {
	t.Parallel()

	opts, err := parseUpdateOptions([]string{"--all", "--yes", "--json"})
	if err != nil {
		t.Fatalf("parseUpdateOptions returned error: %v", err)
	}
	if !opts.all || !opts.yes || opts.dryRun || !opts.output.json {
		t.Fatalf("opts = %+v, want all+yes", opts)
	}
}

func TestParseUpdateOptionsAcceptsProjectSubset(t *testing.T) {
	t.Parallel()

	opts, err := parseUpdateOptions([]string{"--projects", "alpha,beta", "--dry-run", "--fields=project,command", "--limit=10"})
	if err != nil {
		t.Fatalf("parseUpdateOptions returned error: %v", err)
	}
	if !opts.dryRun {
		t.Fatal("dryRun = false, want true")
	}
	if strings.Join(opts.projects, ",") != "alpha,beta" {
		t.Fatalf("projects = %v, want alpha,beta", opts.projects)
	}
	if strings.Join(opts.output.fields, ",") != "project,command" {
		t.Fatalf("fields = %v, want project,command", opts.output.fields)
	}
	if opts.output.limit != 10 {
		t.Fatalf("limit = %d, want 10", opts.output.limit)
	}
}

func TestParseUpdateOptionsRejectsAllWithProjects(t *testing.T) {
	t.Parallel()

	if _, err := parseUpdateOptions([]string{"--all", "--projects", "alpha"}); err == nil {
		t.Fatal("parseUpdateOptions returned nil error for --all with --projects")
	}
}

func TestRunUpdateRequiresConfirmation(t *testing.T) {
	if os.Getenv("MONOGROVE_TEST_RUN_UPDATE_REQUIRES_CONFIRMATION") == "1" {
		runUpdateCommand(t.TempDir(), []string{"react"})
		return
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("Executable returned error: %v", err)
	}
	cmd := exec.Command(exe, "-test.run=TestRunUpdateRequiresConfirmation$")
	cmd.Env = append(os.Environ(), "MONOGROVE_TEST_RUN_UPDATE_REQUIRES_CONFIRMATION=1")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("runUpdate without --dry-run or --yes exited successfully")
	}
	if !strings.Contains(string(out), "refusing to change projects without confirmation") {
		t.Fatalf("output = %q, want confirmation gate error", string(out))
	}
}

func TestPlanUpdatesPreservesNpmAlias(t *testing.T) {
	t.Parallel()

	result := &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Name:           "alpha",
				Path:           "/tmp/alpha",
				PackageManager: scanner.PNPM,
				Dependencies: []scanner.Dependency{
					{Name: "palette", RegistryName: "@acme/palette", Current: "0.10.0", Latest: "0.11.0", Severity: scanner.Minor},
				},
			},
		},
	}

	planned, err := desktop.BuildUpdatePlan(result, nil, "palette", []string{"alpha"}, desktop.StrategyLatest)
	if err != nil {
		t.Fatalf("planUpdates returned error: %v", err)
	}
	if planned[0].Command != "pnpm add palette@npm:@acme/palette@0.11.0" {
		t.Fatalf("command = %q, want alias-preserving command", planned[0].Command)
	}
}

func TestParseUpdateOptionsAcceptsPayloadJSON(t *testing.T) {
	t.Parallel()

	opts, err := parseUpdateOptions([]string{"--payload-json", `{"package":"typescript","projects":["alpha"],"dryRun":true}`})
	if err != nil {
		t.Fatalf("parseUpdateOptions returned error: %v", err)
	}
	if opts.packageName != "typescript" {
		t.Fatalf("packageName = %q, want typescript", opts.packageName)
	}
	if strings.Join(opts.projects, ",") != "alpha" {
		t.Fatalf("projects = %v, want alpha", opts.projects)
	}
	if !opts.dryRun {
		t.Fatal("dryRun = false, want true")
	}
}

func TestParseUpdateOptionsRejectsUnknownPayloadField(t *testing.T) {
	t.Parallel()

	if _, err := parseUpdateOptions([]string{"--payload-json", `{"package":"typescript","bogus":true}`}); err == nil {
		t.Fatal("parseUpdateOptions returned nil error for unknown payload field")
	}
}

func TestParseOutputOptions(t *testing.T) {
	t.Parallel()

	opts, rest, err := parseOutputOptions([]string{"demo", "--ndjson", "--fields", "name,latestVersion", "--limit", "5"})
	if err != nil {
		t.Fatalf("parseOutputOptions returned error: %v", err)
	}
	if strings.Join(rest, ",") != "demo" {
		t.Fatalf("rest = %v, want demo", rest)
	}
	if !opts.json || !opts.ndjson {
		t.Fatalf("opts = %+v, want json+ndjson", opts)
	}
	if strings.Join(opts.fields, ",") != "name,latestVersion" {
		t.Fatalf("fields = %v, want name,latestVersion", opts.fields)
	}
	if opts.limit != 5 {
		t.Fatalf("limit = %d, want 5", opts.limit)
	}
}

func TestPlanUpdatesProjectSubset(t *testing.T) {
	t.Parallel()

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
			{
				Name:           "beta",
				Path:           "/tmp/beta",
				PackageManager: scanner.NPM,
				Dependencies: []scanner.Dependency{
					{Name: "typescript", Current: "6.0.3", Latest: "6.0.3", Severity: scanner.Current},
				},
			},
		},
	}

	planned, err := desktop.BuildUpdatePlan(result, nil, "typescript", []string{"alpha"}, desktop.StrategyLatest)
	if err != nil {
		t.Fatalf("planUpdates returned error: %v", err)
	}
	if len(planned) != 1 {
		t.Fatalf("planned length = %d, want 1", len(planned))
	}
	if planned[0].Project != "alpha" {
		t.Fatalf("project = %q, want alpha", planned[0].Project)
	}
	if planned[0].Command != "pnpm add -D typescript@6.0.3" {
		t.Fatalf("command = %q, want pnpm add -D typescript@6.0.3", planned[0].Command)
	}
}

func TestPlanUpdatesErrorsWhenSelectedProjectIsCurrent(t *testing.T) {
	t.Parallel()

	result := &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Name:           "beta",
				Path:           "/tmp/beta",
				PackageManager: scanner.NPM,
				Dependencies: []scanner.Dependency{
					{Name: "typescript", Current: "6.0.3", Latest: "6.0.3", Severity: scanner.Current},
				},
			},
		},
	}

	if _, err := desktop.BuildUpdatePlan(result, nil, "typescript", []string{"beta"}, desktop.StrategyLatest); err == nil {
		t.Fatal("planUpdates returned nil error for selected current project")
	}
}

func TestCheckListsTheWorstFirstAndKeepsVulnerablePackagesWithNoLatest(t *testing.T) {
	project := scanner.Project{Name: "demo", Dependencies: []scanner.Dependency{
		{Name: "a", Current: "1.0.0", Latest: "1.0.1", Severity: scanner.Patch},
		{Name: "b", Current: "1.0.0", Latest: "2.0.0", Severity: scanner.Major},
		{Name: "c", Current: "1.0.0", Latest: "1.0.0", Severity: scanner.Current},
		{Name: "d", Current: "1.0.0", Severity: scanner.Critical, SecuritySeverity: "HIGH"},
		{Name: "e", Current: "1.0.0", Latest: "1.1.0", Severity: scanner.Minor},
	}}

	var out strings.Builder
	writeHealth(&out, project)
	want := `  vulnerable 1
  major      1
  minor      1
  patch      1
  current    1

  [HIGH] d                              1.0.0 → latest version not found
  [MAJOR] b                              1.0.0 → 2.0.0
  [MINOR] e                              1.0.0 → 1.1.0
  [PATCH] a                              1.0.0 → 1.0.1
`
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}

	var names []string
	for _, dep := range newCheckResponse(project).Dependencies {
		names = append(names, dep.Name)
	}
	if got := strings.Join(names, ""); got != "dbeac" {
		t.Errorf("JSON order = %q, want dbeac", got)
	}
}
