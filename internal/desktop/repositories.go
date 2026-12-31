package desktop

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"

	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/config"
	"github.com/howells/monogrove/internal/scanner"
	"github.com/howells/monogrove/internal/updater"
)

// Repository is one row of the overview: a Git checkout, or a project outside
// Git, with everything its projects have to update.
type Repository struct {
	Name  string             `json:"name"`
	Path  string             `json:"path"`
	Mark  config.ProjectMark `json:"mark,omitempty"`
	InGit bool               `json:"inGit"`
	// LastCommit is in Unix seconds, and left out when Git couldn't say.
	LastCommit int64 `json:"lastCommit,omitempty"`
	// WeeklyCommits counts the commits in each of the last 52 weeks, oldest first.
	WeeklyCommits []int    `json:"weeklyCommits,omitempty"`
	Projects      []string `json:"projects"`
	// Updates lists each package once, worst first.
	Updates []RepositoryUpdate `json:"updates"`
	// Skipped lists the updates left out because their version was skipped.
	Skipped []RepositoryUpdate `json:"skipped,omitempty"`
	// LatestUnknown counts the packages whose latest version couldn't be found.
	LatestUnknown int `json:"latestUnknown,omitempty"`
	// SecurityGaps says why security problems could be missing from Updates.
	SecurityGaps []string `json:"securityGaps,omitempty"`
}

// RepositoryUpdate is one package to update. A vulnerable package goes to the
// version with the fix, and any other to the latest.
type RepositoryUpdate struct {
	Package string `json:"package"`
	// Severity is an advisory's rating in capitals, or the size of the change.
	Severity string          `json:"severity"`
	Versions []VersionChange `json:"versions"`
	Projects []string        `json:"projects"`
	// Summary describes the worst advisory.
	Summary string `json:"summary,omitempty"`
	// InstalledBy names the package that brought this one in, if no project
	// lists it.
	InstalledBy string `json:"installedBy,omitempty"`
}

// VersionChange has no To when no fixed version is known.
type VersionChange struct {
	From string `json:"from"`
	To   string `json:"to,omitempty"`
}

func newRepositories(result *groveapp.LoadResult, prefs *config.ReviewPreferences) []Repository {
	projects := map[string]scanner.Project{}
	for _, project := range result.Scan.Projects {
		projects[project.Name] = project
	}
	vulnerable := vulnerableUpdates(result.Findings)
	gaps := map[string]string{}
	for _, gap := range scanner.Gaps(result.Coverage) {
		gaps[gap.Project] = gap.Reason
	}

	repositories := make([]Repository, 0, len(result.Checkouts))
	for _, checkout := range result.Checkouts {
		repository := Repository{
			Name: checkout.Name, Path: checkout.Path, Mark: prefs.ProjectMarks[checkout.Path],
			InGit: checkout.InGit, LastCommit: checkout.LastCommit, WeeklyCommits: checkout.WeeklyCommits, Projects: checkout.Projects,
		}
		updates, skipped := map[string]*RepositoryUpdate{}, map[string]*RepositoryUpdate{}
		for _, name := range checkout.Projects {
			for _, update := range vulnerable[name] {
				merge(updates, update)
			}
			if reason := gaps[name]; reason != "" && !slices.Contains(repository.SecurityGaps, reason) {
				repository.SecurityGaps = append(repository.SecurityGaps, reason)
			}
		}
		unknown := map[string]bool{}
		for _, name := range checkout.Projects {
			project := projects[name]
			for _, dep := range project.Dependencies {
				if dep.Drift == scanner.Unknown && !dep.Unpublished {
					unknown[dep.Name] = true
				}
				if dep.Drift <= scanner.Current {
					continue
				}
				if slices.ContainsFunc(vulnerable[name], func(u RepositoryUpdate) bool { return u.Package == dep.Name }) {
					continue // fixing it comes first
				}
				list := updates
				if prefs.ReleaseDeferrals[config.ReleaseKey(dep.RegistryPackageName(), dep.Latest, project.Path)] {
					list = skipped
				}
				merge(list, RepositoryUpdate{
					Package: dep.Name, Severity: dep.Drift.String(), Projects: []string{name},
					Versions: []VersionChange{{From: dep.Current, To: dep.Latest}},
				})
			}
		}
		repository.LatestUnknown = len(unknown)
		repository.Updates, repository.Skipped = worstFirst(updates), worstFirst(skipped)
		repositories = append(repositories, repository)
	}
	return repositories
}

func worstFirst(updates map[string]*RepositoryUpdate) []RepositoryUpdate {
	sorted := make([]RepositoryUpdate, 0, len(updates))
	for _, update := range updates {
		sorted = append(sorted, *update)
	}
	slices.SortFunc(sorted, func(a, b RepositoryUpdate) int {
		return cmp.Or(cmp.Compare(urgency(b.Severity), urgency(a.Severity)), cmp.Compare(a.Package, b.Package))
	})
	return sorted
}

