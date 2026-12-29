package scanner

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// ResolvedNode is installed evidence: one instance as pulled in by one parent.
// Path is the shortest route from the project's direct dependency through that
// parent, never an invented range match. Packages from anywhere but a registry
// are coverage gaps instead: no advisory describes them.
type ResolvedNode struct {
	Project     string   `json:"project"`
	ProjectPath string   `json:"projectPath"`
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Instance    string   `json:"instance"`
	Lockfile    string   `json:"lockfile"`
	Path        []string `json:"path"`
	Direct      bool     `json:"direct"`
	Registry    string   `json:"-"` // where the lockfile says it came from, empty when it doesn't
}
type GraphCoverage struct {
	Project string `json:"project"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
}
type DependencyGraph struct {
	Nodes    []ResolvedNode  `json:"nodes"`
	Coverage []GraphCoverage `json:"coverage"`
}

// CoverageMissing marks a project with no lockfile. Nothing says which versions
// it has installed, so none of its packages are checked for security problems.
const CoverageMissing = "missing"

// Gaps lists the projects that could not be fully checked.
func Gaps(coverage []GraphCoverage) []GraphCoverage {
	gaps := []GraphCoverage{}
	for _, coverage := range coverage {
		if coverage.Status != "checked" {
			gaps = append(gaps, coverage)
		}
	}
	return gaps
}

// GapSummary says how many projects could not be fully checked, and how many
// of those have no lockfile. It is empty when every project was checked.
func GapSummary(gaps []GraphCoverage) string {
	if len(gaps) == 0 {
		return ""
	}
	noun := "projects"
	if len(gaps) == 1 {
		noun = "project"
	}
	missing := 0
	for _, gap := range gaps {
		if gap.Status == CoverageMissing {
			missing++
		}
	}
	if missing == len(gaps) {
		return fmt.Sprintf("%d %s not checked: no lockfile", missing, noun)
	}
	summary := fmt.Sprintf("%d %s not fully checked", len(gaps), noun)
	if missing > 0 {
		summary += fmt.Sprintf(", %d with no lockfile", missing)
	}
	return summary
}

var lockfileNames = map[PackageManager][]string{
	NPM:  {"package-lock.json"},
	PNPM: {"pnpm-lock.yaml"},
	Yarn: {"yarn.lock"},
	Bun:  {"bun.lock", "bun.lockb"},
}

func hasLockfile(root string, manager PackageManager) bool {
	for _, name := range lockfileNames[manager] {
		// Any other failure is reported when the file is read.
		if _, err := os.Lstat(filepath.Join(root, name)); !os.IsNotExist(err) {
			return true
		}
	}
	return false
}

type graphPackage struct {
	Name       string `json:"name" yaml:"name"`
	Version    string `json:"version" yaml:"version"`
	Resolved   string `json:"resolved" yaml:"resolved"`
	Resolution struct {
		Tarball string `yaml:"tarball"`
	} `json:"-" yaml:"resolution"` // where pnpm got it, when npm's usual address won't do
	Link                 bool              `json:"link" yaml:"link"`
	Dependencies         map[string]string `json:"dependencies" yaml:"dependencies"`
	OptionalDependencies map[string]string `json:"optionalDependencies" yaml:"optionalDependencies"`
	PeerDependencies     map[string]string `json:"peerDependencies" yaml:"peerDependencies"`
	DevDependencies      map[string]string `json:"devDependencies" yaml:"devDependencies"`
}
type graphLock struct {
	LockfileVersion any                     `json:"lockfileVersion" yaml:"lockfileVersion"`
	Packages        map[string]graphPackage `json:"packages" yaml:"packages"`
	Snapshots       map[string]graphPackage `yaml:"snapshots"`
	Importers       map[string]pnpmImporter `json:"-" yaml:"-"`
}

// ResolvedGraph reads each shared lock once. Unsupported or missing formats
// leave explicit coverage gaps rather than guessing transitive versions.
func ResolvedGraph(projects []Project) DependencyGraph {
	result := DependencyGraph{Nodes: []ResolvedNode{}, Coverage: []GraphCoverage{}}
	locks := map[string]*graphLock{}
	failures := map[string]error{}
	// A parsed lockfile can take tens of megabytes, so let each one go after the
	// last project that shares it.
	remaining := map[string]int{}
	for _, project := range projects {
		remaining[project.lockRoot()]++
	}
	for _, project := range projects {
		root := project.lockRoot()
		remaining[root]--
		if !hasLockfile(root, project.PackageManager) {
			result.Coverage = append(result.Coverage, GraphCoverage{project.Name, CoverageMissing, "No lockfile found. Install its packages, then rescan"})
			continue
		}
		lockpath := filepath.Join(root, lockfileNames[project.PackageManager][0])
		if _, err := os.Lstat(lockpath); project.PackageManager == Bun && os.IsNotExist(err) {
			result.Coverage = append(result.Coverage, GraphCoverage{project.Name, "unsupported", "bun.lockb can't be read. Run bun install --save-text-lockfile, then rescan"})
			continue
		}
		lock, seen := locks[lockpath]
		if !seen {
			b, err := readGraphLock(lockpath)
			if err == nil {
				lock, err = parseLockfile(root, project.PackageManager, b, readGraphLock)
			}
			if err == nil && lock.LockfileVersion == nil {
				err = fmt.Errorf("lockfile version missing")
			}
			if err != nil {
				failures[lockpath] = err
			}
			locks[lockpath] = lock
		}
		if remaining[root] == 0 {
			delete(locks, lockpath)
		}
		if err := failures[lockpath]; err != nil {
			result.Coverage = append(result.Coverage, GraphCoverage{project.Name, "unresolved", err.Error()})
			continue
		}
		layout := project.PackageManager.layout()
		rel, _ := filepath.Rel(root, project.Path)
		rel = filepath.ToSlash(rel)
		if rel == "." && layout == NPM {
			rel = ""
		}
		// A lockfile older than package.json can be missing some of what it asks for.
		// Peers are left out, because not every package manager installs them.
		declared := map[string]string{}
		for _, dep := range project.Dependencies {
			if !dep.Unpublished && dep.Kind != Peer {
				declared[dep.Name] = dep.Range
			}
		}
		gaps := 0
		outside := map[string]bool{}
		following := map[string]bool{}
		// Breadth first, so the first route to reach an instance is the shortest.
		// Each instance is expanded once: listing every route grows exponentially.
		type edge struct{ parent, child string }
		parent := ""
		reachedFrom := map[string]string{}
		edges := map[edge]bool{}
		queue := []func(){}
		expand := func(key string, dependencies func()) {
			if _, reached := reachedFrom[key]; reached {
				return
			}
			reachedFrom[key] = parent
			queue = append(queue, func() {
				parent = key
				dependencies()
			})
		}
		leadsTo := func(key string) bool {
			for ancestor := parent; ancestor != ""; ancestor = reachedFrom[ancestor] {
				if ancestor == key {
					return true
				}
			}
			return false
		}
		var visit func(key, name, wanted string, route []string)
		visit = func(key, name, wanted string, route []string) {
			entry, ok := lock.Packages[key]
			if layout == PNPM && lock.Snapshots != nil {
				entry, ok = lock.Snapshots[key]
			}
			if !ok {
				gaps++
				return
			}
			if entry.Link {
				target := path.Clean(entry.Resolved)
				if target == "." {
					target = "" // the root project
				}
				if target == ".." || strings.HasPrefix(target, "../") || following[key] {
					gaps++
					return
				}
				following[key] = true
				visit(target, name, wanted, route)
				delete(following, key)
				return
			}
			if layout == NPM && !strings.Contains(key, "node_modules/") {
				internalRoute := append(append([]string{}, route...), "workspace:"+key)
				expand(key, func() {
					walkEdges(lock, NPM, key, entry.Dependencies, false, internalRoute, visit, &gaps)
					walkEdges(lock, NPM, key, entry.OptionalDependencies, true, internalRoute, visit, &gaps)
				})
				return
			}
			if edges[edge{parent, key}] || leadsTo(key) {
				return
			}
			edges[edge{parent, key}] = true
			if entry.Name != "" {
				name = entry.Name
			}
			step := name
			if layout == PNPM && entry.Resolved == "" {
				// Peers are part of a snapshot's key, but not of its package's.
				described, _, _ := strings.Cut(key, "(")
				entry.Resolved = cmp.Or(entry.Resolution.Tarball, lock.Packages[described].Resolution.Tarball)
			}
			version, registry := publishedVersion(layout, key, name, wanted, entry)
			if version != "" {
				step += "@" + version
			}
			route = append(append(make([]string, 0, len(route)+1), route...), step)
			if version == "" {
				// Its own dependencies can still come from a registry.
				if !localFolder(key) && !localFolder(entry.Resolved) {
					outside[name] = true
				}
			} else {
				result.Nodes = append(result.Nodes, ResolvedNode{project.Name, project.Path, name, version, key, lockpath, route, len(route) == 1, registry})
			}
			expand(key, func() {
				walkEdges(lock, layout, key, entry.Dependencies, false, route, visit, &gaps)
				walkEdges(lock, layout, key, entry.OptionalDependencies, true, route, visit, &gaps)
				// Only peers with a concrete resolved instance count as installed.
				if layout == NPM {
					walkEdges(lock, NPM, key, entry.PeerDependencies, true, route, visit, &gaps)
				}
			})
		}
		if layout == PNPM {
			version := fmt.Sprint(lock.LockfileVersion)
			if !(strings.HasPrefix(version, "9") || strings.HasPrefix(version, "6") || strings.HasPrefix(version, "5")) {
				gaps++
			} else {
				if imp, ok := lock.Importers[rel]; ok {
					for name := range declared {
						if !imp.has(name) {
							gaps++
						}
					}
				}
				var visitImporter func(string, []string)
				visitImporter = func(importer string, route []string) {
					imp, ok := lock.Importers[importer]
					if !ok {
						gaps++
						return
					}
					expand("importer:"+importer, func() {
						for _, deps := range []map[string]pnpmLockDependency{imp.Dependencies, imp.DevDependencies, imp.OptionalDependencies} {
							for _, name := range sortedKeys(deps) {
								ref := deps[name].Version
								if strings.HasPrefix(ref, "link:") {
									linked := path.Clean(path.Join(importer, strings.TrimPrefix(ref, "link:")))
									if linked == ".." || strings.HasPrefix(linked, "../") {
										gaps++
										continue
									}
									visitImporter(linked, append(append([]string{}, route...), "workspace:"+linked))
									continue
								}
								key := pnpmKey(lock, name, ref)
								if key == "" {
									gaps++
									continue
								}
								real, _ := pnpmIdentity(key)
								visit(key, real, ref, route)
							}
						}
					})
				}
				visitImporter(rel, nil)
			}
		} else if fmt.Sprint(lock.LockfileVersion) != "2" && fmt.Sprint(lock.LockfileVersion) != "3" {
			gaps++
		} else if importer, ok := lock.Packages[rel]; ok {
			expand("importer:"+rel, func() {
				walkEdges(lock, NPM, rel, importer.Dependencies, false, nil, visit, &gaps)
				walkEdges(lock, NPM, rel, importer.DevDependencies, false, nil, visit, &gaps)
				walkEdges(lock, NPM, rel, importer.OptionalDependencies, true, nil, visit, &gaps)
				walkEdges(lock, NPM, rel, importer.PeerDependencies, true, nil, visit, &gaps)
				for _, listed := range []map[string]string{importer.Dependencies, importer.DevDependencies, importer.OptionalDependencies} {
					for name := range listed {
						delete(declared, name)
					}
				}
				walkEdges(lock, NPM, rel, declared, false, nil, visit, &gaps)
			})
		} else {
			gaps++
		}
		for len(queue) > 0 {
			next := queue[0]
			queue = queue[1:]
			next()
		}
		coverage := GraphCoverage{Project: project.Name, Status: "checked"}
		reasons := []string{}
		if len(outside) > 0 {
			reasons = append(reasons, fmt.Sprintf("Not from a package registry: %s", strings.Join(sortedKeys(outside), ", ")))
		}
		if gaps == 1 {
			reasons = append(reasons, "1 dependency could not be read from the lockfile")
		} else if gaps > 1 {
			reasons = append(reasons, fmt.Sprintf("%d dependencies could not be read from the lockfile", gaps))
		}
		if len(reasons) > 0 {
			coverage.Status = "unresolved"
			coverage.Reason = strings.Join(reasons, ". ")
		}
		result.Coverage = append(result.Coverage, coverage)
	}
	sort.Slice(result.Nodes, func(i, j int) bool {
		a, b := result.Nodes[i], result.Nodes[j]
		return a.Project+"\x00"+a.Instance < b.Project+"\x00"+b.Instance
	})
	return result
}

// lockRoot is the directory whose lockfile covers the project.
func (p Project) lockRoot() string {
	if p.MonorepoRoot != "" {
		return p.MonorepoRoot
	}
	return p.Path
}

func sortedKeys[T any](m map[string]T) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
func walkEdges(lock *graphLock, pm PackageManager, parent string, deps map[string]string, optional bool, route []string, visit func(key, name, wanted string, route []string), gaps *int) {
	for _, name := range sortedKeys(deps) {
		key := ""
		if pm == PNPM {
			key = pnpmKey(lock, name, deps[name])
		} else {
			dir := parent
			for {
				candidate := path.Join(dir, "node_modules", name)
				if _, ok := lock.Packages[candidate]; ok {
					key = candidate
					break
				}
				if dir == "" || dir == "." {
					break
				}
				dir = path.Dir(dir)
				if dir == "." {
					dir = ""
				}
			}
		}
		if key == "" {
			if !optional {
				*gaps++
			}
			continue
		}
		real := name
		if pm == PNPM {
			real, _ = pnpmIdentity(key)
		}
		visit(key, real, deps[name], route)
	}
}

// pnpmMainDocument skips the leading document pnpm 11 and later writes for the
// package manager itself when a project pins its pnpm version.
func pnpmMainDocument(lock []byte) []byte {
	if !bytes.HasPrefix(lock, []byte("---\n")) {
		return lock
	}
	if _, main, ok := bytes.Cut(lock, []byte("\n---\n")); ok {
		return main
	}
	return lock
}

// pnpmKeyParts is name@version since v6 and name/version before it. What
// follows the name can hold more of either separator: a peer, or an address.
var pnpmKeyParts = regexp.MustCompile(`^((?:@[^/]+/)?[^/@]+)[@/](.+)$`)

func pnpmIdentity(key string) (name, version string) {
	parts := pnpmKeyParts.FindStringSubmatch(strings.TrimPrefix(key, "/"))
	if parts == nil {
		return key, ""
	}
	version, _, _ = strings.Cut(parts[2], "(")
	version, _, _ = strings.Cut(version, "_")
	return parts[1], version
}
func pnpmKey(lock *graphLock, name, ref string) string {
	entries := lock.Packages
	if lock.Snapshots != nil {
		entries = lock.Snapshots
	}
	ref = strings.TrimPrefix(ref, "npm:")
	for _, key := range []string{ref, name + "@" + ref, "/" + name + "@" + ref, "/" + name + "/" + ref} {
		if _, ok := entries[key]; ok {
			return key
		}
	}
	return ""
}

// Locks are data, but a symlink or unbounded file is not supported inventory.
func readGraphLock(filename string) ([]byte, error) {
	info, err := os.Lstat(filename)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("lockfile must be a regular file")
	}
	if info.Size() > 64<<20 {
		return nil, fmt.Errorf("lockfile exceeds 64 MiB inventory limit")
	}
	f, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (64<<20)+1))
	if len(b) > 64<<20 {
		return nil, fmt.Errorf("lockfile exceeds 64 MiB inventory limit")
	}
	return b, err
}
