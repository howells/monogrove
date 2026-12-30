package desktop

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/howells/monogrove/internal/analyzer"
	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/config"
	"github.com/howells/monogrove/internal/guidance"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
	"github.com/howells/monogrove/internal/updater"
	"golang.org/x/mod/semver"
)

// promptUse is one place that has a package a prompt could cover.
type promptUse struct {
	// checkout is the project's folder, and name what it is called.
	checkout, name string
	// project is the workspace in it, as the scan calls it.
	project       string
	pkg, from, to string
	severity      string
	major         bool
	// place is the folder inside the project, or the catalog. The root has none.
	place   string
	catalog bool
	// alias is the package it really installs, when package.json renames one.
	alias string
	// parent is what brought it in, and installer the same if that is a package.
	parent, installer string
	advisories        []string
	// skipped marks a version the user chose to pass over.
	skipped bool
}

// promptFolders groups uses by project, with one line for each package and change.
func promptFolders(uses []promptUse, task PromptTask) []PromptFolder {
	folders := []PromptFolder{}
	index := map[string]int{}
	type line struct{ checkout, pkg, from, to, extra string }
	places := map[line][]string{}
	lines := []line{}
	first := map[line]promptUse{}
	for _, use := range uses {
		var extra []string
		if use.alias != "" {
			extra = append(extra, "an alias of "+use.alias)
		}
		if use.parent != "" {
			extra = append(extra, "installed by "+use.parent)
		}
		if task == PromptInvestigate { // an update only needs the version
			extra = append(extra, use.advisories...)
		}
		key := line{use.checkout, use.pkg, use.from, use.to, strings.Join(extra, ", ")}
		if _, seen := first[key]; !seen {
			first[key] = use
			lines = append(lines, key)
		}
		if !slices.Contains(places[key], use.place) {
			places[key] = append(places[key], use.place)
		}
	}
	for _, key := range lines {
		use := first[key]
		i, seen := index[key.checkout]
		if !seen {
			i = len(folders)
			index[key.checkout] = i
			folders = append(folders, PromptFolder{Name: use.name, Path: use.checkout, Folder: promptPath(use.checkout)})
		}
		note := key.extra
		if where := placesNote(places[key]); where != "" {
			note = strings.TrimSuffix(where+", "+note, ", ")
		}
		folders[i].Changes = append(folders[i].Changes, PromptChange{
			Package: key.pkg, From: key.from, To: key.to, Note: oneLine(note),
			severity: use.severity, major: use.major, installer: use.installer,
		})
	}
	for _, folder := range folders {
		slices.SortStableFunc(folder.Changes, func(a, b PromptChange) int {
			return cmp.Or(cmp.Compare(urgency(b.severity), urgency(a.severity)), cmp.Compare(a.Package, b.Package), semver.Compare("v"+a.From, "v"+b.From))
		})
	}
	slices.SortFunc(folders, func(a, b PromptFolder) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Path, b.Path)) })
	return folders
}

// placesNote says where in the project a package is, unless it is only the root.
func placesNote(places []string) string {
	places = slices.Sorted(slices.Values(places))
	if places[0] == "" {
		if len(places) == 1 {
			return ""
		}
		places[0] = "the root"
	}
	return "in " + strings.Join(places, ", ")
}

// promptUses lists what the task could cover. An investigation also covers
// vulnerable packages with no fix, and up-to-date ones there is guidance on.
func promptUses(result *groveapp.LoadResult, prefs *config.ReviewPreferences, task PromptTask, strategy UpdateStrategy) []promptUse {
	checkouts := result.Checkouts
	if checkouts == nil {
		checkouts = groveapp.Checkouts(result.Scan.RootDir, result.Scan.Projects)
	}
	owners := map[string]groveapp.Checkout{}
	for _, checkout := range checkouts {
		for _, project := range checkout.Projects {
			owners[project] = checkout
		}
	}
	switch strategy {
	case StrategySecurity:
		return securityUses(result.Findings, owners, task)
	case StrategySuggested:
		// Fixes what is vulnerable and takes everything else to its latest version.
		type use struct{ pkg, project string }
		vulnerable := map[use]bool{}
		for _, finding := range result.Findings {
			for _, node := range finding.Instances {
				vulnerable[use{finding.Package, node.Project}] = true
			}
		}
		rest := versionUses(result, prefs, owners, task, StrategyLatest)
		// A catalog entry can only go to one version, whichever project needs the fix.
		type entry struct{ pkg, checkout, place string }
		fixed := map[entry]bool{}
		for _, u := range rest {
			if u.catalog && vulnerable[use{u.pkg, u.project}] {
				fixed[entry{u.pkg, u.checkout, u.place}] = true
			}
		}
		rest = slices.DeleteFunc(rest, func(u promptUse) bool {
			return vulnerable[use{u.pkg, u.project}] || fixed[entry{u.pkg, u.checkout, u.place}]
		})
		return append(securityUses(result.Findings, owners, task), rest...)
	}
	return versionUses(result, prefs, owners, task, strategy)
}

