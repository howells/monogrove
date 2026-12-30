package desktop

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
	"golang.org/x/mod/semver"
)

// catalogRootFor returns the workspace root whose pnpm-workspace.yaml holds the
// catalog for this project.
func catalogRootFor(p scanner.Project) string {
	if p.MonorepoRoot != "" {
		return p.MonorepoRoot
	}
	return p.Path
}

// rangePrefix returns the operator to keep when a range moves to a newer
// version: "^19.2.5" -> "^", ">=1.2.0" -> ">=". Anything else, such as "4.4.0"
// or "*", becomes an exact version. So does ">=1.2.0 <2.0.0", because ">=" alone
// would allow more than it did.
func rangePrefix(r string) string {
	if aliased, ok := aliasTargetVersion(r); ok && strings.HasPrefix(r, "npm:") {
		r = aliased
	}
	if strings.ContainsAny(strings.TrimSpace(r), " |") {
		return ""
	}
	for _, operator := range []string{"^", "~", ">="} {
		if strings.HasPrefix(r, operator) {
			return operator
		}
	}
	return ""
}

func catalogPrefixLabel(catalogName string) string {
	if catalogName == "" {
		return "catalog: "
	}
	return "catalog[" + catalogName + "]: "
}

// catalogTargetVersion computes the new value to write into the catalog for a
// cataloged dependency, resolved against the catalog's declared range and
// keeping its range operator so the catalog stays a range rather than a pin.
func catalogTargetVersion(dep scanner.Dependency, pkgInfo *registry.PackageInfo, strategy UpdateStrategy) string {
	base := ""
	if strategy == StrategyCurrentRange {
		// pnpm keeps what is installed until the catalog asks for something newer.
		base = newestInRange(dep.CatalogRange, dep.Current, pkgInfo)
	} else {
		base = resolveTargetVersion(dep, pkgInfo, strategy)
	}
	if base == "" {
		return ""
	}
	return rangePrefix(dep.CatalogRange) + base
}

// newestInRange returns the newest version that a range allows, or nothing when
// that isn't newer than the installed one.
func newestInRange(wanted, installed string, pkgInfo *registry.PackageInfo) string {
	allowed, err := parseSpec(wanted)
	if err != nil || pkgInfo == nil {
		return ""
	}
	// Versions are in order, so the first match from the end is the newest.
	for _, version := range slices.Backward(pkgInfo.Versions) {
		if semver.Compare("v"+version, "v"+installed) <= 0 {
			break
		}
		if allows(allowed, version) {
			return version
		}
	}
	return ""
}

// newCatalogTarget builds a deduped catalog update target. A catalog entry is
// shared by every consuming package, so seen (keyed by file+catalog+package)
// collapses those into a single update. Returns ok=false for a duplicate or
// when no target version can be resolved.
func newCatalogTarget(
	project scanner.Project,
	dep scanner.Dependency,
	pkgInfo *registry.PackageInfo,
	strategy UpdateStrategy,
	seen map[string]struct{},
) (UpdateTarget, bool) {
	root := catalogRootFor(project)
	catalogFile := filepath.Join(root, "pnpm-workspace.yaml")
	key := catalogFile + "\x00" + dep.CatalogName + "\x00" + dep.Name
	if _, dup := seen[key]; dup {
		return UpdateTarget{}, false
	}
	newValue := catalogTargetVersion(dep, pkgInfo, strategy)
	if newValue == "" {
		return UpdateTarget{}, false
	}
	seen[key] = struct{}{}
	return UpdateTarget{
		Package:        dep.Name,
		Project:        filepath.Base(root),
		Path:           root,
		PackageManager: "pnpm",
		Kind:           dep.Kind.String(),
		RegistryName:   dep.RegistryName,
		OldVersion:     dep.CatalogRange,
		NewVersion:     newValue,
		Severity:       dep.Severity.String(),
		Command: fmt.Sprintf(
			"pnpm-workspace.yaml %s%s -> %s, then pnpm install",
			catalogPrefixLabel(dep.CatalogName), dep.Name, newValue,
		),
		CatalogFile: catalogFile,
		CatalogName: dep.CatalogName,
	}, true
}

// resolveTargetVersion picks the version to install.
//
//   - "currentRange" asks for the package.json range, so that the package manager
//     chooses the newest version it allows. It may raise the start of the range
//     to that version. There is nothing to do when that is the installed one.
//   - "nextMajor", for major and critical updates, takes the latest patch of the
//     smallest later major in pkgInfo.MajorTips. A v3 project moves to v5 when
//     the package never published a v4.
//   - Everything else takes dep.Latest. So does "nextMajor" when no later major
//     can be found.
func resolveTargetVersion(dep scanner.Dependency, pkgInfo *registry.PackageInfo, strategy UpdateStrategy) string {
	if strategy == StrategyCurrentRange {
		understood := pkgInfo != nil && satisfiesRange(dep.Current, dep.Range)
		if understood && newestInRange(dep.Range, dep.Current, pkgInfo) == "" {
			return ""
		}
		return currentRangeTarget(dep)
	}
	if strategy != StrategyNextMajor {
		return dep.Latest
	}
	if dep.Severity != scanner.Major && dep.Severity != scanner.Critical {
		return dep.Latest
	}
	if pkgInfo == nil || len(pkgInfo.MajorTips) == 0 {
		return dep.Latest
	}
	currentMajor, ok := parseMajor(dep.Current)
	if !ok {
		return dep.Latest
	}
	// Walk tips, find smallest major strictly greater than current.
	bestMajor := -1
	for major := range pkgInfo.MajorTips {
		if major > currentMajor && (bestMajor == -1 || major < bestMajor) {
			bestMajor = major
		}
	}
	if bestMajor == -1 {
		return dep.Latest
	}
	return pkgInfo.MajorTips[bestMajor]
}

func currentRangeTarget(dep scanner.Dependency) string {
	r := strings.TrimSpace(dep.Range)
	if r == "" || strings.ContainsAny(r, " \t\r\n") {
		return ""
	}
	if strings.HasPrefix(r, "workspace:") ||
		strings.HasPrefix(r, "file:") ||
		strings.HasPrefix(r, "link:") ||
		strings.HasPrefix(r, "portal:") ||
		strings.HasPrefix(r, "catalog:") ||
		strings.HasPrefix(r, "git:") ||
		strings.HasPrefix(r, "git+") ||
		strings.HasPrefix(r, "http:") ||
		strings.HasPrefix(r, "https:") {
		return ""
	}
	if strings.HasPrefix(r, "npm:") {
		if version, ok := aliasTargetVersion(r); ok {
			return version
		}
		return ""
	}
	return r
}

func aliasTargetVersion(spec string) (string, bool) {
	target := strings.TrimPrefix(strings.TrimSpace(spec), "npm:")
	separator := strings.LastIndex(target, "@")
	if separator <= 0 || separator == len(target)-1 {
		return "", false
	}
	return target[separator+1:], true
}

// parseMajor extracts the major version from a semver string like "4.5.4".
// Returns false for unparseable input (workspace refs, URLs, etc.).
func parseMajor(version string) (int, bool) {
	v := strings.TrimLeft(strings.TrimSpace(version), "^~>=<v ")
	dotIdx := strings.IndexByte(v, '.')
	if dotIdx <= 0 {
		// Single-segment version like "4": all of it is the major.
		major, err := strconv.Atoi(v)
		if err != nil {
			return 0, false
		}
		return major, true
	}
	major, err := strconv.Atoi(v[:dotIdx])
	if err != nil {
		return 0, false
	}
	return major, true
}
