// Package analyzer compares installed dependency versions against the latest
// available versions and classifies how urgently each needs updating.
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
	Security      string                 // Worst advisory rating in any project, if any
	Guidance      []guidance.Note        // Lightweight editorial notes, if any
}

// VersionUsage tracks how many projects use a specific version of a package.
type VersionUsage struct {
	Version  string                 // The version string (e.g. "15.2.4")
	Source   scanner.VersionSource  // Whether Version came from a lockfile or manifest range
	Projects []string               // Names of projects using this version
	Severity scanner.UpdateSeverity // How far behind is this version?
	Security string                 // Worst advisory rating among those projects, if any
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
	CriticalCount int // Have a HIGH or CRITICAL advisory
	ScanTimeMs    int64
}

// Analyze sets the severity of each dependency in result, from its version drift
// and its known advisories.
//
// advisoryData may be nil, which skips the security check. Otherwise a
// dependency whose lockfile version is in the affected range of a HIGH or
// CRITICAL advisory becomes Critical, and the matching advisory IDs are recorded
// on it.
func Analyze(
	result *scanner.ScanResult,
	registryData map[string]*registry.PackageInfo,
	advisoryData map[string][]advisory.Advisory,
) {
	for i := range result.Projects {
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
			// Packages missing from the registry data keep an Unknown severity.

			// HIGH and CRITICAL advisories raise the severity to Critical. MODERATE
			// and LOW ones are recorded without changing it.
			if advisoryData != nil && dep.Source == scanner.VersionSourceLockfile {
				for _, a := range advisory.Affecting(advisoryData[registryName], dep.Current) {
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
// Severity comes from dep.Severity, which Analyze has already raised for
// advisories. A package on a vulnerable version therefore shows as critical even
// when it is only a patch behind.
func BuildPackageSpreads(result *scanner.ScanResult) []PackageSpread {
	// Package name → version → project names.
	usageMap := make(map[string]map[string][]string)
	checks := make(map[string][]DependencyCheck)
	registryNames := make(map[string]string)

	// The worst severity per (package, version). Two projects on the same version
	// can differ, because only versions read from a lockfile are checked against
	// advisories.
	severityMap := make(map[string]map[string]scanner.UpdateSeverity)
	securityMap := make(map[string]map[string]string)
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

			if _, ok := securityMap[dep.Name]; !ok {
				securityMap[dep.Name] = make(map[string]string)
			}
			securityMap[dep.Name][dep.Current] = worseRating(securityMap[dep.Name][dep.Current], dep.SecuritySeverity)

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

	var spreads []PackageSpread

	for pkgName, versions := range usageMap {
		latest := latestMap[pkgName]
		totalProjects := 0
		var versionUsages []VersionUsage
		worstSeverity := scanner.Unknown
		security := ""

		for version, projects := range versions {
			severity := severityMap[pkgName][version]
			if severity > worstSeverity {
				worstSeverity = severity
			}
			security = worseRating(security, securityMap[pkgName][version])

			versionUsages = append(versionUsages, VersionUsage{
				Version:  version,
				Source:   sourceMap[pkgName][version],
				Projects: projects,
				Severity: severity,
				Security: securityMap[pkgName][version],
			})
			totalProjects += len(projects)
		}

		// Newest version first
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
			Security:      security,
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

// worseRating returns the more serious of two advisory ratings.
func worseRating(a, b string) string {
	if advisory.Severity(b).Rank() > advisory.Severity(a).Rank() {
		return b
	}
	return a
}

// classifySeverity compares two version strings and returns how significant
// the version drift is. Advisories are handled separately, in Analyze. It is
// Unknown when either isn't a version, such as the range "1.x || 2.x" of a
// project with no lockfile.
func classifySeverity(current, latest string) scanner.UpdateSeverity {
	current = normalizeVersion(current)
	latest = normalizeVersion(latest)
	if current == "" || latest == "" {
		return scanner.Unknown
	}

	cMajor := semver.Major(current)
	lMajor := semver.Major(latest)

	// Compare major versions
	if semver.Compare(lMajor, cMajor) > 0 {
		return scanner.Major
	}

	cMajorMinor := majorMinor(current)
	lMajorMinor := majorMinor(latest)

	// Same major: compare minor
	if semver.Compare(lMajorMinor, cMajorMinor) > 0 {
		return scanner.Minor
	}

	// Same major.minor: compare patch
	if semver.Compare(latest, current) > 0 {
		return scanner.Patch
	}

	return scanner.Current
}

func normalizeVersion(v string) string {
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
