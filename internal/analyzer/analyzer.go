// Package analyzer compares installed dependency versions against the latest
// available versions and classifies how urgently each needs updating.
//
// This is the "brain" of Monogrove — it takes raw scan data + registry data
// and produces the enriched, severity-classified results that the TUI displays.
package analyzer

import (
	"sort"
	"strings"

	"github.com/howells/monogrove/internal/advisory"
	"github.com/howells/monogrove/internal/guidance"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
	"golang.org/x/mod/semver"
)

// PackageSpread shows how a single package is used across all projects.
// This powers the "Package Spread View" in the TUI.
type DependencyCheck struct {
	Project          string        `json:"project"`
	Version          string        `json:"version"`
	Source           string        `json:"source"`
	Registry         scanner.Check `json:"registry"`
	Advisory         scanner.Check `json:"advisory"`
	Drift            string        `json:"drift"`
	SecuritySeverity string        `json:"securitySeverity,omitempty"`
	Advisories       []string      `json:"advisories,omitempty"`
}

type PackageSpread struct {
	RegistryName string
	Checks       []DependencyCheck

	Name          string                 // Package name (e.g. "next")
	LatestVersion string                 // Latest on npm
	ProjectCount  int                    // Total number of projects using this
	VersionSpread []VersionUsage         // Which versions are used and where
	IsInternal    bool                   // Does one of the scanned projects publish this package?
	IsCatalog     bool                   // Is this managed by a pnpm catalog in any consumer?
	WorstSeverity scanner.UpdateSeverity // Most urgent update needed
	Guidance      []guidance.Note        // Lightweight editorial notes, if any
}

// VersionUsage tracks how many projects use a specific version of a package.
type VersionUsage struct {
	Version  string                 // The version string (e.g. "15.2.4")
	Source   scanner.VersionSource  // Whether Version came from a lockfile or manifest range
	Projects []string               // Names of projects using this version
	Severity scanner.UpdateSeverity // How far behind is this version?
}

// OverallStats provides high-level numbers for the dashboard.
type OverallStats struct {
	TotalProjects int
	TotalDeps     int
	UniqueDeps    int
	CurrentCount  int // Dependencies that are up to date
	PatchCount    int // Need patch updates
	MinorCount    int // Need minor updates
	MajorCount    int // Need major updates
	CriticalCount int // Have security issues
	ScanTimeMs    int64
}

// Analyze takes scan results and registry data, then enriches each dependency
// with its severity classification. It modifies the projects in-place.
//
// advisoryData is optional — pass nil to skip CVE checks. When provided, any
// dependency whose lockfile-backed installed version falls within a HIGH or CRITICAL
// advisory's affected range is escalated to Critical severity, and the
// matching advisory IDs are recorded on the dep.
//
// "In-place" means we modify the existing Project structs rather than
// returning new ones.
func Analyze(
	result *scanner.ScanResult,
	registryData map[string]*registry.PackageInfo,
	advisoryData map[string][]advisory.Advisory,
) {
	for i := range result.Projects {
		// We use `range` with the index and modify via &result.Projects[i]
		// to avoid working on a copy. In Go, `for _, project := range` gives
		// you a COPY of each element, so modifications wouldn't stick!
		project := &result.Projects[i]

		for j := range project.Dependencies {
			dep := &project.Dependencies[j]

			dep.Severity = scanner.Unknown
			dep.Drift = scanner.Unknown
			dep.Advisories = nil
			dep.SecuritySeverity = ""
			if dep.Unpublished {
				continue // a package of the same name on npm says nothing about it
			}
			registryName := dep.RegistryPackageName()

			// Look up the latest version from registry data
			info, found := registryData[registryName]
			if found {
				dep.Latest = info.LatestVersion
				dep.Severity = classifySeverity(dep.Current, dep.Latest)
				dep.Drift = dep.Severity
			}
			// If not in registry (private package, etc.), severity stays
			// at its zero value (Current); we still check advisories below.

			// Check for known security advisories that affect this version.
			// Strategy B: HIGH or CRITICAL escalates to scanner.Critical.
			// MODERATE/LOW are recorded but don't change severity.
			if advisoryData != nil && dep.Source == scanner.VersionSourceLockfile {
				for _, a := range advisoryData[registryName] {
					if !a.Affects(dep.Current) {
						continue
					}
					dep.Advisories = append(dep.Advisories, a.ID)
					if a.Severity.Rank() > advisory.Severity(dep.SecuritySeverity).Rank() {
						dep.SecuritySeverity = string(a.Severity)
					}
					if a.Severity == advisory.SeverityHigh ||
						a.Severity == advisory.SeverityCritical {
						dep.Severity = scanner.Critical
					}
				}
			}
		}
	}
}

