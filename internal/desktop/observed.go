package desktop

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/howells/monogrove/internal/advisory"
	"github.com/howells/monogrove/internal/cache"
	"github.com/howells/monogrove/internal/scanner"
	"golang.org/x/mod/semver"
	"gopkg.in/yaml.v3"
)

type ObservedDependency struct {
	Project        string   `json:"project"`
	Version        string   `json:"version"`
	AdvisoryStatus string   `json:"advisoryStatus"`
	Remaining      []string `json:"remainingAdvisories,omitempty"`
}

// versionBefore is what a project had installed when the plan was made, or
// nothing if it had no lockfile to say. A lockfile refresh is for one version.
func (t UpdateTarget) versionBefore(project string) string {
	if t.LockRefresh {
		return t.OldVersion
	}
	return t.Installed[project]
}

// recordChanges lists the files an update changed. What a package manager is
// expected to change becomes what the next update expects to find: the lockfile
// and the version of the package in the target's own package.json. Yarn also
// tidies the others in the workspace, and pnpm can add the version to a catalog.
// contents has each of those files as it was before. Any other change was not
// reviewed, so it stays unexpected and stops what it affects.
func recordChanges(target *UpdateTarget, contents map[string][]byte, baseline map[string]string, workspaces []string) {
	settings := filepath.Join(target.Workspace, "pnpm-workspace.yaml")
	catalogs, onlyAdds := []string(nil), false
	if after, err := os.ReadFile(settings); err == nil && !target.LockRefresh && target.CatalogFile == "" {
		catalogs, onlyAdds = catalogsWith(*target, contents[settings], after)
	}
	for file, before := range baseline {
		after, err := dependencyHash(file)
		if err != nil || after == before {
			continue
		}
		target.ChangedFiles = append(target.ChangedFiles, file)
		if file == settings && onlyAdds && scanner.InputHash(contents[file]) == before {
			baseline[file] = after
		}
		if workspaceOf(file, workspaces) != target.Workspace || !slices.Contains(managedFiles, filepath.Base(file)) {
			continue
		}
		if filepath.Base(file) == "package.json" {
			now, err := os.ReadFile(file)
			expected := UpdateTarget{} // nothing
			if filepath.Dir(file) == target.Path {
				expected = *target
			}
			if err != nil || scanner.InputHash(now) != after || scanner.InputHash(contents[file]) != before ||
				!onlyUpdates(expected, contents[file], now, catalogs) {
				continue
			}
		}
		baseline[file] = after
	}
	sort.Strings(target.ChangedFiles)
	target.ChangedFiles = slices.Compact(target.ChangedFiles)
	if len(target.ChangedFiles) > 0 {
		target.MutationApplied = true
	}
}

// catalogsWith returns a reference to each catalog in a pnpm-workspace.yaml that has
// the version the target asked for, and whether adding that is all that changed.
// pnpm does that when catalogMode or saveCatalogName is set.
func catalogsWith(target UpdateTarget, before, after []byte) (references []string, onlyAdds bool) {
	var was, is map[string]any
	if yaml.Unmarshal(before, &was) != nil || yaml.Unmarshal(after, &is) != nil {
		return nil, false
	}
	check := func(reference string, old, current any) {
		had, _ := old.(map[string]any)
		has, _ := current.(map[string]any)
		if wanted, ok := has[target.Package].(string); ok && isAskedFor(target, wanted) {
			references = append(references, reference)
			if _, known := had[target.Package]; !known {
				delete(has, target.Package)
			}
		}
	}
	check("catalog:", was["catalog"], is["catalog"])
	old, _ := was["catalogs"].(map[string]any)
	current, _ := is["catalogs"].(map[string]any)
	for name, catalog := range current {
		check("catalog:"+name, old[name], catalog)
	}
	empty := func(_ string, value any) bool {
		section, ok := value.(map[string]any)
		return value == nil || ok && len(section) == 0
	}
	for _, sections := range []map[string]any{old, current, was, is} {
		maps.DeleteFunc(sections, empty)
	}
	return references, reflect.DeepEqual(was, is)
}

