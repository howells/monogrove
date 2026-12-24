// Package scanner walks a root directory (like ~/Sites) and finds all projects
// that have dependency manifests (package.json, etc.).
//
// Think of this like a recursive directory search — it walks the filesystem,
// looks for files that indicate "this is a project with dependencies", and
// parses them into structured data.
package scanner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// DependencyKind distinguishes between production and dev dependencies.
// In TypeScript, you might use a union type: type Kind = "production" | "dev"
// In Go, we use typed constants (called "iota enums").
type DependencyKind int

const (
	Production DependencyKind = iota // iota starts at 0 and auto-increments
	Dev                              // This gets value 1
	Optional
	Peer
)

// String makes DependencyKind printable. This is Go's equivalent of
// implementing toString() — any type with a String() method gets used
// automatically when you print it.
func (k DependencyKind) String() string {
	switch k {
	case Production:
		return "production"
	case Dev:
		return "dev"
	case Optional:
		return "optional"
	case Peer:
		return "peer"
	default:
		return "unknown"
	}
}

// VersionSource describes where Dependency.Current came from.
type VersionSource string

const (
	VersionSourceManifest VersionSource = "manifest"
	VersionSourceLockfile VersionSource = "lockfile"
)

// UpdateSeverity indicates how urgently a dependency needs updating.
// Ordered from least to most urgent.
type UpdateSeverity int

const Unknown UpdateSeverity = -1

const (
	Current  UpdateSeverity = iota // Up to date — nothing to do
	Patch                          // e.g. 1.2.3 → 1.2.4 (bug fix)
	Minor                          // e.g. 1.2.3 → 1.3.0 (new features, backwards compatible)
	Major                          // e.g. 1.2.3 → 2.0.0 (breaking changes)
	Critical                       // Reserved for known security advisories
)

// String returns a human-readable label for the severity level.
func (s UpdateSeverity) String() string {
	switch s {
	case Unknown:
		return "unknown"
	case Current:
		return "current"
	case Patch:
		return "patch"
	case Minor:
		return "minor"
	case Major:
		return "major"
	case Critical:
		return "critical"
	default:
		return "unknown"
	}
}

// Dependency represents a single package dependency within a project.
// This is like one line in your package.json's "dependencies" or "devDependencies".
// Check records coverage separately from version drift and vulnerability severity.
type Check struct {
	Status      string     `json:"status"`
	Reason      string     `json:"reason,omitempty"`
	LastAttempt time.Time  `json:"lastAttempt,omitempty"`
	LastSuccess *time.Time `json:"lastSuccess,omitempty"`
	Stale       bool       `json:"stale"`
}

type Dependency struct {
	RegistryCheck    Check          `json:"registryCheck"`
	AdvisoryCheck    Check          `json:"advisoryCheck"`
	Drift            UpdateSeverity `json:"-"`
	SecuritySeverity string         `json:"securitySeverity,omitempty"`

	Name         string         // Manifest dependency name, e.g. "next" or alias "palette"
	RegistryName string         // Registry package name, e.g. "@acme/palette" for npm aliases
	Range        string         // The semver range from package.json, e.g. "^15.2.0"
	Current      string         // Installed version from lockfile, or manifest-range floor fallback
	Source       VersionSource  // Whether Current came from a lockfile or manifest range
	Latest       string         // Latest available on the registry (filled in later)
	Kind         DependencyKind // Production or Dev
	Severity     UpdateSeverity // How urgent is the update (filled in later)
	IsInternal   bool           // true when it is installed from a registry and one of the scanned projects publishes it
	Unpublished  bool           // true when it comes from a workspace, folder, Git or a download, not a registry
	// pnpm catalog protocol. When the manifest range is "catalog:" (or
	// "catalog:<name>"), the real range lives centrally in the workspace's
	// pnpm-workspace.yaml and is shared by every consuming package.
	IsCatalog    bool   // true when Range uses the catalog: protocol
	CatalogName  string // "" for the default catalog, else the named catalog
	CatalogRange string // the range declared in the catalog (e.g. "^19.2.5")
	// Advisories is the list of GHSA / CVE IDs that affect Current. Populated
	// during analysis; empty when there are no known advisories or the
	// installed version is not in any advisory's affected range. When
	// non-empty AND any advisory is HIGH/CRITICAL, Severity is escalated
	// to Critical.
	Advisories []string
}

// RegistryPackageName returns the package identity used for registry metadata.
func (d Dependency) RegistryPackageName() string {
	if d.RegistryName != "" {
		return d.RegistryName
	}
	return d.Name
}

// PackageManager indicates which package manager a project uses.
// We detect this by looking for lock files.
type PackageManager int

const (
	NPM  PackageManager = iota // package-lock.json
	PNPM                       // pnpm-lock.yaml
	Yarn                       // yarn.lock
	Bun                        // bun.lockb
)

// String returns the CLI command name for this package manager.
func (pm PackageManager) String() string {
	switch pm {
	case NPM:
		return "npm"
	case PNPM:
		return "pnpm"
	case Yarn:
		return "yarn"
	case Bun:
		return "bun"
	default:
		return "npm"
	}
}

