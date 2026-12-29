package scanner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDetectPackageManager(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		file string
		want PackageManager
	}{
		{name: "pnpm", file: "pnpm-lock.yaml", want: PNPM},
		{name: "yarn", file: "yarn.lock", want: Yarn},
		{name: "bun-text", file: "bun.lock", want: Bun},
		{name: "bun-binary", file: "bun.lockb", want: Bun},
		{name: "npm", file: "package-lock.json", want: NPM},
		{name: "pnpm before installing", file: "pnpm-workspace.yaml", want: PNPM},
		{name: "yarn before installing", file: ".yarnrc.yml", want: Yarn},
		{name: "bun before installing", file: "bunfig.toml", want: Bun},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, tt.file), []byte("lock"), 0o644); err != nil {
				t.Fatalf("WriteFile returned error: %v", err)
			}
			if got := detectPackageManager(dir, os.ReadFile); got != tt.want {
				t.Fatalf("detectPackageManager = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestDetectPackageManagerHonorsCorepackField confirms that the Corepack
// "packageManager" field in package.json decides the package manager when there
// is no lockfile, as in a new Bun project.
func TestDetectPackageManagerHonorsCorepackField(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		spec string
		want PackageManager
	}{
		{name: "bun", spec: "bun@1.3.4", want: Bun},
		{name: "pnpm", spec: "pnpm@9.0.0", want: PNPM},
		{name: "yarn", spec: "yarn@4.1.1", want: Yarn},
		{name: "npm", spec: "npm@10.5.0", want: NPM},
		{name: "bun-no-version", spec: "bun", want: Bun},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			mustWriteJSON(t, filepath.Join(dir, "package.json"), `{
				"name": "ll1",
				"packageManager": "`+tc.spec+`"
			}`)
			if got := detectPackageManager(dir, os.ReadFile); got != tc.want {
				t.Fatalf("detectPackageManager = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestDetectPackageManagerFieldOverridesLockfile confirms the Corepack field
// wins over a stray lockfile, such as a package-lock.json left behind by a
// migration.
func TestDetectPackageManagerFieldOverridesLockfile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	mustWriteJSON(t, filepath.Join(dir, "package.json"), `{
		"name": "ll1",
		"packageManager": "bun@1.3.4"
	}`)
	if err := os.WriteFile(filepath.Join(dir, "package-lock.json"), []byte("{}"), 0o644); err != nil {
		t.Fatalf("WriteFile returned error: %v", err)
	}
	if got := detectPackageManager(dir, os.ReadFile); got != Bun {
		t.Fatalf("detectPackageManager = %v, want %v (Corepack field should win over lockfile)", got, Bun)
	}
}

func TestCleanVersion(t *testing.T) {
	t.Parallel()

	if got := cleanVersion("^1.2.3"); got != "1.2.3" {
		t.Fatalf("cleanVersion = %q, want 1.2.3", got)
	}
	if got := cleanVersion(">= 1.2.3"); got != "1.2.3" {
		t.Fatalf("cleanVersion = %q, want 1.2.3", got)
	}
	if got := cleanVersion(">1.2.3"); got != ">1.2.3" {
		t.Fatalf("cleanVersion = %q, but that range leaves 1.2.3 out", got)
	}
	if got := cleanVersion("npm:@acme/palette@^0.10.0"); got != "0.10.0" {
		t.Fatalf("cleanVersion alias = %q, want 0.10.0", got)
	}
}

func TestScanContextReturnsCanceledBeforeWalking(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result, err := New(root).ScanContext(ctx)
	if result != nil {
		t.Fatalf("ScanContext result = %#v, want nil", result)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ScanContext error = %v, want context.Canceled", err)
	}
}

func TestScanCanonicalizesSymlinkRoot(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	realRoot := filepath.Join(base, "real")
	if err := os.MkdirAll(realRoot, 0o755); err != nil {
		t.Fatalf("MkdirAll real root: %v", err)
	}
	mustWriteJSON(t, filepath.Join(realRoot, "app/package.json"), `{
		"name": "app",
		"dependencies": {"react": "^19.0.0"}
	}`)
	symlinkRoot := filepath.Join(base, "linked")
	if err := os.Symlink(realRoot, symlinkRoot); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	canonicalRoot, err := filepath.EvalSymlinks(realRoot)
	if err != nil {
		t.Fatalf("EvalSymlinks real root: %v", err)
	}

	result, err := New(symlinkRoot).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}
	if result.RootDir != canonicalRoot {
		t.Fatalf("RootDir = %q, want canonical %q", result.RootDir, canonicalRoot)
	}
	project := findProject(result.Projects, "app")
	if project == nil {
		t.Fatal("app project not found")
	}
	if project.Path != filepath.Join(canonicalRoot, "app") {
		t.Fatalf("project Path = %q, want canonical path inside %q", project.Path, canonicalRoot)
	}
}

func TestScanRejectsInvalidRoot(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	fileRoot := filepath.Join(base, "file")
	if err := os.WriteFile(fileRoot, []byte("not a directory"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	for _, root := range []string{filepath.Join(base, "missing"), fileRoot} {
		if result, err := New(root).Scan(); err == nil || result != nil {
			t.Fatalf("Scan(%q) = (%#v, %v), want nil result and error", root, result, err)
		}
	}
}

func TestScanIgnoresUnsafeWorkspacePatterns(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	root := filepath.Join(base, "root")
	monorepo := filepath.Join(root, "mono")
	outside := filepath.Join(base, "outside")
	mustWriteJSON(t, filepath.Join(outside, "absolute/package.json"), `{"name":"absolute"}`)
	mustWriteJSON(t, filepath.Join(root, "escape/deep/parent/package.json"), `{"name":"parent"}`)
	mustWriteJSON(t, filepath.Join(monorepo, "packages/good/package.json"), `{"name":"good"}`)
	mustWriteJSON(t, filepath.Join(monorepo, "package.json"), fmt.Sprintf(`{
		"name": "mono",
		"workspaces": [%q, "../escape/deep/*", "packages/*"]
	}`, filepath.Join(outside, "*")))

	result, err := New(root).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}
	names := projectNames(result.Projects)
	want := []string{"mono", "mono/packages/good"}
	if !sliceEqualUnordered(names, want) {
		t.Fatalf("project names = %v, want %v", names, want)
	}
}

func TestScanExcludesDiscoveredManifestSymlinkEscape(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	root := filepath.Join(base, "root")
	outsideManifest := filepath.Join(base, "outside", "package.json")
	mustWriteJSON(t, outsideManifest, `{
		"name": "escaped",
		"dependencies": {"private-package": "^1.0.0"}
	}`)
	if err := os.MkdirAll(filepath.Join(root, "linked"), 0o755); err != nil {
		t.Fatalf("MkdirAll linked: %v", err)
	}
	if err := os.Symlink(outsideManifest, filepath.Join(root, "linked", "package.json")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	result, err := New(root).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}
	if len(result.Projects) != 0 {
		t.Fatalf("projects = %v, want no project from escaped manifest", projectNames(result.Projects))
	}
}

func TestScanExcludesWorkspaceSymlinkEscape(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	root := filepath.Join(base, "root")
	monorepo := filepath.Join(root, "mono")
	outside := filepath.Join(base, "outside")
	mustWriteJSON(t, filepath.Join(monorepo, "package.json"), `{
		"name": "mono",
		"workspaces": ["packages/*"]
	}`)
	mustWriteJSON(t, filepath.Join(monorepo, "packages/good/package.json"), `{"name":"good"}`)
	mustWriteJSON(t, filepath.Join(outside, "package.json"), `{"name":"escaped"}`)
	if err := os.Symlink(outside, filepath.Join(monorepo, "packages/escaped")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	result, err := New(root).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}
	names := projectNames(result.Projects)
	want := []string{"mono", "mono/packages/good"}
	if !sliceEqualUnordered(names, want) {
		t.Fatalf("project names = %v, want %v", names, want)
	}
}

func TestScanContextCancelsActiveWorkers(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for i := range 24 {
		mustWriteJSON(t, filepath.Join(root, fmt.Sprintf("app-%02d/package.json", i)), `{
			"name": "app",
			"dependencies": {"react": "^19.0.0"}
		}`)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	scan := New(root)
	var (
		mu       sync.Mutex
		reads    = make(map[string]int)
		started  = make(chan struct{})
		startOne sync.Once
	)
	scan.readFile = func(path string) ([]byte, error) {
		if filepath.Base(path) == "package.json" {
			mu.Lock()
			reads[path]++
			parseRead := reads[path] >= 3
			mu.Unlock()
			if parseRead {
				startOne.Do(func() { close(started) })
				<-ctx.Done()
				return nil, ctx.Err()
			}
		}
		return os.ReadFile(path)
	}

	done := make(chan error, 1)
	go func() {
		_, err := scan.ScanContext(ctx)
		done <- err
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("manifest workers did not start")
	}
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("ScanContext error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("ScanContext did not return promptly after cancellation")
	}
}

func TestScanBoundsConcurrentManifestReads(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for i := range 32 {
		mustWriteJSON(t, filepath.Join(root, fmt.Sprintf("app-%02d/package.json", i)), `{
			"name": "app",
			"dependencies": {"react": "^19.0.0"}
		}`)
	}

	scan := New(root)
	var active atomic.Int32
	var peak atomic.Int32
	scan.readFile = func(path string) ([]byte, error) {
		if filepath.Base(path) != "package.json" {
			return os.ReadFile(path)
		}
		current := active.Add(1)
		defer active.Add(-1)
		for {
			previous := peak.Load()
			if current <= previous || peak.CompareAndSwap(previous, current) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		return os.ReadFile(path)
	}

	if _, err := scan.Scan(); err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}
	if got := int(peak.Load()); got < 2 || got > workerCount() {
		t.Fatalf("peak concurrent manifest reads = %d, want between 2 and %d", got, workerCount())
	}
}

func TestScanReadsSharedLockfileOncePerScan(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	monorepo := filepath.Join(root, "mono")
	mustWriteJSON(t, filepath.Join(monorepo, "package.json"), `{
		"name": "mono",
		"packageManager": "pnpm@10.0.0",
		"workspaces": ["apps/*"]
	}`)
	for _, name := range []string{"one", "two", "three"} {
		mustWriteJSON(t, filepath.Join(monorepo, "apps", name, "package.json"), fmt.Sprintf(`{
			"name": %q,
			"dependencies": {"react": "^19.0.0"}
		}`, name))
	}
	lockPath := filepath.Join(monorepo, "pnpm-lock.yaml")
	if err := os.WriteFile(lockPath, []byte(`
importers:
  .: {}
  apps/one:
    dependencies:
      react: {specifier: ^19.0.0, version: 19.1.0}
  apps/two:
    dependencies:
      react: {specifier: ^19.0.0, version: 19.1.0}
  apps/three:
    dependencies:
      react: {specifier: ^19.0.0, version: 19.1.0}
`), 0o644); err != nil {
		t.Fatalf("WriteFile pnpm lock: %v", err)
	}
	canonicalLockPath, err := filepath.EvalSymlinks(lockPath)
	if err != nil {
		t.Fatalf("EvalSymlinks pnpm lock: %v", err)
	}

	scan := New(root)
	var lockReads atomic.Int32
	scan.readFile = func(path string) ([]byte, error) {
		if path == canonicalLockPath {
			lockReads.Add(1)
		}
		return os.ReadFile(path)
	}

	for scanNumber := int32(1); scanNumber <= 2; scanNumber++ {
		result, err := scan.Scan()
		if err != nil {
			t.Fatalf("Scan %d returned error: %v", scanNumber, err)
		}
		if len(result.Projects) != 4 {
			t.Fatalf("Scan %d projects = %d, want 4", scanNumber, len(result.Projects))
		}
		if got := lockReads.Load(); got != scanNumber {
			t.Fatalf("lockfile reads after scan %d = %d, want %d", scanNumber, got, scanNumber)
		}
	}
}

func TestScanReadsSharedPackageLockOncePerScan(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	monorepo := filepath.Join(root, "mono")
	mustWriteJSON(t, filepath.Join(monorepo, "package.json"), `{
		"name": "mono",
		"packageManager": "npm@11.0.0",
		"workspaces": ["apps/*"]
	}`)
	for _, name := range []string{"one", "two", "three"} {
		mustWriteJSON(t, filepath.Join(monorepo, "apps", name, "package.json"), fmt.Sprintf(`{
			"name": %q,
			"dependencies": {"react": "^19.0.0"}
		}`, name))
	}
	lockPath := filepath.Join(monorepo, "package-lock.json")
	mustWriteJSON(t, lockPath, `{
		"lockfileVersion": 3,
		"packages": {
			"node_modules/react": {"version": "19.1.0"}
		}
	}`)
	canonicalLockPath, err := filepath.EvalSymlinks(lockPath)
	if err != nil {
		t.Fatalf("EvalSymlinks package lock: %v", err)
	}

	scan := New(root)
	var lockReads atomic.Int32
	scan.readFile = func(path string) ([]byte, error) {
		if path == canonicalLockPath {
			lockReads.Add(1)
		}
		return os.ReadFile(path)
	}

	result, err := scan.Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}
	if len(result.Projects) != 4 {
		t.Fatalf("projects = %d, want 4", len(result.Projects))
	}
	if got := lockReads.Load(); got != 1 {
		t.Fatalf("package-lock reads = %d, want 1", got)
	}
}

// TestScanExpandsNpmWorkspaces confirms that npm/yarn-style workspaces in a
// root package.json are expanded so each workspace package becomes its own
// Project, with names derived from the path relative to the monorepo root.
func TestScanExpandsNpmWorkspaces(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	monorepoDir := filepath.Join(root, "next-forge")
	mustWriteJSON(t, filepath.Join(monorepoDir, "package.json"), `{
		"name": "next-forge",
		"workspaces": ["apps/*", "packages/*"],
		"devDependencies": {"turbo": "^2.0.0"}
	}`)
	mustWriteJSON(t, filepath.Join(monorepoDir, "apps/web/package.json"), `{
		"name": "web",
		"dependencies": {"next": "^15.0.0"}
	}`)
	mustWriteJSON(t, filepath.Join(monorepoDir, "apps/api/package.json"), `{
		"name": "api",
		"dependencies": {"hono": "^4.0.0"}
	}`)
	mustWriteJSON(t, filepath.Join(monorepoDir, "packages/ui/package.json"), `{
		"name": "@workspace/ui",
		"dependencies": {"react": "^19.0.0"}
	}`)

	result, err := New(root).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}

	names := projectNames(result.Projects)
	wantNames := []string{
		"next-forge",
		"next-forge/apps/api",
		"next-forge/apps/web",
		"next-forge/packages/ui",
	}
	if !sliceEqualUnordered(names, wantNames) {
		t.Fatalf("project names = %v, want %v", names, wantNames)
	}

	// Workspace packages should have MonorepoRoot pointing at the monorepo
	web := findProject(result.Projects, "next-forge/apps/web")
	if web == nil {
		t.Fatalf("workspace package web not found")
	}
	canonicalMonorepoDir, err := filepath.EvalSymlinks(monorepoDir)
	if err != nil {
		t.Fatalf("EvalSymlinks monorepo root: %v", err)
	}
	if web.MonorepoRoot != canonicalMonorepoDir {
		t.Fatalf("MonorepoRoot = %q, want %q", web.MonorepoRoot, canonicalMonorepoDir)
	}
	if web.IsMonorepoRoot {
		t.Fatalf("workspace package should not be flagged as monorepo root")
	}

	// Root project should be flagged as monorepo root
	rootProj := findProject(result.Projects, "next-forge")
	if rootProj == nil {
		t.Fatalf("monorepo root project not found")
	}
	if !rootProj.IsMonorepoRoot {
		t.Fatalf("monorepo root should be flagged IsMonorepoRoot")
	}
}

// TestScanExpandsPnpmWorkspaces confirms that pnpm-workspace.yaml is parsed
// and the workspace packages it declares are expanded.
func TestScanExpandsPnpmWorkspaces(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	monorepoDir := filepath.Join(root, "acme")
	mustWriteJSON(t, filepath.Join(monorepoDir, "package.json"), `{
		"name": "acme",
		"devDependencies": {"typescript": "^5.0.0"}
	}`)
	if err := os.WriteFile(filepath.Join(monorepoDir, "pnpm-workspace.yaml"), []byte(
		"packages:\n  - 'apps/*'\n  - 'packages/*'\n",
	), 0o644); err != nil {
		t.Fatalf("WriteFile pnpm-workspace.yaml: %v", err)
	}
	mustWriteJSON(t, filepath.Join(monorepoDir, "apps/web/package.json"), `{
		"name": "web",
		"dependencies": {"next": "^15.0.0"}
	}`)
	mustWriteJSON(t, filepath.Join(monorepoDir, "packages/config/package.json"), `{
		"name": "@acme/config",
		"dependencies": {"zod": "^4.0.0"}
	}`)

	result, err := New(root).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}

	names := projectNames(result.Projects)
	wantNames := []string{
		"acme",
		"acme/apps/web",
		"acme/packages/config",
	}
	if !sliceEqualUnordered(names, wantNames) {
		t.Fatalf("project names = %v, want %v", names, wantNames)
	}
}

func TestScanExpandsObjectFormWorkspaces(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	monorepoDir := filepath.Join(root, "object-workspaces")
	mustWriteJSON(t, filepath.Join(monorepoDir, "package.json"), `{
		"name": "object-workspaces",
		"workspaces": {"packages": ["apps/*", "packages/*"]},
		"devDependencies": {"turbo": "^2.0.0"}
	}`)
	mustWriteJSON(t, filepath.Join(monorepoDir, "apps/web/package.json"), `{
		"name": "web",
		"dependencies": {"next": "^15.0.0"}
	}`)
	mustWriteJSON(t, filepath.Join(monorepoDir, "packages/ui/package.json"), `{
		"name": "@object/ui",
		"dependencies": {"react": "^19.0.0"}
	}`)

	result, err := New(root).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}

	names := projectNames(result.Projects)
	wantNames := []string{
		"object-workspaces",
		"object-workspaces/apps/web",
		"object-workspaces/packages/ui",
	}
	if !sliceEqualUnordered(names, wantNames) {
		t.Fatalf("project names = %v, want %v", names, wantNames)
	}
}

// npm doesn't read lerna.json, so each package has its own lockfile.
func TestScanFindsPackagesOnlyLernaLists(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	monorepoDir := filepath.Join(root, "lerna-workspaces")
	mustWriteJSON(t, filepath.Join(monorepoDir, "package.json"), `{
		"name": "lerna-workspaces",
		"devDependencies": {"lerna": "^8.0.0"}
	}`)
	mustWriteJSON(t, filepath.Join(monorepoDir, "lerna.json"), `{
		"packages": ["packages/*"]
	}`)
	mustWriteJSON(t, filepath.Join(monorepoDir, "packages/ui/package.json"), `{
		"name": "@lerna/ui",
		"dependencies": {"react": "^19.0.0"}
	}`)

	result, err := New(root).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}

	names := projectNames(result.Projects)
	wantNames := []string{
		"lerna-workspaces",
		"ui",
	}
	if !sliceEqualUnordered(names, wantNames) {
		t.Fatalf("project names = %v, want %v", names, wantNames)
	}
}