// isAskedFor reports whether a range that a package manager wrote starts at a version
// that was asked for. npm and pnpm write their own range for the version they chose.
func isAskedFor(target UpdateTarget, wanted string) bool {
	if name := registryName(target); name != target.Package {
		var ok bool
		// Without the alias it would be another package.
		if wanted, ok = strings.CutPrefix(wanted, "npm:"+name+"@"); !ok {
			return false
		}
	}
	return wanted == target.NewVersion || isRequested(inclusiveOperator.ReplaceAllString(wanted, ""), target.NewVersion)
}

// onlyUpdates reports whether two versions of a package.json differ in nothing but
// the range of the target's package, and the new one is what was asked for or a
// reference to a catalog that has it.
func onlyUpdates(target UpdateTarget, before, after []byte, catalogs []string) bool {
	var was, is map[string]any
	if json.Unmarshal(before, &was) != nil || json.Unmarshal(after, &is) != nil {
		return false
	}
	had, has := false, false
	for _, section := range []string{"dependencies", "devDependencies", "optionalDependencies", "peerDependencies"} {
		old, _ := was[section].(map[string]any)
		current, _ := is[section].(map[string]any)
		if _, ok := old[target.Package]; ok {
			had = true
		}
		if wanted, ok := current[target.Package].(string); ok {
			has = true
			if wanted != old[target.Package] && !slices.Contains(catalogs, wanted) && !isAskedFor(target, wanted) {
				return false
			}
		}
		delete(old, target.Package)
		delete(current, target.Package)
	}
	for _, manifest := range []map[string]any{was, is} {
		tidy(manifest)
	}
	return had == has && reflect.DeepEqual(was, is)
}

// tidy makes the changes to a package.json that Yarn does. None of them changes what
// the package.json means. Moving a package can also leave a section empty, or add one.
func tidy(manifest map[string]any) {
	if manifest["private"] == false {
		delete(manifest, "private")
	}
	for _, name := range []string{"dependencies", "devDependencies", "optionalDependencies", "peerDependencies", "dependenciesMeta", "peerDependenciesMeta", "resolutions"} {
		if section, ok := manifest[name].(map[string]any); ok && len(section) == 0 {
			delete(manifest, name)
		}
	}
	name, _ := manifest["name"].(string)
	if commands, ok := manifest["bin"].(map[string]any); ok && len(commands) == 1 && commands[path.Base(name)] != nil {
		manifest["bin"] = commands[path.Base(name)]
	}
}

// managedFiles are the ones a package manager rewrites when it updates a package.
// pnpm-workspace.yaml isn't one: it has settings too, and Monogrove itself makes
// the only change to it that was reviewed.
var managedFiles = []string{
	"package.json", "package-lock.json", "npm-shrinkwrap.json", "pnpm-lock.yaml", "yarn.lock", "bun.lock", "bun.lockb",
}

// workspaceOf returns the innermost workspace that a file is in.
func workspaceOf(file string, workspaces []string) string {
	innermost := ""
	for _, workspace := range workspaces {
		if len(workspace) > len(innermost) && pathIsWithinRoot(workspace, file) {
			innermost = workspace
		}
	}
	return innermost
}

// registryName is the name the registry knows the target's package by.
func registryName(target UpdateTarget) string {
	return cmp.Or(target.RegistryName, target.Package)
}

// usesByVersion counts what uses each version of a package in the named projects.
// Several packages can share one copy, so counting copies would miss one that
// moved to an affected version already there.
func usesByVersion(nodes []scanner.ResolvedNode, name string, projects []string) map[string]int {
	counts := map[string]int{}
	for _, node := range nodes {
		if node.Name == name && slices.Contains(projects, node.Project) {
			counts[node.Version]++
		}
	}
	return counts
}