// Project represents a single project directory that was found during scanning.
// This holds everything we know about one project in ~/Sites.
//
// In a monorepo, each workspace package (e.g. apps/web, packages/ui) is its
// own Project — it has its own dependencies and its own update commands. The
// monorepo's root package.json is also a Project (it usually has root-level
// dev tools). MonorepoRoot links workspace packages back to their parent so
// the UI can group them.
type Project struct {
	Name           string         // Display name (folder for standalone, "monorepo/path" for workspace packages)
	PackageName    string         // Name declared in package.json, empty when it has none
	Path           string         // Full filesystem path to the package's directory
	Dependencies   []Dependency   // All dependencies (prod + dev)
	PackageManager PackageManager // Which package manager this project uses
	LastScanned    time.Time      // When we last scanned this project
	MonorepoRoot   string         // Path to monorepo root, empty if standalone
	IsMonorepoRoot bool           // True if this Project is itself a monorepo root
	GroupDir       string         // Name of the grouping folder this repo lives in (e.g. "client-work"), empty for flat/top-level projects
}

// HealthSummary computes a quick count of dependencies by severity.
// Returns a map like: {Current: 6, Minor: 2, Major: 1}
//
// In TypeScript, this would be: Record<UpdateSeverity, number>
// In Go, it's map[UpdateSeverity]int
func (p *Project) HealthSummary() map[UpdateSeverity]int {
	// make() creates and initializes a map — similar to new Map() in JS
	summary := make(map[UpdateSeverity]int)
	for _, dep := range p.Dependencies {
		summary[dep.Severity]++
	}
	return summary
}

// TotalOutdated returns the count of dependencies that need updating.
func (p *Project) TotalOutdated() int {
	count := 0
	for _, dep := range p.Dependencies {
		if dep.Severity > Current {
			count++
		}
	}
	return count
}

// packageJSON mirrors the structure of a package.json file.
// We only parse the fields we care about. Go's JSON unmarshaling
// silently ignores fields that aren't in the struct (unlike strict TS parsing).
//
// The `json:"name"` tags tell Go's JSON decoder which JSON field maps to
// which struct field. Without these, it would try to match by field name
// (case-insensitive), but being explicit is better.
type packageJSON struct {
	Name                 string            `json:"name"`
	Dependencies         map[string]string `json:"dependencies"`
	DevDependencies      map[string]string `json:"devDependencies"`
	OptionalDependencies map[string]string `json:"optionalDependencies"`
	PeerDependencies     map[string]string `json:"peerDependencies"`
	// Workspaces is the npm/yarn workspaces field. It can be either a flat
	// array of patterns (`["apps/*", "packages/*"]`) or an object form
	// (`{"packages": ["apps/*"]}`). We use json.RawMessage so we can decode
	// either shape on demand.
	Workspaces json.RawMessage `json:"workspaces,omitempty"`
	// PackageManager is the Corepack-style declaration, e.g. "bun@1.3.4" or
	// "pnpm@9.0.0". When present, it is the authoritative signal for which
	// package manager owns the project — more reliable than lockfile sniffing,
	// which gets fooled when (a) a project has no lockfile yet, (b) multiple
	// lockfiles coexist after a migration, or (c) the package manager changed
	// its lockfile name across versions (Bun 1.2+ uses `bun.lock`, older Bun
	// used `bun.lockb`).
	PackageManager string `json:"packageManager,omitempty"`
}

// WorkspacePatterns extracts the glob patterns from a package.json workspaces
// field, supporting both the array form and the object form.
func (p *packageJSON) WorkspacePatterns() []string {
	if len(p.Workspaces) == 0 {
		return nil
	}
	// Try array form: ["apps/*", "packages/*"]
	var arr []string
	if err := json.Unmarshal(p.Workspaces, &arr); err == nil {
		return arr
	}
	// Try object form: {"packages": ["apps/*"]}
	var obj struct {
		Packages []string `json:"packages"`
	}
	if err := json.Unmarshal(p.Workspaces, &obj); err == nil {
		return obj.Packages
	}
	return nil
}

// pnpmWorkspaceFile mirrors the shape of pnpm-workspace.yaml. Beyond workspace
// globs it carries pnpm catalogs: a default `catalog:` map and any named
// `catalogs:` maps, each mapping a package name to a version range.
type pnpmWorkspaceFile struct {
	Packages []string                     `yaml:"packages"`
	Catalog  map[string]string            `yaml:"catalog"`
	Catalogs map[string]map[string]string `yaml:"catalogs"`
}

// catalogData holds the resolved catalogs for one workspace root.
type catalogData struct {
	def   map[string]string
	named map[string]map[string]string
}

// parseCatalogRef reports whether a manifest range uses the pnpm catalog
// protocol and, if so, which catalog: "catalog:" -> ("", true) for the default
// catalog, "catalog:react18" -> ("react18", true) for a named one.
func parseCatalogRef(manifestRange string) (string, bool) {
	if manifestRange == "catalog:" {
		return "", true
	}
	if name, ok := strings.CutPrefix(manifestRange, "catalog:"); ok {
		return name, true
	}
	return "", false
}

// catalogDeclaredRange looks up the range a catalog declares for a package.
func catalogDeclaredRange(c *catalogData, catalogName, pkg string) string {
	if c == nil {
		return ""
	}
	if catalogName == "" {
		return c.def[pkg]
	}
	if m, ok := c.named[catalogName]; ok {
		return m[pkg]
	}
	return ""
}

// lernaConfig mirrors the shape of lerna.json (only the packages field).
type lernaConfig struct {
	Packages []string `json:"packages"`
}

type pnpmLockfile struct {
	Importers map[string]pnpmImporter `yaml:"importers"`
}

type pnpmImporter struct {
	Dependencies         map[string]pnpmLockDependency `yaml:"dependencies"`
	DevDependencies      map[string]pnpmLockDependency `yaml:"devDependencies"`
	OptionalDependencies map[string]pnpmLockDependency `yaml:"optionalDependencies"`
}

type pnpmLockDependency struct {
	Version string
}