// ComputeStats calculates the overall dashboard statistics.
func ComputeStats(result *scanner.ScanResult) OverallStats {
	stats := OverallStats{
		TotalProjects: len(result.Projects),
		TotalDeps:     result.TotalDeps,
		UniqueDeps:    result.UniqueDeps,
		ScanTimeMs:    result.ScanTimeMs,
	}

	for _, project := range result.Projects {
		for _, dep := range project.Dependencies {
			switch dep.Severity {
			case scanner.Current:
				stats.CurrentCount++
			case scanner.Patch:
				stats.PatchCount++
			case scanner.Minor:
				stats.MinorCount++
			case scanner.Major:
				stats.MajorCount++
			case scanner.Critical:
				stats.CriticalCount++
			}
		}
	}

	return stats
}

// BuildPackageSpreads creates the package-centric view of all dependencies.
// It groups by package name and shows the version distribution.
//
// Severity is taken from dep.Severity (set by Analyze, which already accounts
// for CVE escalation) rather than recomputed from version drift alone. This
// ensures a package on a CRITICAL-vulnerable version shows red even when its
// version drift would only register as patch/minor — the CVE wins.
func BuildPackageSpreads(result *scanner.ScanResult) []PackageSpread {
	// Step 1: Collect all usages of each package.
	// map[string]map[string][]string means:
	//   package name → version → list of project names
	//
	// In TypeScript: Record<string, Record<string, string[]>>
	usageMap := make(map[string]map[string][]string)
	checks := make(map[string][]DependencyCheck)
	registryNames := make(map[string]string)

	// Track the worst severity seen per (package, version) pair. We want the
	// max because dep.Severity has already been CVE-escalated for some
	// projects but not others (e.g. one project on the vulnerable version,
	// another on the same version but with a different scoping). The max
	// reflects the safety floor.
	severityMap := make(map[string]map[string]scanner.UpdateSeverity)
	sourceMap := make(map[string]map[string]scanner.VersionSource)

	// Track latest version and internal status per package
	latestMap := make(map[string]string)
	internalMap := make(map[string]bool)
	catalogMap := make(map[string]bool)

	for _, project := range result.Projects {
		for _, dep := range project.Dependencies {
			registryNames[dep.Name] = dep.RegistryPackageName()
			checks[dep.Name] = append(checks[dep.Name], DependencyCheck{Project: project.Name, Version: dep.Current, Source: string(dep.Source), Registry: dep.RegistryCheck, Advisory: dep.AdvisoryCheck, Drift: dep.Drift.String(), SecuritySeverity: dep.SecuritySeverity, Advisories: dep.Advisories})
			if _, ok := usageMap[dep.Name]; !ok {
				usageMap[dep.Name] = make(map[string][]string)
			}
			usageMap[dep.Name][dep.Current] = append(usageMap[dep.Name][dep.Current], project.Name)

			if _, ok := severityMap[dep.Name]; !ok {
				severityMap[dep.Name] = make(map[string]scanner.UpdateSeverity)
			}
			if old, ok := severityMap[dep.Name][dep.Current]; !ok || dep.Severity > old {
				severityMap[dep.Name][dep.Current] = dep.Severity
			}

			if _, ok := sourceMap[dep.Name]; !ok {
				sourceMap[dep.Name] = make(map[string]scanner.VersionSource)
			}
			if dep.Source == scanner.VersionSourceLockfile {
				sourceMap[dep.Name][dep.Current] = scanner.VersionSourceLockfile
			} else if sourceMap[dep.Name][dep.Current] == "" {
				sourceMap[dep.Name][dep.Current] = scanner.VersionSourceManifest
			}

			if dep.Latest != "" {
				latestMap[dep.Name] = dep.Latest
			}
			if dep.IsInternal {
				internalMap[dep.Name] = true
			}
			if dep.IsCatalog {
				catalogMap[dep.Name] = true
			}
		}
	}

	// Step 2: Build the PackageSpread structs
	var spreads []PackageSpread

	for pkgName, versions := range usageMap {
		latest := latestMap[pkgName]
		totalProjects := 0
		var versionUsages []VersionUsage
		worstSeverity := scanner.Unknown

		for version, projects := range versions {
			// Prefer the analyzer-set severity (CVE-aware) when available;
			// fall back to version-drift classification for packages that
			// weren't in the registry data (private packages etc.) and so
			// never had a Severity assigned.
			severity := severityMap[pkgName][version]
			if severity == scanner.Current {
				severity = classifySeverity(version, latest)
			}
			if severity > worstSeverity {
				worstSeverity = severity
			}

			versionUsages = append(versionUsages, VersionUsage{
				Version:  version,
				Source:   sourceMap[pkgName][version],
				Projects: projects,
				Severity: severity,
			})
			totalProjects += len(projects)
		}

		// Sort versions: latest first, then descending
		sort.Slice(versionUsages, func(i, j int) bool {
			return compareVersions(versionUsages[i].Version, versionUsages[j].Version) > 0
		})

		versionsForGuidance := make([]string, 0, len(versionUsages))
		for _, usage := range versionUsages {
			versionsForGuidance = append(versionsForGuidance, usage.Version)
		}

		spreads = append(spreads, PackageSpread{
			Name:          pkgName,
			RegistryName:  registryNames[pkgName],
			Checks:        checks[pkgName],
			LatestVersion: latest,
			ProjectCount:  totalProjects,
			VersionSpread: versionUsages,
			IsInternal:    internalMap[pkgName],
			IsCatalog:     catalogMap[pkgName],
			WorstSeverity: worstSeverity,
			Guidance:      guidance.Lookup(pkgName, versionsForGuidance),
		})
	}

	// Sort by project count (most used packages first)
	sort.Slice(spreads, func(i, j int) bool {
		if spreads[i].ProjectCount == spreads[j].ProjectCount {
			return spreads[i].Name < spreads[j].Name
		}
		return spreads[i].ProjectCount > spreads[j].ProjectCount
	})

	return spreads
}