// vulnerableUpdates lists what each project has to fix.
func vulnerableUpdates(findings []groveapp.Finding) map[string][]RepositoryUpdate {
	updates := map[string][]RepositoryUpdate{}
	for _, finding := range findings {
		shortest := map[string][]string{}
		for _, node := range finding.Instances {
			if known, seen := shortest[node.Project]; !seen || len(node.Path) < len(known) {
				shortest[node.Project] = node.Path
			}
		}
		for project, path := range shortest {
			update := RepositoryUpdate{
				Package: finding.Package, Severity: cmp.Or(finding.Severity, "UNRATED"), Projects: []string{project},
				Versions: []VersionChange{{From: finding.Version, To: nearestFix(finding)}},
			}
			if len(finding.Advisories) > 0 {
				update.Summary = finding.Advisories[0].Summary
			}
			if len(path) > 1 {
				update.InstalledBy = packageInStep(path[len(path)-2])
			}
			updates[project] = append(updates[project], update)
		}
	}
	return updates
}

// merge adds an update to the ones known, keeping the worst rating and what goes
// with it.
func merge(updates map[string]*RepositoryUpdate, next RepositoryUpdate) {
	known := updates[next.Package]
	if known == nil {
		updates[next.Package] = &next
		return
	}
	if urgency(next.Severity) > urgency(known.Severity) {
		known.Severity, known.Summary = next.Severity, next.Summary
	}
	if next.InstalledBy == "" {
		known.InstalledBy = "" // a project lists it, so it can be updated directly
	}
	for _, version := range next.Versions {
		if !slices.Contains(known.Versions, version) {
			known.Versions = append(known.Versions, version)
		}
	}
	for _, project := range next.Projects {
		if !slices.Contains(known.Projects, project) {
			known.Projects = append(known.Projects, project)
		}
	}
}

// StarPackage records whether a package is one to keep up to date everywhere.
func (s *Service) StarPackage(name string, starred bool) (err error) {
	defer func() { err = explained(err) }()
	if err := updater.ValidatePackageName(name); err != nil {
		return err
	}
	return config.UpdateReviewPreferences(func(p *config.ReviewPreferences) error {
		if starred {
			p.StarredPackages[name] = true
		} else {
			delete(p.StarredPackages, name)
		}
		return nil
	})
}

// MarkRepository stars or ignores a repository, and returns its name. An empty
// mark removes either. The repository is given by its folder, its name or the
// name of a project in it.
func (s *Service) MarkRepository(ctx context.Context, wanted string, mark config.ProjectMark) (name string, err error) {
	defer func() { err = explained(err) }()
	if mark != "" && mark != config.ProjectStarred && mark != config.ProjectIgnored {
		return "", fmt.Errorf("unknown project mark %q", mark)
	}
	var rootDir string // as scanned, with any symlink resolved
	var projects []scanner.Project
	if loaded := s.Loaded(); loaded != nil {
		rootDir, projects = loaded.Scan.RootDir, loaded.AllProjects
	} else {
		scan, err := scanner.New(s.RootDir()).ScanContext(ctx)
		if err != nil {
			return "", err
		}
		rootDir, projects = scan.RootDir, scan.Projects
	}
	found, err := findCheckout(groveapp.Checkouts(rootDir, projects), wanted)
	if err != nil {
		return "", err
	}
	return found.Name, config.UpdateReviewPreferences(func(p *config.ReviewPreferences) error {
		if mark == "" {
			delete(p.ProjectMarks, found.Path)
		} else {
			p.ProjectMarks[found.Path] = mark
		}
		return nil
	})
}

func findCheckout(checkouts []groveapp.Checkout, wanted string) (groveapp.Checkout, error) {
	for _, matches := range []func(groveapp.Checkout) bool{
		func(c groveapp.Checkout) bool { return c.Path == wanted },
		func(c groveapp.Checkout) bool { return c.Name == wanted },
		func(c groveapp.Checkout) bool { return slices.Contains(c.Projects, wanted) },
	} {
		found := []groveapp.Checkout{}
		for _, checkout := range checkouts {
			if matches(checkout) {
				found = append(found, checkout)
			}
		}
		switch len(found) {
		case 0:
			continue
		case 1:
			return found[0], nil
		}
		return groveapp.Checkout{}, fmt.Errorf("%q is the name of %s and %s; give the folder instead", wanted, found[0].Path, found[1].Path)
	}
	return groveapp.Checkout{}, fmt.Errorf("no project is called %q; run monogrove scan to list them", wanted)
}

// Repositories lists what each repository has to update, from the last load, and
// the starred packages.
func (s *Service) Repositories(ctx context.Context) ([]Repository, []string, error) {
	result, err := s.ensureLoaded(ctx)
	if err != nil {
		return nil, nil, err
	}
	prefs, err := config.LoadReviewPreferences()
	if err != nil {
		return nil, nil, err
	}
	if result.Checkouts == nil {
		groveapp.LoadCheckouts(ctx, result)
	}
	return newRepositories(result, prefs), starredPackages(prefs), nil
}

func starredPackages(prefs *config.ReviewPreferences) []string {
	return append([]string{}, slices.Sorted(maps.Keys(prefs.StarredPackages))...)
}