func (d *pnpmLockDependency) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		d.Version = value.Value
		return nil
	}
	if value.Kind != yaml.MappingNode {
		return nil
	}
	var raw struct {
		Version string `yaml:"version"`
	}
	if err := value.Decode(&raw); err != nil {
		return err
	}
	d.Version = raw.Version
	return nil
}

type npmLockfile struct {
	Packages map[string]npmLockPackage `json:"packages"`
}

type npmLockPackage struct {
	Version string `json:"version"`
}

// findWorkspacePatterns reads workspace declarations from a project root.
// Returns nil if the project isn't a monorepo. Checks (in order):
//   - package.json's `workspaces` field (npm, yarn, bun)
//   - pnpm-workspace.yaml (pnpm)
//   - lerna.json (lerna)
func findWorkspacePatterns(projectDir string, readFile func(string) ([]byte, error)) []string {
	// 1. package.json workspaces
	if data, err := readFile(filepath.Join(projectDir, "package.json")); err == nil {
		var pkg packageJSON
		if err := json.Unmarshal(data, &pkg); err == nil {
			if patterns := pkg.WorkspacePatterns(); len(patterns) > 0 {
				return patterns
			}
		}
	}
	// 2. pnpm-workspace.yaml
	if data, err := readFile(filepath.Join(projectDir, "pnpm-workspace.yaml")); err == nil {
		var pw pnpmWorkspaceFile
		if err := yaml.Unmarshal(data, &pw); err == nil && len(pw.Packages) > 0 {
			return pw.Packages
		}
	}
	// 3. lerna.json
	if data, err := readFile(filepath.Join(projectDir, "lerna.json")); err == nil {
		var lerna lernaConfig
		if err := json.Unmarshal(data, &lerna); err == nil && len(lerna.Packages) > 0 {
			return lerna.Packages
		}
	}
	return nil
}

// expandWorkspaceManifests walks the workspace glob patterns of a monorepo and
// returns the package.json paths of every workspace package found.
//
// Patterns like "apps/*", "packages/*", "modules/api/services/*" all work via
// Go's filepath.Glob. Recursive suffix globstars (`packages/**`) are handled by
// walking that subtree and collecting every package.json under it.
//
// Negation patterns ("!internal/private/*") are skipped — implementing exclude
// semantics correctly is non-trivial, and most monorepos don't use them.
func expandWorkspaceManifests(ctx context.Context, scanRoot, monorepoRoot string, patterns []string) ([]string, error) {
	var manifests []string
	seen := make(map[string]struct{})

	for _, pattern := range patterns {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if strings.HasPrefix(pattern, "!") {
			continue // negation, skip
		}
		if !safeWorkspacePattern(pattern) {
			continue
		}
		if strings.HasSuffix(pattern, "/**") {
			recursive, err := recursiveWorkspaceManifests(ctx, scanRoot, monorepoRoot, strings.TrimSuffix(pattern, "/**"))
			if err != nil {
				return nil, err
			}
			for _, manifest := range recursive {
				if _, dup := seen[manifest]; dup {
					continue
				}
				seen[manifest] = struct{}{}
				manifests = append(manifests, manifest)
			}
			continue
		}
		// filepath.Glob's "*" matches a single path segment, which is
		// exactly what workspace patterns mean.
		absPattern := filepath.Join(monorepoRoot, pattern)
		matches, err := filepath.Glob(absPattern)
		if err != nil {
			continue
		}
		for _, dir := range matches {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			manifest, ok := canonicalRegularFile(scanRoot, filepath.Join(dir, "package.json"))
			if !ok {
				continue
			}
			if _, dup := seen[manifest]; dup {
				continue
			}
			seen[manifest] = struct{}{}
			manifests = append(manifests, manifest)
		}
	}
	return manifests, nil
}

