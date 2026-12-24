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
		"2: npm authentication is configured for the package registry",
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

// TestResolveRootDirReturnsEmptyWhenNoSource — the no-default contract.
// `monogrove` with no flag, no env, and no config returns an empty
// rootDir; main() then routes to first-run setup. The previous
// implementation silently fell back to ~/Sites, which only worked for
// users who happened to follow that convention.
func TestResolveRootDirReturnsEmptyWhenNoSource(t *testing.T) {
	t.Setenv("MONOGROVE_ROOT", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // ensure no on-disk config
	root, rest, err := resolveRootDir([]string{"scan", "--json"})
	if err != nil {
		t.Fatalf("resolveRootDir returned error: %v", err)
	}
	if root != "" {
		t.Fatalf("root = %q, want empty (signals first-run)", root)
	}
	if strings.Join(rest, ",") != "scan,--json" {
		t.Fatalf("rest = %v, want [scan --json]", rest)
	}
}

// TestResolveRootDirReadsConfig — the saved-choice fallback. After a
// user sets a root via the picker or `monogrove config set-root`, the
// CLI should pick it up automatically on subsequent runs.
func TestResolveRootDirReadsConfig(t *testing.T) {
	t.Setenv("MONOGROVE_ROOT", "")
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)

	// Pre-seed the config the way `monogrove config set-root` would.
	if err := os.MkdirAll(filepath.Join(xdg, "monogrove"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(xdg, "monogrove", "config.json"),
		[]byte(`{"version":1,"rootPath":"/srv/saved"}`),
		0o644,
	); err != nil {
		t.Fatal(err)
	}

	root, _, err := resolveRootDir([]string{"scan"})
	if err != nil {
		t.Fatalf("resolveRootDir returned error: %v", err)
	}
	if root != "/srv/saved" {
		t.Fatalf("root = %q, want /srv/saved", root)
	}
}

func TestResolveRootDirFlag(t *testing.T) {
	t.Setenv("MONOGROVE_ROOT", "/should/be/ignored")
	root, rest, err := resolveRootDir([]string{"--root", "/tmp/work", "outdated"})
	if err != nil {
		t.Fatalf("resolveRootDir returned error: %v", err)
	}
	if root != "/tmp/work" {
		t.Fatalf("root = %q, want /tmp/work", root)
	}
	if strings.Join(rest, ",") != "outdated" {
		t.Fatalf("rest = %v, want [outdated]", rest)
	}
}

func TestResolveRootDirFlagEqualsForm(t *testing.T) {
	t.Setenv("MONOGROVE_ROOT", "")
	root, _, err := resolveRootDir([]string{"--root=/tmp/work", "scan"})
	if err != nil {
		t.Fatalf("resolveRootDir returned error: %v", err)
	}
	if root != "/tmp/work" {
		t.Fatalf("root = %q, want /tmp/work", root)
	}
}

func TestResolveRootDirEnvFallback(t *testing.T) {
	t.Setenv("MONOGROVE_ROOT", "/srv/monorepo")
	root, _, err := resolveRootDir([]string{"scan"})
	if err != nil {
		t.Fatalf("resolveRootDir returned error: %v", err)
	}
	if root != "/srv/monorepo" {
		t.Fatalf("root = %q, want /srv/monorepo", root)
	}
}

func TestResolveRootDirExpandsTilde(t *testing.T) {
	t.Setenv("MONOGROVE_ROOT", "")
	home, _ := os.UserHomeDir()
	root, _, err := resolveRootDir([]string{"--root", "~/oss"})
	if err != nil {
		t.Fatalf("resolveRootDir returned error: %v", err)
	}
	if root != filepath.Join(home, "oss") {
		t.Fatalf("root = %q, want %q", root, filepath.Join(home, "oss"))
	}
}

func TestResolveRootDirRejectsBareFlag(t *testing.T) {
	if _, _, err := resolveRootDir([]string{"--root"}); err == nil {
		t.Fatal("resolveRootDir returned nil error for --root with no value")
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
		runUpdate(t.TempDir(), "react", updateOptions{})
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
	if opts.payloadPackage != "typescript" {
		t.Fatalf("payloadPackage = %q, want typescript", opts.payloadPackage)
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