func versionUses(result *groveapp.LoadResult, prefs *config.ReviewPreferences, owners map[string]groveapp.Checkout, task PromptTask, strategy UpdateStrategy) []promptUse {
	guided := map[string][]guidance.Note{}
	if task == PromptInvestigate {
		guided = guidedPackages(result)
	}
	uses := []promptUse{}
	for _, project := range result.Scan.Projects {
		owner := owners[project.Name]
		for _, dep := range project.Dependencies {
			outdated := dep.Severity > scanner.Current
			if (!outdated && guided[dep.Name] == nil) || dep.Unpublished || updater.ValidatePackageName(dep.Name) != nil {
				continue
			}
			to := ""
			if outdated {
				to = promptVersion(dep, result.RegistryData[dep.RegistryPackageName()], strategy)
			}
			if to == "" && guided[dep.Name] == nil {
				continue
			}
			use := promptUse{
				checkout: owner.Path, name: owner.Name, project: project.Name,
				pkg: dep.Name, from: knownVersion(dep.Current), to: to,
				severity: scanner.Current.String(), place: placeIn(owner.Path, project.Path),
				skipped: to != "" && prefs.ReleaseDeferrals[config.ReleaseKey(dep.RegistryPackageName(), to, project.Path)],
			}
			if dep.RegistryName != "" && dep.RegistryName != dep.Name && updater.ValidatePackageName(dep.RegistryName) == nil {
				use.alias = dep.RegistryName
			}
			if dep.IsCatalog {
				use.catalog, use.place = true, "the pnpm catalog"
				if dep.CatalogName != "" {
					use.place += fmt.Sprintf(" %q", dep.CatalogName)
				}
				if root := placeIn(owner.Path, catalogRootFor(project)); root != "" {
					use.place += " of " + root
				}
			}
			if to != "" {
				drift := analyzer.ClassifySeverity(dep.Current, to)
				use.severity, use.major = drift.String(), drift == scanner.Major
			}
			uses = append(uses, use)
		}
	}
	return uses
}

func securityUses(findings []groveapp.Finding, owners map[string]groveapp.Checkout, task PromptTask) []promptUse {
	uses := []promptUse{}
	for _, finding := range findings {
		to := nearestFix(finding)
		if (to == "" && task == PromptUpdate) || updater.ValidatePackageName(finding.Package) != nil {
			continue
		}
		var ids []string
		for _, known := range finding.Advisories {
			if id := oneLine(known.ID); id != "" && !strings.ContainsAny(id, " ,()") {
				ids = append(ids, id)
			}
		}
		// Each project's shortest route says which package to update.
		shortest := map[string]scanner.ResolvedNode{}
		order := []string{}
		for _, node := range finding.Instances {
			known, seen := shortest[node.ProjectPath]
			if !seen {
				order = append(order, node.ProjectPath)
			}
			if !seen || len(node.Path) < len(known.Path) {
				shortest[node.ProjectPath] = node
			}
		}
		for _, path := range order {
			node := shortest[path]
			owner := owners[node.Project]
			use := promptUse{
				checkout: owner.Path, name: owner.Name, project: node.Project,
				pkg: finding.Package, from: knownVersion(finding.Version), to: to,
				severity: cmp.Or(finding.Severity, "UNRATED"), place: placeIn(owner.Path, path), advisories: ids,
				major: to != "" && analyzer.ClassifySeverity(finding.Version, to) == scanner.Major,
			}
			if len(node.Path) > 1 {
				step := node.Path[len(node.Path)-2]
				use.parent = packageInStep(step)
				if !strings.HasPrefix(step, "workspace:") && updater.ValidatePackageName(use.parent) == nil {
					use.installer = use.parent
				}
			}
			uses = append(uses, use)
		}
	}
	return uses
}

// placeIn is a folder's path inside a project, or nothing for the project itself.
func placeIn(checkout, folder string) string {
	relative, err := filepath.Rel(checkout, folder)
	if err != nil || relative == "." {
		return ""
	}
	return oneLine(filepath.ToSlash(relative))
}

// knownVersion leaves out a range, which is all there is without a lockfile.
func knownVersion(version string) string {
	if !isVersion(version) {
		return ""
	}
	return version
}

// nearestFix prefers a fix that shouldn't break anything.
func nearestFix(finding groveapp.Finding) string {
	for _, version := range finding.FixedIn {
		if compatibleLine(finding.Version, version) {
			return version
		}
	}
	for _, version := range finding.FixedIn {
		if isVersion(version) {
			return version
		}
	}
	return ""
}

// packageInStep returns the name in a step of a dependency path: "name@version",
// or "workspace:folder" for a package in the same monorepo.
func packageInStep(step string) string {
	step = strings.TrimPrefix(step, "workspace:")
	if at := strings.LastIndex(step, "@"); at > 0 {
		return step[:at]
	}
	return step
}

func guidedPackages(result *groveapp.LoadResult) map[string][]guidance.Note {
	notes := map[string][]guidance.Note{}
	for _, spread := range result.Spreads {
		if len(spread.Guidance) > 0 {
			notes[spread.Name] = spread.Guidance
		}
	}
	return notes
}

// promptVersion returns the version a dry run would lead to, or nothing.
func promptVersion(dep scanner.Dependency, info *registry.PackageInfo, strategy UpdateStrategy) string {
	version := ""
	if strategy == StrategyCurrentRange {
		wanted := dep.Range
		if dep.IsCatalog {
			wanted = dep.CatalogRange
		}
		version = newestInRange(wanted, dep.Current, info)
	} else {
		version = resolveTargetVersion(dep, info, strategy)
	}
	// Registries can name a version anything, so only a real one is repeated.
	if !isVersion(version) {
		return ""
	}
	return version
}

func isVersion(version string) bool { return semver.IsValid("v" + version) }

// promptPath writes ~ for the home folder, which also keeps the user's account
// name out of what they paste.
func promptPath(path string) string { return oneLine(HomePath(path)) }

// oneLine keeps a name from starting a new line, and so a new instruction.
func oneLine(text string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsGraphic(r) {
			return r
		}
		return ' '
	}, text))
}