func recursiveWorkspaceManifests(ctx context.Context, scanRoot, monorepoRoot string, patternRoot string) ([]string, error) {
	base, err := filepath.EvalSymlinks(filepath.Join(monorepoRoot, patternRoot))
	if err != nil || !pathWithinRoot(scanRoot, base) {
		return nil, nil
	}
	info, err := os.Stat(base)
	if err != nil || !info.IsDir() {
		return nil, nil
	}
	var manifests []string
	err = filepath.WalkDir(base, func(path string, d os.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == "node_modules" || name == "vendor" || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == "package.json" {
			if manifest, ok := canonicalRegularFile(scanRoot, path); ok {
				manifests = append(manifests, manifest)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return manifests, nil
}

func safeWorkspacePattern(pattern string) bool {
	if pattern == "" || filepath.IsAbs(pattern) || filepath.VolumeName(pattern) != "" {
		return false
	}
	for _, component := range strings.FieldsFunc(pattern, func(r rune) bool {
		return r == '/' || r == '\\'
	}) {
		if component == ".." {
			return false
		}
	}
	return true
}

func pathWithinRoot(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func canonicalRegularFile(root, path string) (string, bool) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || !pathWithinRoot(root, resolved) {
		return "", false
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	return resolved, true
}

// ScanResult holds everything that came back from scanning a root directory.
type ScanResult struct {
	Projects   []Project
	TotalDeps  int
	UniqueDeps int
	ScannedAt  time.Time
	RootDir    string
	ScanTimeMs int64 // How long the scan took in milliseconds
}

// Scanner holds configuration for the scanning process.
type Scanner struct {
	RootDir  string // The directory to scan (e.g. ~/Sites)
	MaxDepth int    // How deep to look for package.json files

	// readFile is an injectable filesystem seam used by focused scanner tests.
	// Production scanners leave it nil and use os.ReadFile.
	readFile func(string) ([]byte, error)
}

// New creates a Scanner with sensible defaults.
// This is Go's equivalent of a constructor. By convention, Go uses
// New<Type>() functions instead of constructors (there are no classes!).
func New(rootDir string) *Scanner {
	return &Scanner{
		RootDir:  rootDir,
		MaxDepth: 2, // Look in ~/Sites/<project>/package.json (depth 2)
	}
}

func (s *Scanner) fileReader() func(string) ([]byte, error) {
	if s.readFile != nil {
		return s.readFile
	}
	return os.ReadFile
}

type manifestEntry struct {
	path         string
	monorepoRoot string
	pm           PackageManager
	locked       lockedVersionIndex
	catalogs     *catalogData
}

type scanState struct {
	root     string
	readFile func(string) ([]byte, error)
	locks    map[lockfileKey]*lockfileIndex
	catalogs map[string]*catalogData
}

type lockfileKey struct {
	root string
	pm   PackageManager
}

type lockfileIndex struct {
	pnpmImporters map[string]map[string]string
	npmImporters  map[string]map[string]string
}

// lockedVersionIndex is an immutable view for one package-lock importer.
// exact contains workspace-local versions; fallback contains root versions.
// pnpm importers use exact only.
type lockedVersionIndex struct {
	exact    map[string]string
	fallback map[string]string
}

func (i lockedVersionIndex) get(name string) string {
	if version := i.exact[name]; version != "" {
		return version
	}
	return i.fallback[name]
}

// Scan walks the root directory and finds all projects with package.json files.
// It preserves the original non-context-aware API for CLI and TUI callers.
func (s *Scanner) Scan() (*ScanResult, error) {
	return s.ScanContext(context.Background())
}

// ScanContext walks the root directory and finds all projects with package.json
// files. Discovery and parsing stop when ctx is cancelled.
//
// In TypeScript, you'd use Promise.all() to parallelize. In Go, we use
// a bounded pool of goroutines (lightweight threads) and sync.WaitGroup.
//
// Monorepo handling: after finding top-level package.json files, this checks
// each one for workspace declarations (npm/yarn workspaces, pnpm-workspace.yaml,
// or lerna.json) and expands them so each workspace package becomes its own
// Project. This is the only correct behavior — workspace packages have
// independent dependency sets and need independent updates.
func (s *Scanner) ScanContext(ctx context.Context) (*ScanResult, error) {
	start := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	root, err := canonicalRoot(s.RootDir)
	if err != nil {
		return nil, err
	}
	state := &scanState{
		root:     root,
		readFile: s.fileReader(),
		locks:    make(map[lockfileKey]*lockfileIndex),
		catalogs: make(map[string]*catalogData),
	}

	// Find all top-level package.json files (within MaxDepth, ignoring node_modules)
	rootManifests, err := s.findManifests(ctx, root)
	if err != nil {
		// Go's error handling pattern: return the zero value + the error.
		// There's no try/catch — the caller checks `if err != nil`.
		return nil, fmt.Errorf("finding manifests: %w", err)
	}

	var manifests []manifestEntry
	seen := make(map[string]struct{})
	addManifest := func(path, monorepoRoot string) {
		path, ok := canonicalRegularFile(root, path)
		if !ok {
			return
		}
		if _, dup := seen[path]; dup {
			return
		}
		seen[path] = struct{}{}
		manifests = append(manifests, manifestEntry{path: path, monorepoRoot: monorepoRoot})
	}

	// Standalone projects are added last: when the scan root is itself a
	// monorepo, its workspaces are also found on their own.
	standalone := []string{}
	for _, rootManifest := range rootManifests {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		projectDir := filepath.Dir(rootManifest)
		patterns := findWorkspacePatterns(projectDir, state.readFile)
		if len(patterns) == 0 {
			standalone = append(standalone, rootManifest)
			continue
		}
		// Monorepo — add the root itself (it usually has dev tools), then
		// expand workspace patterns and add each workspace package.json.
		addManifest(rootManifest, projectDir)
		workspaces, err := expandWorkspaceManifests(ctx, root, projectDir, patterns)
		if err != nil {
			return nil, err
		}
		for _, ws := range workspaces {
			addManifest(ws, projectDir)
		}
	}
	for _, manifest := range standalone {
		addManifest(manifest, "")
	}

	if err := state.prepareEntries(ctx, manifests); err != nil {
		return nil, err
	}

	// Parse manifests with a bounded worker pool. Keeping this pool small avoids
	// multiplying large shared-lockfile and manifest allocations on big roots.
	var (
		wg      sync.WaitGroup
		jobs    = make(chan manifestEntry)
		results = make(chan Project, len(manifests))
	)
	for range workerCount() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for entry := range jobs {
				if ctx.Err() != nil {
					return
				}
				project, err := state.parseProject(ctx, entry)
				if err != nil {
					if ctx.Err() == nil {
						fmt.Fprintf(os.Stderr, "warning: skipping %s: %v\n", entry.path, err)
					}
					continue
				}
				select {
				case results <- *project:
				case <-ctx.Done():
					return
				}
			}
		}()
	}

sendLoop:
	for _, entry := range manifests {
		select {
		case jobs <- entry:
		case <-ctx.Done():
			break sendLoop
		}
	}
	close(jobs)
	wg.Wait()
	close(results)
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	projects := make([]Project, 0, len(manifests))
	for project := range results {
		projects = append(projects, project)
	}

	markWorkspaceDependencies(projects)
	markInternalDependencies(projects)

	// Count unique dependencies across all projects
	uniqueDeps := make(map[string]bool)
	totalDeps := 0
	for _, p := range projects {
		for _, d := range p.Dependencies {
			uniqueDeps[d.Name] = true
			totalDeps++
		}
	}

	elapsed := time.Since(start)

	return &ScanResult{
		Projects:   projects,
		TotalDeps:  totalDeps,
		UniqueDeps: len(uniqueDeps),
		ScannedAt:  time.Now(),
		RootDir:    root,
		ScanTimeMs: elapsed.Milliseconds(),
	}, nil
}

func canonicalRoot(root string) (string, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolving scan root: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", fmt.Errorf("resolving scan root: %w", err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("checking scan root: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("scan root is not a directory: %s", resolved)
	}
	return resolved, nil
}

func workerCount() int {
	workers := runtime.GOMAXPROCS(0)
	if workers < 2 {
		workers = 2
	}
	if workers > 8 {
		workers = 8
	}
	return workers
}

// findManifests walks the root directory and returns paths to all package.json
// files, skipping node_modules and hidden directories.
func (s *Scanner) findManifests(ctx context.Context, root string) ([]string, error) {
	var manifests []string

	// Cache of "is this a grouping directory?" answers, keyed by absolute path,
	// so we stat each candidate parent for its package.json at most once.
	groupingCache := make(map[string]bool)
	isGrouping := func(dir string) bool {
		if cached, ok := groupingCache[dir]; ok {
			return cached
		}
		result := isGroupingDir(dir)
		groupingCache[dir] = result
		return result
	}

	// filepath.WalkDir is Go's equivalent of a recursive directory walk.
	// It calls our function for every file/directory it finds.
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return nil // Skip directories we can't read
		}

		// Level relative to root: the root itself is 0, a direct child is 1,
		// etc. (filepath.Rel returns "." for the root, which we treat as 0).
		rel, _ := filepath.Rel(root, path)
		level := 0
		if rel != "." {
			level = strings.Count(rel, string(filepath.Separator)) + 1
		}

		// Skip hidden directories and node_modules
		if d.IsDir() {
			name := d.Name()
			if strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" {
				return filepath.SkipDir // Tell WalkDir to skip this entire subtree
			}
			switch {
			case level < s.MaxDepth:
				// Above the manifest level — always descend.
				return nil
			case level == s.MaxDepth:
				// One level deeper than a flat project, e.g.
				// ~/Sites/client-work/<repo>. Only descend when the parent
				// is a "grouping" directory (collects repos but is not a
				// project itself). This surfaces grouped repos without pulling
				// a normal project's own subfolders (frontend/, packages/, …)
				// in as separate top-level projects.
				if isGrouping(filepath.Dir(path)) {
					return nil
				}
				return filepath.SkipDir
			default:
				// Deeper than one grouping level — stop.
				return filepath.SkipDir
			}
		}

		if d.Name() != "package.json" {
			return nil
		}

		// Manifests within the normal flat depth are always projects.
		if level <= s.MaxDepth {
			if manifest, ok := canonicalRegularFile(root, path); ok {
				manifests = append(manifests, manifest)
			}
			return nil
		}

		// One level deeper: keep it only when it lives inside a grouping
		// directory (its grandparent has no package.json of its own).
		if level == s.MaxDepth+1 && isGrouping(filepath.Dir(filepath.Dir(path))) {
			if manifest, ok := canonicalRegularFile(root, path); ok {
				manifests = append(manifests, manifest)
			}
		}

		return nil
	})

	return manifests, err
}