func TestScanExpandsRecursivePnpmWorkspaces(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	monorepoDir := filepath.Join(root, "deep-workspaces")
	mustWriteJSON(t, filepath.Join(monorepoDir, "package.json"), `{
		"name": "deep-workspaces",
		"devDependencies": {"typescript": "^5.0.0"}
	}`)
	if err := os.WriteFile(filepath.Join(monorepoDir, "pnpm-workspace.yaml"), []byte(
		"packages:\n  - 'packages/**'\n",
	), 0o644); err != nil {
		t.Fatalf("WriteFile pnpm-workspace.yaml: %v", err)
	}
	mustWriteJSON(t, filepath.Join(monorepoDir, "packages/ui/package.json"), `{
		"name": "@deep/ui",
		"dependencies": {"react": "^19.0.0"}
	}`)
	mustWriteJSON(t, filepath.Join(monorepoDir, "packages/features/search/package.json"), `{
		"name": "@deep/search",
		"dependencies": {"zod": "^4.0.0"}
	}`)
	mustWriteJSON(t, filepath.Join(monorepoDir, "packages/features/search/node_modules/ignored/package.json"), `{
		"name": "ignored",
		"dependencies": {"left-pad": "^1.0.0"}
	}`)

	result, err := New(root).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}

	names := projectNames(result.Projects)
	wantNames := []string{
		"deep-workspaces",
		"deep-workspaces/packages/features/search",
		"deep-workspaces/packages/ui",
	}
	if !sliceEqualUnordered(names, wantNames) {
		t.Fatalf("project names = %v, want %v", names, wantNames)
	}
}

