package desktop

import (
	"cmp"
	"maps"
	"slices"
	"sort"

	"github.com/howells/monogrove/internal/advisory"
	"github.com/howells/monogrove/internal/analyzer"
	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/config"
	"github.com/howells/monogrove/internal/guidance"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
)

// GraphSummary is the load-response view of the resolved graph: per-project
// coverage only. The full node list stays inside the helper, where findings
// and prompts already carry their own introducing paths;
// serialising every resolved instance made the response exceed the
// protocol frame limit on real workspace roots.
type GraphSummary struct {
	Coverage []scanner.GraphCoverage `json:"coverage"`
}

// Snapshot is the complete data model needed by the first desktop screen.
//
// Projects holds the analyzed (filtered) subset; AvailableProjects holds
// every project under the root so the picker UI can present the full list
// regardless of the active filter.
type Snapshot struct {
	Graph             *GraphSummary            `json:"graph,omitempty"`
	Findings          []SecurityFinding        `json:"findings,omitempty"`
	Releases          []registry.Release       `json:"releases,omitempty"`
	AdvisoryChecks    map[string]scanner.Check `json:"advisoryChecks,omitempty"`
	RootDir           string                   `json:"rootDir"`
	Stats             Stats                    `json:"stats"`
	Packages          []PackageSpread          `json:"packages"`
	Projects          []Project                `json:"projects"`
	AvailableProjects []ProjectListing         `json:"availableProjects"`
	Repositories      []Repository             `json:"repositories"`
	StarredPackages   []string                 `json:"starredPackages"`
	ProjectFilter     []string                 `json:"projectFilter"`
	RegistryErrors    int                      `json:"registryErrors"`
	RegistryErrorList []RegistryError          `json:"registryErrorDetails"`
	AdvisoryErrors    int                      `json:"advisoryErrors"`
	AdvisoryErrorList []RegistryError          `json:"advisoryErrorDetails"`
}

type RegistryError struct {
	Package string `json:"package"`
	Reason  string `json:"reason"`
}

// ProjectListing is a project as the picker shows it, available without
// analysis.
//
// MonorepoRoot is the path to the parent monorepo, empty for standalone
// projects. IsMonorepoRoot is true for the monorepo itself. The picker builds
// its tree from the two.
type ProjectListing struct {
	Name           string `json:"name"`
	Path           string `json:"path"`
	PackageManager string `json:"packageManager"`
	MonorepoRoot   string `json:"monorepoRoot,omitempty"`
	IsMonorepoRoot bool   `json:"isMonorepoRoot,omitempty"`
	Group          string `json:"group,omitempty"`
}

type Stats struct {
	TotalProjects int   `json:"totalProjects"`
	TotalDeps     int   `json:"totalDependencies"`
	UniqueDeps    int   `json:"uniqueDependencies"`
	CurrentCount  int   `json:"currentCount"`
	PatchCount    int   `json:"patchCount"`
	MinorCount    int   `json:"minorCount"`
	MajorCount    int   `json:"majorCount"`
	CriticalCount int   `json:"criticalCount"`
	ScanTimeMs    int64 `json:"scanTimeMs"`
}

type Project struct {
	Name            string `json:"name"`
	Path            string `json:"path"`
	PackageManager  string `json:"packageManager"`
	DependencyCount int    `json:"dependencyCount"`
	OutdatedCount   int    `json:"outdatedCount"`
}

type PackageSpread struct {
	RegistryName  string                     `json:"registryName,omitempty"`
	Checks        []analyzer.DependencyCheck `json:"checks,omitempty"`
	Name          string                     `json:"name"`
	LatestVersion string                     `json:"latestVersion"`
	ProjectCount  int                        `json:"projectCount"`
	IsInternal    bool                       `json:"isInternal"`
	IsCatalog     bool                       `json:"isCatalog,omitempty"`
	WorstSeverity string                     `json:"worstSeverity"`
	VersionSpread []VersionUsage             `json:"versionSpread"`
	// Advisories is the deduped list of CVE/GHSA advisories for this package.
	// Populated when any project's installed version is in the affected range.
	// Drives the shield icon + advisory list in the detail pane.
	Advisories []AdvisoryRef `json:"advisories,omitempty"`
	// Guidance is a small set of editorial, non-security notes: deprecated
	// packages, stable platform replacements, or common modern alternatives.
	// These are intentionally dismissible in the frontend.
	Guidance []DependencyGuidance `json:"guidance,omitempty"`
}