// isGroupingDir reports whether dir collects sibling projects rather than being
// a project itself — i.e. it has no package.json directly inside it. Grouping
// directories (e.g. ~/Sites/client-work holding many repos) are traversed one
// level deeper than the normal scan depth so the repos inside them are found.
func isGroupingDir(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "package.json"))
	return os.IsNotExist(err)
}

// groupDirFor returns the name of the grouping folder a project lives in — a
// directory under the scan root that collects sibling repos but is not itself a
// project (e.g. "client-work" for ~/Sites/client-work/web). It
// returns "" for flat projects directly under the root and for workspace
// members of a top-level monorepo (which is one project, not a folder of repos).
//
// The anchor is the monorepo root when the project is a workspace member, so a
// grouped monorepo's packages report the same group as the monorepo itself.
func groupDirFor(scanRoot, projectDir, monorepoRoot string) string {
	anchor := projectDir
	if monorepoRoot != "" {
		anchor = monorepoRoot
	}
	rel, err := filepath.Rel(scanRoot, anchor)
	if err != nil {
		return ""
	}
	segments := strings.Split(rel, string(filepath.Separator))
	if len(segments) < 2 {
		return "" // directly under the root — not grouped
	}
	if isGroupingDir(filepath.Join(scanRoot, segments[0])) {
		return segments[0]
	}
	return ""
}

// markInternalDependencies finds the packages installed from a registry that one
// of the scanned projects publishes. It needs Unpublished to be set.
func markInternalDependencies(projects []Project) {
	names := map[string]bool{}
	for _, project := range projects {
		if project.PackageName != "" {
			names[project.PackageName] = true
		}
	}
	for i := range projects {
		for j := range projects[i].Dependencies {
			dep := &projects[i].Dependencies[j]
			dep.IsInternal = !dep.Unpublished && names[dep.RegistryPackageName()]
		}
	}
}