func TestScanUsesPnpmLockfileVersions(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	projectDir := filepath.Join(root, "locked-app")
	mustWriteJSON(t, filepath.Join(projectDir, "package.json"), `{
		"name": "locked-app",
		"dependencies": {"react": "^18.0.0"},
		"devDependencies": {"typescript": "^5.0.0"}
	}`)
	if err := os.WriteFile(filepath.Join(projectDir, "pnpm-lock.yaml"), []byte(`
importers:
  .:
    dependencies:
      react:
        specifier: ^18.0.0
        version: 18.2.0
    devDependencies:
      typescript:
        specifier: ^5.0.0
        version: 5.6.3
`), 0o644); err != nil {
		t.Fatalf("WriteFile pnpm-lock.yaml: %v", err)
	}

	result, err := New(root).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}
	project := findProject(result.Projects, "locked-app")
	if project == nil {
		t.Fatal("project not found")
	}

	assertDependencyVersion(t, *project, "react", "18.2.0", VersionSourceLockfile)
	assertDependencyVersion(t, *project, "typescript", "5.6.3", VersionSourceLockfile)
}

func TestScanTracksNpmAliasRegistryName(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	projectDir := filepath.Join(root, "aliased-app")
	mustWriteJSON(t, filepath.Join(projectDir, "package.json"), `{
		"name": "aliased-app",
		"dependencies": {"palette": "npm:@acme/palette@0.10.0"}
	}`)
	if err := os.WriteFile(filepath.Join(projectDir, "pnpm-lock.yaml"), []byte(`
importers:
  .:
    dependencies:
      palette:
        specifier: npm:@acme/palette@0.10.0
        version: '@acme/palette@0.10.0'
`), 0o644); err != nil {
		t.Fatalf("WriteFile pnpm-lock.yaml: %v", err)
	}

	result, err := New(root).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}
	project := findProject(result.Projects, "aliased-app")
	if project == nil {
		t.Fatal("project not found")
	}
	dep := findDependency(*project, "palette")
	if dep == nil {
		t.Fatal("dependency palette not found")
	}
	if dep.RegistryName != "@acme/palette" {
		t.Fatalf("RegistryName = %q, want @acme/palette", dep.RegistryName)
	}
	if dep.RegistryPackageName() != "@acme/palette" {
		t.Fatalf("RegistryPackageName = %q, want @acme/palette", dep.RegistryPackageName())
	}
	if dep.Current != "0.10.0" {
		t.Fatalf("Current = %q, want 0.10.0", dep.Current)
	}
	if dep.Source != VersionSourceLockfile {
		t.Fatalf("Source = %q, want %q", dep.Source, VersionSourceLockfile)
	}
	if dep.IsInternal {
		t.Fatal("a package no scanned project defines should not be internal")
	}

	mustWriteJSON(t, filepath.Join(root, "palette", "package.json"), `{"name": "@acme/palette"}`)
	result, err = New(root).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}
	if dep = findDependency(*findProject(result.Projects, "aliased-app"), "palette"); !dep.IsInternal {
		t.Fatal("an alias to a scanned project's package should be internal")
	}
}