// isRequested reports whether an installed version is what a target asked for: an
// exact version, a range, or a tag such as latest, which can be any version. Ranges
// don't match prereleases, except the one a range starts with.
func isRequested(version, wanted string) bool {
	if isTag(wanted) {
		return semver.IsValid("v" + version)
	}
	return version == inclusiveOperator.ReplaceAllString(wanted, "") || satisfiesRange(version, wanted)
}

var inclusiveOperator = regexp.MustCompile(`^(\^|~|>?=)`)

func advisoryIDs(advisories []advisory.Advisory) []string {
	var ids []string
	for _, a := range advisories {
		ids = append(ids, a.ID)
	}
	return ids
}

// observeRun rereads the projects and looks up the new versions, because a
// package manager that exits cleanly has not always installed what was asked.
func (s *Service) observeRun(ctx context.Context, run *UpdateRun) {
	scan, err := scanner.New(s.RootDir()).ScanContext(ctx)
	if err != nil {
		for i := range run.Projects {
			t := &run.Projects[i]
			if t.Success {
				t.Success = false
				t.OutcomeUnknown = true
				t.Error = "Could not re-read installed dependency versions: " + err.Error()
			}
		}
		run.Updated = 0
		return
	}
	graph := scanner.ResolvedGraph(scan.Projects)
	names := []string{}
	seen := map[string]bool{}
	_, reg, adv, _ := s.loadState()
	reg.UseProjects(scan.Projects, graph.Nodes)
	// A failed update can remove the very lines that said a package was private.
	// Its name isn't sent then, because permission is for the registry in them.
	private := map[string]bool{}
	for _, target := range run.Projects {
		for _, name := range target.Private {
			private[name] = true
		}
	}
	mayCheck := func(name string) bool {
		return reg.AdvisoryLookupSkipReason(name) == nil && (!private[name] || reg.MayBePrivate(name))
	}
	for _, target := range run.Projects {
		if target.SecurityPackage != "" && !seen[target.SecurityPackage] && mayCheck(target.SecurityPackage) {
			names = append(names, target.SecurityPackage)
			seen[target.SecurityPackage] = true
		}
		name := registryName(target)
		if !seen[name] && mayCheck(name) {
			names = append(names, name)
			seen[name] = true
		}
	}
	checks, _ := adv.FetchMany(cache.Force(ctx), names, nil)
	run.Updated = 0
	for i := range run.Projects {
		target := &run.Projects[i]
		commandSucceeded := target.Success
		name := registryName(*target)
		if target.LockRefresh {
			for _, node := range graph.Nodes {
				if node.Name != name || filepath.Dir(node.Lockfile) != target.Path {
					continue
				}
				observed := ObservedDependency{Project: node.Project, Version: node.Version, AdvisoryStatus: "unavailable"}
				if checks != nil && checks.Errors[name] == nil {
					if list, ok := checks.Advisories[name]; ok {
						observed.AdvisoryStatus = "checked"
						observed.Remaining = advisoryIDs(advisory.Affecting(list, node.Version))
					}
				}
				target.Observed = append(target.Observed, observed)
			}
		}
		for _, p := range scan.Projects {
			if target.LockRefresh {
				continue
			}
			if p.Path != target.Path && target.CatalogFile == "" {
				continue
			}
			for _, d := range p.Dependencies {
				if d.Name != target.Package {
					continue
				}
				if target.CatalogFile != "" && (!d.IsCatalog || d.CatalogName != target.CatalogName || filepath.Join(catalogRootFor(p), "pnpm-workspace.yaml") != target.CatalogFile) {
					continue
				}
				// The same name can now stand for a different package.
				if d.Source != scanner.VersionSourceLockfile || d.RegistryPackageName() != name {
					continue
				}
				observed := ObservedDependency{Project: p.Name, Version: d.Current, AdvisoryStatus: "unavailable"}
				if !mayCheck(name) {
					observed.AdvisoryStatus = "skipped"
				} else if checks != nil && checks.Errors[name] == nil {
					if list, ok := checks.Advisories[name]; ok {
						observed.AdvisoryStatus = "checked"
						observed.Remaining = advisoryIDs(advisory.Affecting(list, d.Current))
					}
				}
				target.Observed = append(target.Observed, observed)
			}
		}
		covered := map[string]bool{}
		for _, o := range target.Observed {
			covered[o.Project] = true
		}
		incomplete := false
		for _, consumer := range target.Consumers {
			if !covered[consumer] {
				incomplete = true
			}
		}
		if target.LockRefresh {
			for _, coverage := range graph.Coverage {
				if slices.Contains(target.Consumers, coverage.Project) && coverage.Status != "checked" {
					incomplete = true
				}
			}
		}
		if incomplete {
			target.Success = false
			target.OutcomeUnknown = true
			target.Error += " Could not verify all affected projects after updating."
		}
		if len(target.Observed) == 0 {
			target.Success = false
			target.OutcomeUnknown = target.OutcomeUnknown || commandSucceeded || target.MutationApplied
			if commandSucceeded {
				target.Error = "Package manager finished, but installed versions could not be read from a supported lockfile."
			}
		}
		for _, observed := range target.Observed {
			if !target.LockRefresh && !isRequested(observed.Version, target.NewVersion) {
				target.Success = false
				target.Error += fmt.Sprintf(" Requested %s, but %s is installed in %s.", target.NewVersion, observed.Version, observed.Project)
			}
		}
		if target.SecurityPackage != "" {
			securityName := target.SecurityPackage
			verified := checks != nil && checks.Errors[securityName] == nil && mayCheck(securityName)
			if verified {
				_, verified = checks.Advisories[securityName]
			}
			for _, coverage := range graph.Coverage {
				if slices.Contains(target.Consumers, coverage.Project) && coverage.Status != "checked" {
					verified = false
				}
			}
			// A fix made by updating the package itself must leave that package there.
			for _, observed := range target.Observed {
				if securityName == name && !target.LockRefresh && !slices.ContainsFunc(graph.Nodes, func(node scanner.ResolvedNode) bool {
					return node.Project == observed.Project && node.Name == name && node.Version == observed.Version
				}) {
					verified = false
				}
			}
			uses := usesByVersion(graph.Nodes, securityName, target.Consumers)
			for _, node := range graph.Nodes {
				if node.Name != securityName || !slices.Contains(target.Consumers, node.Project) {
					continue
				}
				// Versions the fix was not for may stay, but nothing may move to them.
				if before, ok := target.OtherVersions[node.Version]; ok && uses[node.Version] <= before {
					continue
				}
				observation := ObservedDependency{Project: node.Project, Version: node.Version, AdvisoryStatus: "unavailable"}
				if checks != nil {
					if checks.Errors[securityName] == nil {
						if advisories, ok := checks.Advisories[securityName]; ok {
							observation.AdvisoryStatus = "checked"
							observation.Remaining = advisoryIDs(advisory.Affecting(advisories, node.Version))
						}
					}
				}
				if len(observation.Remaining) > 0 || observation.AdvisoryStatus != "checked" {
					verified = false
				}
				target.SecurityObserved = append(target.SecurityObserved, observation)
			}
			target.SecurityVerified = verified && commandSucceeded && target.Success
			if !verified {
				target.Success = false
				target.Error += " Security recheck could not confirm the fix; check the remaining findings."
			}
		}
		if !commandSucceeded {
			target.Success = false
		}
		if target.Success && !slices.ContainsFunc(target.Observed, func(o ObservedDependency) bool { return o.Version != target.versionBefore(o.Project) }) {
			target.Success = false
			target.Error = fmt.Sprintf("Nothing was updated: %s is still installed.", target.Observed[0].Version)
		}
		if target.Success {
			run.Updated++
		}
	}
	if run.Updated > 0 {
		run.Verification = "Dependencies were updated, but no tests or builds were run."
	}
}