// AdvisoryRef is one advisory as the UI receives it.
type AdvisoryRef struct {
	ID       string `json:"id"`       // GHSA-... or CVE-...
	Summary  string `json:"summary"`  // one-line description
	Severity string `json:"severity"` // "LOW" | "MODERATE" | "HIGH" | "CRITICAL"
	URL      string `json:"url,omitempty"`
}

// DependencyGuidance is one dismissible editorial note as the UI receives it.
type DependencyGuidance struct {
	ID             string `json:"id"`
	Category       string `json:"category"`
	Title          string `json:"title"`
	Package        string `json:"package"`
	Suggested      string `json:"suggested"`
	Reason         string `json:"reason"`
	Confidence     string `json:"confidence"`
	Effort         string `json:"effort"`
	WhenToIgnore   string `json:"whenToIgnore"`
	Recommendation string `json:"recommendation"`
	ReviewedAt     string `json:"reviewedAt"`
}

type VersionUsage struct {
	Version  string   `json:"version"`
	Source   string   `json:"source"`
	Projects []string `json:"projects"`
	Severity string   `json:"severity"`
}

func NewSnapshot(result *groveapp.LoadResult, projectFilter []string, prefs *config.ReviewPreferences) *Snapshot {
	projects := make([]Project, 0, len(result.Scan.Projects))
	for _, project := range result.Scan.Projects {
		projects = append(projects, Project{
			Name:            project.Name,
			Path:            project.Path,
			PackageManager:  project.PackageManager.String(),
			DependencyCount: len(project.Dependencies),
			OutdatedCount:   project.TotalOutdated(),
		})
	}
	sort.Slice(projects, func(i, j int) bool {
		return projects[i].Name < projects[j].Name
	})

	available := make([]ProjectListing, 0, len(result.AllProjects))
	for _, project := range result.AllProjects {
		available = append(available, ProjectListing{
			Name:           project.Name,
			Path:           project.Path,
			PackageManager: project.PackageManager.String(),
			MonorepoRoot:   project.MonorepoRoot,
			IsMonorepoRoot: project.IsMonorepoRoot,
			Group:          project.GroupDir,
		})
	}
	sort.Slice(available, func(i, j int) bool {
		return available[i].Name < available[j].Name
	})

	packages := make([]PackageSpread, 0, len(result.Spreads))
	for _, spread := range result.Spreads {
		packages = append(packages, newPackageSpread(spread, result.AdvisoryData))
	}

	registryErrors := make([]RegistryError, 0, len(result.RegistryErrors))
	for packageName, err := range result.RegistryErrors {
		reason := "unknown registry error"
		if err != nil {
			reason = err.Error()
		}
		registryErrors = append(registryErrors, RegistryError{
			Package: packageName,
			Reason:  reason,
		})
	}
	sort.Slice(registryErrors, func(i, j int) bool {
		return registryErrors[i].Package < registryErrors[j].Package
	})

	// Packages held back on purpose are not failures. AdvisoryChecks lists them as
	// skipped, with the reason.
	advisoryErrors := make([]RegistryError, 0, len(result.AdvisoryErrors))
	for packageName, err := range result.AdvisoryErrors {
		reason := "unknown advisory error"
		if err != nil {
			reason = err.Error()
		}
		advisoryErrors = append(advisoryErrors, RegistryError{
			Package: packageName,
			Reason:  reason,
		})
	}
	sort.Slice(advisoryErrors, func(i, j int) bool {
		return advisoryErrors[i].Package < advisoryErrors[j].Package
	})

	filter := append([]string(nil), projectFilter...)
	if filter == nil {
		filter = []string{} // serialize as `[]`, not `null`
	}

	return &Snapshot{Graph: &GraphSummary{Coverage: result.Coverage}, Findings: securityFindings(result.Findings), Releases: result.Releases, AdvisoryChecks: result.AdvisoryChecks,
		RootDir: result.Scan.RootDir,
		Stats: Stats{
			TotalProjects: result.Stats.TotalProjects,
			TotalDeps:     result.Stats.TotalDeps,
			UniqueDeps:    result.Stats.UniqueDeps,
			CurrentCount:  result.Stats.CurrentCount,
			PatchCount:    result.Stats.PatchCount,
			MinorCount:    result.Stats.MinorCount,
			MajorCount:    result.Stats.MajorCount,
			CriticalCount: result.Stats.CriticalCount,
			ScanTimeMs:    result.Stats.ScanTimeMs,
		},
		Packages:          packages,
		Projects:          projects,
		AvailableProjects: available,
		Repositories:      newRepositories(result, prefs),
		StarredPackages:   starredPackages(prefs),
		ProjectFilter:     filter,
		RegistryErrors:    len(result.RegistryErrors),
		RegistryErrorList: registryErrors,
		AdvisoryErrors:    len(advisoryErrors),
		AdvisoryErrorList: advisoryErrors,
	}
}