func TestScanUsesPnpmWorkspaceImporterVersions(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	monorepoDir := filepath.Join(root, "workspace-lock")
	mustWriteJSON(t, filepath.Join(monorepoDir, "package.json"), `{
		"name": "workspace-lock",
		"devDependencies": {"turbo": "^2.0.0"}
	}`)
	if err := os.WriteFile(filepath.Join(monorepoDir, "pnpm-workspace.yaml"), []byte(
		"packages:\n  - 'apps/*'\n",
	), 0o644); err != nil {
		t.Fatalf("WriteFile pnpm-workspace.yaml: %v", err)
	}
	mustWriteJSON(t, filepath.Join(monorepoDir, "apps/web/package.json"), `{
		"name": "web",
		"dependencies": {"next": "^15.0.0"}
	}`)
	if err := os.WriteFile(filepath.Join(monorepoDir, "pnpm-lock.yaml"), []byte(`
importers:
  .:
    devDependencies:
      turbo:
        specifier: ^2.0.0
        version: 2.6.1
  apps/web:
    dependencies:
      next:
        specifier: ^15.0.0
        version: 15.5.4(react@19.2.0)
`), 0o644); err != nil {
		t.Fatalf("WriteFile pnpm-lock.yaml: %v", err)
	}

	result, err := New(root).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}

	rootProject := findProject(result.Projects, "workspace-lock")
	if rootProject == nil {
		t.Fatal("root project not found")
	}
	assertDependencyVersion(t, *rootProject, "turbo", "2.6.1", VersionSourceLockfile)

	web := findProject(result.Projects, "workspace-lock/apps/web")
	if web == nil {
		t.Fatal("web project not found")
	}
	assertDependencyVersion(t, *web, "next", "15.5.4", VersionSourceLockfile)
}