// classifySeverity compares two version strings and returns how significant
// the version drift is. Security advisory severity should be handled as a
// separate signal; being old is not the same as being vulnerable.
func classifySeverity(current, latest string) scanner.UpdateSeverity {
	if latest == "" || current == "" {
		return scanner.Current
	}

	current = normalizeVersion(current)
	latest = normalizeVersion(latest)

	if current == "" || latest == "" || current == latest {
		return scanner.Current
	}

	cMajor := semver.Major(current)
	lMajor := semver.Major(latest)

	// Compare major versions
	if semver.Compare(lMajor, cMajor) > 0 {
		return scanner.Major
	}

	cMajorMinor := majorMinor(current)
	lMajorMinor := majorMinor(latest)

	// Same major — compare minor
	if semver.Compare(lMajorMinor, cMajorMinor) > 0 {
		return scanner.Minor
	}

	// Same major.minor — compare patch
	if semver.Compare(latest, current) > 0 {
		return scanner.Patch
	}

	return scanner.Current
}

func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimLeft(v, "^~>=<")
	if v == "" ||
		strings.HasPrefix(v, "workspace:") ||
		strings.HasPrefix(v, "link:") ||
		strings.HasPrefix(v, "file:") {
		return ""
	}
	if !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	if !semver.IsValid(v) {
		return ""
	}
	return v
}

func majorMinor(v string) string {
	withoutPatch := strings.TrimSuffix(v, semver.Prerelease(v))
	withoutBuild := strings.TrimSuffix(withoutPatch, semver.Build(withoutPatch))
	parts := strings.Split(withoutBuild, ".")
	if len(parts) < 2 {
		return semver.Major(v)
	}
	return parts[0] + "." + parts[1] + ".0"
}

// compareVersions compares two version strings for sorting.
// Returns positive if a > b, negative if a < b, 0 if equal.
func compareVersions(a, b string) int {
	aVersion := normalizeVersion(a)
	bVersion := normalizeVersion(b)
	if aVersion == "" && bVersion == "" {
		return strings.Compare(a, b)
	}
	if aVersion == "" {
		return -1
	}
	if bVersion == "" {
		return 1
	}
	return semver.Compare(aVersion, bVersion)
}