// markWorkspaceDependencies finds the packages npm and Yarn 1 take from the same
// monorepo although the range looks like any other. A version in the lockfile
// means it was installed from a registry after all.
func markWorkspaceDependencies(projects []Project) {
	type member struct{ root, name string }
	members := map[member]bool{}
	for _, project := range projects {
		if project.MonorepoRoot != "" && project.PackageName != "" {
			members[member{project.MonorepoRoot, project.PackageName}] = true
		}
	}
	for i := range projects {
		for j := range projects[i].Dependencies {
			dep := &projects[i].Dependencies[j]
			if dep.Source != VersionSourceLockfile && members[member{projects[i].MonorepoRoot, dep.Name}] {
				dep.Unpublished = true
			}
		}
	}
}

// parseProject reads a package.json file and creates a Project from it.
//
// monorepoRoot is the absolute path to the parent monorepo root directory, or
// empty for standalone projects. When set, the Project's Name is constructed
// as "<monorepo-folder>/<workspace-rel-path>" so each workspace package has a
// unique, location-revealing name (e.g. "next-forge/apps/web"). The monorepo
// root itself keeps its plain folder name (e.g. "next-forge").
func (s *scanState) parseProject(ctx context.Context, entry manifestEntry) (*Project, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	manifestPath := entry.path
	monorepoRoot := entry.monorepoRoot
	resolvedManifest, ok := canonicalRegularFile(s.root, manifestPath)
	if !ok || resolvedManifest != manifestPath {
		return nil, fmt.Errorf("manifest is no longer a regular file inside the scan root")
	}
	// os.ReadFile reads an entire file into memory (like fs.readFileSync in Node)
	data, err := s.readFile(manifestPath)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", manifestPath, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Unmarshal is Go's JSON.parse(). It reads JSON bytes into a struct.
	var pkg packageJSON
	if err := json.Unmarshal(data, &pkg); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", manifestPath, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	projectDir := filepath.Dir(manifestPath)
	projectName := buildProjectName(projectDir, monorepoRoot)
	isMonorepoRoot := monorepoRoot != "" && projectDir == monorepoRoot

	// Build the dependency list from both dependencies and devDependencies
	var deps []Dependency

	for name, version := range pkg.Dependencies {
		if _, optional := pkg.OptionalDependencies[name]; optional {
			continue
		}
		deps = append(deps, newDependency(name, version, Production, entry.locked, entry.catalogs))
	}

	for name, version := range pkg.DevDependencies {
		deps = append(deps, newDependency(name, version, Dev, entry.locked, entry.catalogs))
	}
	for name, version := range pkg.OptionalDependencies {
		deps = append(deps, newDependency(name, version, Optional, entry.locked, entry.catalogs))
	}
	for name, version := range pkg.PeerDependencies {
		if _, ok := pkg.Dependencies[name]; ok {
			continue
		}
		if _, ok := pkg.DevDependencies[name]; ok {
			continue
		}
		if _, ok := pkg.OptionalDependencies[name]; ok {
			continue
		}
		deps = append(deps, newDependency(name, version, Peer, entry.locked, entry.catalogs))
	}

	return &Project{
		Name:           projectName,
		PackageName:    pkg.Name,
		Path:           projectDir,
		Dependencies:   deps,
		PackageManager: entry.pm,
		LastScanned:    time.Now(),
		MonorepoRoot:   monorepoRoot,
		IsMonorepoRoot: isMonorepoRoot,
		GroupDir:       groupDirFor(s.root, projectDir, monorepoRoot),
	}, nil
}

func (s *scanState) prepareEntries(ctx context.Context, entries []manifestEntry) error {
	for i := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		entry := &entries[i]
		projectDir := filepath.Dir(entry.path)
		isMonorepoRoot := entry.monorepoRoot != "" && projectDir == entry.monorepoRoot

		entry.pm = detectPackageManagerWithReader(projectDir, s.readFile)
		lockRoot := projectDir
		if !isMonorepoRoot && entry.monorepoRoot != "" {
			entry.pm = detectPackageManagerWithReader(entry.monorepoRoot, s.readFile)
			lockRoot = entry.monorepoRoot
		}
		key := lockfileKey{root: lockRoot, pm: entry.pm}
		index, ok := s.locks[key]
		if !ok {
			index = loadLockfileIndex(s.readFile, lockRoot, entry.pm)
			s.locks[key] = index
		}
		entry.locked = index.versionsFor(projectDir, entry.monorepoRoot, entry.pm)

		catalogRoot := entry.monorepoRoot
		if catalogRoot == "" {
			catalogRoot = projectDir
		}
		entry.catalogs = s.catalogData(catalogRoot)
	}
	return nil
}

func (s *scanState) catalogData(root string) *catalogData {
	if catalogs, ok := s.catalogs[root]; ok {
		return catalogs
	}
	catalogs := &catalogData{}
	if data, err := s.readFile(filepath.Join(root, "pnpm-workspace.yaml")); err == nil {
		var workspace pnpmWorkspaceFile
		if yaml.Unmarshal(data, &workspace) == nil {
			catalogs.def = workspace.Catalog
			catalogs.named = workspace.Catalogs
		}
	}
	s.catalogs[root] = catalogs
	return catalogs
}

func newDependency(name, manifestRange string, kind DependencyKind, locked lockedVersionIndex, catalogs *catalogData) Dependency {
	registryName := name
	if aliasName, _, ok := parseNpmAlias(manifestRange); ok && aliasName != "" {
		registryName = aliasName
	}
	current, source := currentVersion(name, registryName, manifestRange, locked)

	dep := Dependency{
		Name:         name,
		RegistryName: registryName,
		Range:        manifestRange,
		Current:      current,
		Source:       source,
		Kind:         kind,
	}

	declared := manifestRange
	if catalogName, ok := parseCatalogRef(manifestRange); ok {
		dep.IsCatalog = true
		dep.CatalogName = catalogName
		dep.CatalogRange = catalogDeclaredRange(catalogs, catalogName, name)
		// Without a lockfile hit, "catalog:" is not a usable current version;
		// fall back to the version the catalog itself declares.
		if source == VersionSourceManifest && dep.CatalogRange != "" {
			dep.Current = cleanVersion(dep.CatalogRange)
		}
		declared = dep.CatalogRange
	}
	dep.Unpublished = !publishedSpec(declared)

	return dep
}