func TestScanUsesPackageLockVersions(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	projectDir := filepath.Join(root, "npm-app")
	mustWriteJSON(t, filepath.Join(projectDir, "package.json"), `{
		"name": "npm-app",
		"dependencies": {"@scope/pkg": "^1.0.0", "react": "^18.0.0"}
	}`)
	mustWriteJSON(t, filepath.Join(projectDir, "package-lock.json"), `{
		"lockfileVersion": 3,
		"packages": {
			"": {"dependencies": {"@scope/pkg": "^1.0.0", "react": "^18.0.0"}},
			"node_modules/@scope/pkg": {"version": "1.4.0"},
			"node_modules/react": {"version": "18.2.0"}
		}
	}`)

	result, err := New(root).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}
	project := findProject(result.Projects, "npm-app")
	if project == nil {
		t.Fatal("project not found")
	}

	assertDependencyVersion(t, *project, "@scope/pkg", "1.4.0", VersionSourceLockfile)
	assertDependencyVersion(t, *project, "react", "18.2.0", VersionSourceLockfile)
}

func TestScanUsesPackageLockWorkspaceVersionsBeforeRootFallback(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	monorepo := filepath.Join(root, "npm-workspace")
	mustWriteJSON(t, filepath.Join(monorepo, "package.json"), `{
		"name": "npm-workspace",
		"packageManager": "npm@11.0.0",
		"workspaces": ["apps/*"],
		"dependencies": {"react": "^18.0.0"}
	}`)
	mustWriteJSON(t, filepath.Join(monorepo, "apps/web/package.json"), `{
		"name": "web",
		"dependencies": {"react": "^19.0.0", "zod": "^4.0.0"}
	}`)
	mustWriteJSON(t, filepath.Join(monorepo, "package-lock.json"), `{
		"lockfileVersion": 3,
		"packages": {
			"node_modules/react": {"version": "18.2.0"},
			"node_modules/zod": {"version": "4.1.0"},
			"apps/web/node_modules/react": {"version": "19.1.0"}
		}
	}`)

	result, err := New(root).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}
	rootProject := findProject(result.Projects, "npm-workspace")
	if rootProject == nil {
		t.Fatal("root project not found")
	}
	assertDependencyVersion(t, *rootProject, "react", "18.2.0", VersionSourceLockfile)

	web := findProject(result.Projects, "npm-workspace/apps/web")
	if web == nil {
		t.Fatal("web project not found")
	}
	assertDependencyVersion(t, *web, "react", "19.1.0", VersionSourceLockfile)
	assertDependencyVersion(t, *web, "zod", "4.1.0", VersionSourceLockfile)
}