func newPackageSpread(spread analyzer.PackageSpread, advisoryData map[string][]advisory.Advisory) PackageSpread {
	usages := make([]VersionUsage, 0, len(spread.VersionSpread))
	for _, usage := range spread.VersionSpread {
		projects := append([]string(nil), usage.Projects...)
		sort.Strings(projects)
		usages = append(usages, VersionUsage{
			Version:  usage.Version,
			Source:   string(usage.Source),
			Projects: projects,
			Severity: usage.Severity.String(),
		})
	}

	// Keep the advisories that affect an installed version. OSV lists every
	// advisory for the package, and can rate one differently in each version.
	known := advisoryData[cmp.Or(spread.RegistryName, spread.Name)]
	worst := map[string]AdvisoryRef{}
	for _, check := range spread.Checks {
		if len(check.Advisories) == 0 {
			continue
		}
		for _, a := range advisory.Affecting(known, check.Version) {
			if found, ok := worst[a.ID]; !ok || a.Severity.Rank() > advisory.Severity(found.Severity).Rank() {
				worst[a.ID] = AdvisoryRef{ID: a.ID, Summary: a.Summary, Severity: string(a.Severity), URL: a.URL}
			}
		}
	}
	advisories := slices.SortedFunc(maps.Values(worst), func(a, b AdvisoryRef) int {
		return cmp.Or(cmp.Compare(advisory.Severity(b.Severity).Rank(), advisory.Severity(a.Severity).Rank()), cmp.Compare(a.ID, b.ID))
	})

	return PackageSpread{
		Name:          spread.Name,
		RegistryName:  spread.RegistryName,
		Checks:        spread.Checks,
		LatestVersion: spread.LatestVersion,
		ProjectCount:  spread.ProjectCount,
		IsInternal:    spread.IsInternal,
		IsCatalog:     spread.IsCatalog,
		WorstSeverity: spread.WorstSeverity.String(),
		VersionSpread: usages,
		Advisories:    advisories,
		Guidance:      dependencyGuidance(spread.Guidance),
	}
}

func dependencyGuidance(notes []guidance.Note) []DependencyGuidance {
	if len(notes) == 0 {
		return nil
	}
	out := make([]DependencyGuidance, 0, len(notes))
	for _, note := range notes {
		out = append(out, DependencyGuidance{
			ID:             note.ID,
			Category:       note.Category,
			Title:          note.Title,
			Package:        note.Package,
			Suggested:      note.Suggested,
			Reason:         note.Reason,
			Confidence:     note.Confidence,
			Effort:         note.Effort,
			WhenToIgnore:   note.WhenToIgnore,
			Recommendation: note.Recommendation,
			ReviewedAt:     note.ReviewedAt,
		})
	}
	return out
}