func currentVersion(name, registryName, manifestRange string, locked lockedVersionIndex) (string, VersionSource) {
	if version := locked.get(name); version != "" {
		return version, VersionSourceLockfile
	}
	if registryName != name {
		if version := locked.get(registryName); version != "" {
			return version, VersionSourceLockfile
		}
	}
	return cleanVersion(manifestRange), VersionSourceManifest
}

func loadLockfileIndex(readFile func(string) ([]byte, error), lockRoot string, pm PackageManager) *lockfileIndex {
	switch pm {
	case PNPM:
		return loadPnpmLockfileIndex(readFile, lockRoot)
	case NPM:
		return loadNpmLockfileIndex(readFile, lockRoot)
	default:
		return loadParsedLockfileIndex(readFile, lockRoot, pm)
	}
}

func loadParsedLockfileIndex(readFile func(string) ([]byte, error), lockRoot string, pm PackageManager) *lockfileIndex {
	data, err := readFile(filepath.Join(lockRoot, lockfileNames[pm][0]))
	if err != nil {
		return &lockfileIndex{}
	}
	lock, err := parseLockfile(lockRoot, pm, data, readFile)
	if err != nil {
		return &lockfileIndex{}
	}
	if pm.layout() == PNPM {
		return pnpmLockfileIndex(lock.Importers)
	}
	versions := make(map[string]string, len(lock.Packages))
	for path, pkg := range lock.Packages {
		versions[path] = pkg.Version
	}
	return npmLockfileIndex(versions)
}

func loadPnpmLockfileIndex(readFile func(string) ([]byte, error), lockRoot string) *lockfileIndex {
	data, err := readFile(filepath.Join(lockRoot, "pnpm-lock.yaml"))
	if err != nil {
		return &lockfileIndex{}
	}
	var lock pnpmLockfile
	if err := yaml.Unmarshal(pnpmMainDocument(data), &lock); err != nil {
		return &lockfileIndex{}
	}
	return pnpmLockfileIndex(lock.Importers)
}

func pnpmLockfileIndex(importers map[string]pnpmImporter) *lockfileIndex {
	index := &lockfileIndex{pnpmImporters: make(map[string]map[string]string)}
	for importerKey, importer := range importers {
		locked := make(map[string]string)
		collectPnpmLockedVersions(locked, importer.Dependencies)
		collectPnpmLockedVersions(locked, importer.DevDependencies)
		collectPnpmLockedVersions(locked, importer.OptionalDependencies)
		index.pnpmImporters[importerKey] = locked
	}
	return index
}

func collectPnpmLockedVersions(locked map[string]string, deps map[string]pnpmLockDependency) {
	for name, dep := range deps {
		if version := cleanLockedVersion(dep.Version); version != "" {
			locked[name] = version
		}
	}
}

func loadNpmLockfileIndex(readFile func(string) ([]byte, error), lockRoot string) *lockfileIndex {
	data, err := readFile(filepath.Join(lockRoot, "package-lock.json"))
	if err != nil {
		return &lockfileIndex{}
	}
	var lock npmLockfile
	if err := json.Unmarshal(data, &lock); err != nil || len(lock.Packages) == 0 {
		return &lockfileIndex{}
	}
	versions := make(map[string]string, len(lock.Packages))
	for path, pkg := range lock.Packages {
		versions[path] = pkg.Version
	}
	return npmLockfileIndex(versions)
}

// npmLockfileIndex takes the version at each node_modules path.
func npmLockfileIndex(versions map[string]string) *lockfileIndex {
	index := &lockfileIndex{npmImporters: make(map[string]map[string]string)}
	rootVersions := make(map[string]string)
	workspaceVersions := make(map[string]map[string]string)
	for path, version := range versions {
		if version == "" {
			continue
		}
		if strings.HasPrefix(path, "node_modules/") {
			rootVersions[strings.TrimPrefix(path, "node_modules/")] = version
			continue
		}
		if marker := strings.Index(path, "/node_modules/"); marker > 0 {
			importer := path[:marker]
			name := path[marker+len("/node_modules/"):]
			if workspaceVersions[importer] == nil {
				workspaceVersions[importer] = make(map[string]string)
			}
			workspaceVersions[importer][name] = version
		}
	}

	index.npmImporters["."] = rootVersions
	for importer, overrides := range workspaceVersions {
		index.npmImporters[importer] = overrides
	}
	return index
}

func (i *lockfileIndex) versionsFor(projectDir, monorepoRoot string, pm PackageManager) lockedVersionIndex {
	importerKey := "."
	if monorepoRoot != "" && projectDir != monorepoRoot {
		if rel, err := filepath.Rel(monorepoRoot, projectDir); err == nil {
			importerKey = filepath.ToSlash(rel)
		}
	}
	switch pm.layout() {
	case PNPM:
		return lockedVersionIndex{exact: i.pnpmImporters[importerKey]}
	case NPM:
		rootVersions := i.npmImporters["."]
		if importerKey == "." {
			return lockedVersionIndex{exact: rootVersions}
		}
		return lockedVersionIndex{exact: i.npmImporters[importerKey], fallback: rootVersions}
	default:
		return lockedVersionIndex{}
	}
}