func TestScanFallsBackToManifestRangeWhenLockfileDoesNotResolvePackage(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	projectDir := filepath.Join(root, "fallback-app")
	mustWriteJSON(t, filepath.Join(projectDir, "package.json"), `{
		"name": "fallback-app",
		"dependencies": {"react": "^18.0.0"}
	}`)

	result, err := New(root).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}
	project := findProject(result.Projects, "fallback-app")
	if project == nil {
		t.Fatal("project not found")
	}

	assertDependencyVersion(t, *project, "react", "18.0.0", VersionSourceManifest)
}

// TestScanLeavesStandaloneProjectsAlone confirms that non-monorepo projects
// retain their flat folder name and have no MonorepoRoot.
func TestScanLeavesStandaloneProjectsAlone(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	mustWriteJSON(t, filepath.Join(root, "alpha/package.json"), `{
		"name": "alpha",
		"dependencies": {"react": "^19.0.0"}
	}`)

	result, err := New(root).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}
	if len(result.Projects) != 1 {
		t.Fatalf("expected 1 project, got %d", len(result.Projects))
	}
	p := result.Projects[0]
	if p.Name != "alpha" {
		t.Fatalf("Name = %q, want alpha", p.Name)
	}
	if p.MonorepoRoot != "" {
		t.Fatalf("MonorepoRoot = %q, want empty", p.MonorepoRoot)
	}
}

// TestScanFindsReposInGroupingFolders confirms the scanner goes one level deeper
// into folders that collect repos and have no package.json of their own (e.g.
// ~/Sites/client-work/<repo>), while still ignoring a normal project's nested
// subfolders.
func TestScanFindsReposInGroupingFolders(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	// Flat project directly under the root.
	mustWriteJSON(t, filepath.Join(root, "solo/package.json"), `{
		"name": "solo",
		"dependencies": {"react": "^19.0.0"}
	}`)

	// A normal project whose nested subfolder also has a package.json. That inner
	// manifest must not become a separate project, because its parent is one.
	mustWriteJSON(t, filepath.Join(root, "normal/package.json"), `{
		"name": "normal",
		"dependencies": {"next": "^15.0.0"}
	}`)
	mustWriteJSON(t, filepath.Join(root, "normal/frontend/package.json"), `{
		"name": "normal-frontend",
		"dependencies": {"react": "^19.0.0"}
	}`)

	// A grouping folder (no package.json of its own) holding sibling repos,
	// one of which is itself a workspace monorepo.
	mustWriteJSON(t, filepath.Join(root, "group/repo-a/package.json"), `{
		"name": "repo-a",
		"dependencies": {"lodash": "^4.17.0"}
	}`)
	mustWriteJSON(t, filepath.Join(root, "group/mono/package.json"), `{
		"name": "mono",
		"workspaces": ["packages/*"],
		"devDependencies": {"turbo": "^2.0.0"}
	}`)
	mustWriteJSON(t, filepath.Join(root, "group/mono/packages/lib/package.json"), `{
		"name": "mono-lib",
		"dependencies": {"react": "^19.0.0"}
	}`)

	result, err := New(root).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}

	names := projectNames(result.Projects)
	wantNames := []string{"solo", "normal", "repo-a", "mono", "mono/packages/lib"}
	if !sliceEqualUnordered(names, wantNames) {
		t.Fatalf("project names = %v, want %v", names, wantNames)
	}

	// The nested subfolder of a real project must not leak in as its own project.
	if findProject(result.Projects, "normal-frontend") != nil {
		t.Fatalf("normal/frontend should not be surfaced as a top-level project")
	}

	// Grouped repos carry their grouping folder; flat repos and workspace
	// members of a top-level monorepo do not.
	wantGroup := map[string]string{
		"solo":              "",
		"normal":            "",
		"repo-a":            "group",
		"mono":              "group",
		"mono/packages/lib": "group",
	}
	for name, want := range wantGroup {
		p := findProject(result.Projects, name)
		if p == nil {
			t.Fatalf("project %q not found", name)
		}
		if p.GroupDir != want {
			t.Fatalf("project %q GroupDir = %q, want %q", name, p.GroupDir, want)
		}
	}
}