// buildProjectName returns a human-readable, unique name for a project.
//
//   - Standalone project: just the folder name ("cedar-street")
//   - Monorepo root:      the folder name ("next-forge")
//   - Workspace package:  "<monorepo-folder>/<rel-path>" ("next-forge/apps/web")
//
// Using the relative path (rather than the package.json `name` field) keeps
// names unique across monorepos that reuse common workspace names like "web"
// or "ui", and makes the location obvious in the UI.
func buildProjectName(projectDir, monorepoRoot string) string {
	if monorepoRoot == "" || projectDir == monorepoRoot {
		return filepath.Base(projectDir)
	}
	rel, err := filepath.Rel(monorepoRoot, projectDir)
	if err != nil {
		return filepath.Base(projectDir)
	}
	return filepath.Base(monorepoRoot) + "/" + rel
}

// detectPackageManager determines which package manager owns a project.
//
// Precedence:
//  1. The Corepack `"packageManager"` field in package.json — when present
//     it's the canonical, authoritative declaration ("bun@1.3.4", "pnpm@9.0.0",
//     etc.) and survives lockfile renames or missing lockfiles.
//  2. Lockfile presence, in specificity order. Note that Bun is checked via
//     both `bun.lock` (1.2+ text format) and `bun.lockb` (pre-1.2 binary).
//
// Falls back to npm when nothing matches.
func detectPackageManager(projectDir string) PackageManager {
	return detectPackageManagerWithReader(projectDir, os.ReadFile)
}

func detectPackageManagerWithReader(projectDir string, readFile func(string) ([]byte, error)) PackageManager {
	if pm, ok := packageManagerFromManifestWithReader(projectDir, readFile); ok {
		return pm
	}
	// Check in priority order — bun and pnpm first since they're more specific
	lockFiles := []struct {
		file string
		pm   PackageManager
	}{
		{"bun.lock", Bun},  // Bun 1.2+ default (text JSONC)
		{"bun.lockb", Bun}, // Bun pre-1.2 (binary)
		{"pnpm-lock.yaml", PNPM},
		{"yarn.lock", Yarn},
		{"package-lock.json", NPM},
	}

	for _, lf := range lockFiles {
		// os.Stat checks if a file exists (like fs.existsSync in Node)
		if _, err := os.Stat(filepath.Join(projectDir, lf.file)); err == nil {
			return lf.pm
		}
	}

	return NPM // Default fallback
}

// packageManagerFromManifest reads package.json's Corepack "packageManager"
// field. The spec format is "name@version[+sha]"; we only care about the name.
// Returns (_, false) when the manifest is missing, unreadable, or the field
// is empty/unrecognized — callers fall back to lockfile detection in that case.
func packageManagerFromManifest(projectDir string) (PackageManager, bool) {
	return packageManagerFromManifestWithReader(projectDir, os.ReadFile)
}

func packageManagerFromManifestWithReader(projectDir string, readFile func(string) ([]byte, error)) (PackageManager, bool) {
	data, err := readFile(filepath.Join(projectDir, "package.json"))
	if err != nil {
		return 0, false
	}
	var pkg packageJSON
	if err := json.Unmarshal(data, &pkg); err != nil {
		return 0, false
	}
	spec := strings.TrimSpace(pkg.PackageManager)
	if spec == "" {
		return 0, false
	}
	name := spec
	if at := strings.Index(spec, "@"); at >= 0 {
		name = spec[:at]
	}
	switch strings.ToLower(name) {
	case "bun":
		return Bun, true
	case "pnpm":
		return PNPM, true
	case "yarn":
		return Yarn, true
	case "npm":
		return NPM, true
	}
	return 0, false
}

// cleanVersion strips semver range prefixes (^, ~, >=, etc.) to get
// the base version number. For example: "^15.2.0" → "15.2.0"
//
// This is a simplified version — it handles the most common cases.
// Workspace references and URLs are returned as-is.
func cleanVersion(version string) string {
	if _, aliasRange, ok := parseNpmAlias(version); ok {
		version = aliasRange
	}
	// Trim common range prefixes
	version = strings.TrimLeft(version, "^~>=<")
	version = strings.TrimSpace(version)
	return version
}

func cleanLockedVersion(version string) string {
	version = strings.TrimSpace(version)
	if version == "" || strings.HasPrefix(version, "link:") || strings.HasPrefix(version, "workspace:") {
		return ""
	}
	if idx := strings.Index(version, "("); idx >= 0 {
		version = version[:idx]
	}
	if _, aliasRange, ok := parseNpmAlias(version); ok {
		return cleanVersion(aliasRange)
	}
	version = strings.TrimPrefix(version, "npm:")
	if packageVersion, ok := packageSpecVersion(version); ok {
		return cleanVersion(packageVersion)
	}
	return cleanVersion(version)
}

func parseNpmAlias(version string) (packageName string, aliasRange string, ok bool) {
	version = strings.TrimSpace(version)
	if !strings.HasPrefix(version, "npm:") {
		return "", "", false
	}
	target := strings.TrimPrefix(version, "npm:")
	if target == "" {
		return "", "", true
	}
	separator := strings.LastIndex(target, "@")
	if separator > 0 {
		return target[:separator], target[separator+1:], true
	}
	return target, "", true
}

func packageSpecVersion(spec string) (string, bool) {
	separator := strings.LastIndex(spec, "@")
	if separator <= 0 {
		return "", false
	}
	version := spec[separator+1:]
	if version == "" {
		return "", false
	}
	return version, true
}