// TestScanResolvesPnpmCatalogRefs confirms that dependencies using the pnpm
// catalog protocol are flagged and resolved to the range declared centrally in
// pnpm-workspace.yaml, for both the default and named catalogs.
func TestScanResolvesPnpmCatalogRefs(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	mono := filepath.Join(root, "ws")
	mustWriteJSON(t, filepath.Join(mono, "pnpm-workspace.yaml"), `packages:
  - "packages/*"
catalog:
  react: ^19.2.5
  date-fns: 4.4.0
catalogs:
  legacy:
    lodash: ^4.17.0
`)
	mustWriteJSON(t, filepath.Join(mono, "package.json"), `{
		"name": "ws",
		"workspaces": ["packages/*"]
	}`)
	mustWriteJSON(t, filepath.Join(mono, "packages/app/package.json"), `{
		"name": "app",
		"dependencies": {
			"react": "catalog:",
			"date-fns": "catalog:",
			"zod": "^3.0.0"
		},
		"devDependencies": { "lodash": "catalog:legacy" }
	}`)

	result, err := New(root).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}
	app := findProject(result.Projects, "ws/packages/app")
	if app == nil {
		t.Fatalf("workspace package app not found")
	}

	byName := make(map[string]Dependency)
	for _, d := range app.Dependencies {
		byName[d.Name] = d
	}

	cases := []struct {
		name        string
		isCatalog   bool
		catalog     string
		rangeDecl   string
		wantCurrent string
	}{
		{"react", true, "", "^19.2.5", "19.2.5"},
		{"date-fns", true, "", "4.4.0", "4.4.0"},
		{"lodash", true, "legacy", "^4.17.0", "4.17.0"},
		{"zod", false, "", "", ""},
	}
	for _, c := range cases {
		d, ok := byName[c.name]
		if !ok {
			t.Fatalf("dependency %q not found", c.name)
		}
		if d.IsCatalog != c.isCatalog {
			t.Fatalf("%s IsCatalog = %v, want %v", c.name, d.IsCatalog, c.isCatalog)
		}
		if !c.isCatalog {
			continue
		}
		if d.CatalogName != c.catalog {
			t.Fatalf("%s CatalogName = %q, want %q", c.name, d.CatalogName, c.catalog)
		}
		if d.CatalogRange != c.rangeDecl {
			t.Fatalf("%s CatalogRange = %q, want %q", c.name, d.CatalogRange, c.rangeDecl)
		}
		if d.Current != c.wantCurrent {
			t.Fatalf("%s Current = %q, want %q (catalog fallback)", c.name, d.Current, c.wantCurrent)
		}
	}
}

// --- helpers ---

func mustWriteJSON(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile %s: %v", path, err)
	}
}

func projectNames(projects []Project) []string {
	out := make([]string, 0, len(projects))
	for _, p := range projects {
		out = append(out, p.Name)
	}
	return out
}

func findProject(projects []Project, name string) *Project {
	for i := range projects {
		if projects[i].Name == name {
			return &projects[i]
		}
	}
	return nil
}

func assertDependencyVersion(t *testing.T, project Project, name, wantVersion string, wantSource VersionSource) {
	t.Helper()
	dep := findDependency(project, name)
	if dep == nil {
		t.Fatalf("dependency %q not found", name)
	}
	if dep.Current != wantVersion {
		t.Fatalf("%s Current = %q, want %q", name, dep.Current, wantVersion)
	}
	if dep.Source != wantSource {
		t.Fatalf("%s Source = %q, want %q", name, dep.Source, wantSource)
	}
}

func findDependency(project Project, name string) *Dependency {
	for i := range project.Dependencies {
		if project.Dependencies[i].Name == name {
			return &project.Dependencies[i]
		}
	}
	return nil
}

func sliceEqualUnordered(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	counts := make(map[string]int)
	for _, s := range a {
		counts[s]++
	}
	for _, s := range b {
		counts[s]--
		if counts[s] < 0 {
			return false
		}
	}
	return true
}

// Updates choose projects by name, so two repos called "web" in different
// folders must not share one.
func TestScanGivesProjectsWithTheSameFolderNameDifferentNames(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for _, dir := range []string{"web", "client-a/web", "client-b/web", "client-b/api"} {
		mustWriteJSON(t, filepath.Join(root, dir, "package.json"), `{"dependencies": {"react": "^19.0.0"}}`)
	}

	result, err := New(root).Scan()
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}
	names := projectNames(result.Projects)
	want := []string{"web", "client-a/web", "client-b/web", "api"}
	if !sliceEqualUnordered(names, want) {
		t.Fatalf("project names = %v, want %v", names, want)
	}
}

func TestScanReturnsProjectsInPathOrder(t *testing.T) {
	root := t.TempDir()
	var want []string
	for i := range 40 {
		name := fmt.Sprintf("project-%02d", i)
		want = append(want, name)
		mustWriteJSON(t, filepath.Join(root, name, "package.json"), `{"name": "`+name+`"}`)
	}
	for range 5 {
		result, err := New(root).Scan()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, project := range result.Projects {
			got = append(got, project.Name)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got %v", got)
		}
	}
}
