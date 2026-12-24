package desktop

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sort"

	"github.com/howells/monogrove/internal/cache"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
)

type ObservedDependency struct {
	Project        string   `json:"project"`
	Version        string   `json:"version"`
	AdvisoryStatus string   `json:"advisoryStatus"`
	Remaining      []string `json:"remainingAdvisories,omitempty"`
}

func recordChanges(target *UpdateTarget, baseline map[string]string) {
	for file, before := range baseline {
		if after, err := dependencyHash(file); err == nil && after != before {
			target.ChangedFiles = append(target.ChangedFiles, file)
			baseline[file] = after
		}
	}
	sort.Strings(target.ChangedFiles)
	if len(target.ChangedFiles) > 0 {
		target.MutationApplied = true
	}
}
func (s *Service) observeRun(ctx context.Context, run *UpdateRun) {
	run.Verification = "Dependencies were updated, but no tests or builds were run."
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
	reg.UseRegistries(registry.PackageRegistries(scan.Projects, graph.Nodes))
	for _, target := range run.Projects {
		if target.SecurityPackage != "" && !seen[target.SecurityPackage] && reg.AdvisoryLookupSkipReason(target.SecurityPackage) == nil {
			names = append(names, target.SecurityPackage)
			seen[target.SecurityPackage] = true
		}
		name := target.RegistryName
		if name == "" {
			name = target.Package
		}
		if !seen[name] && reg.AdvisoryLookupSkipReason(name) == nil {
			names = append(names, name)
			seen[name] = true
		}
	}
	checks, _ := adv.FetchMany(cache.Force(ctx), names, nil)
	run.Updated = 0
	for i := range run.Projects {
		target := &run.Projects[i]
		commandSucceeded := target.Success
		name := target.RegistryName
		if name == "" {
			name = target.Package
		}
		if target.LockRefresh {
			for _, node := range graph.Nodes {
				if node.Name != name || filepath.Dir(node.Lockfile) != target.Path {
					continue
				}
				observed := ObservedDependency{Project: node.Project, Version: node.Version, AdvisoryStatus: "unavailable"}
				if checks != nil && checks.Errors[name] == nil {
					if list, ok := checks.Advisories[name]; ok {
						observed.AdvisoryStatus = "checked"
						for _, a := range list {
							if a.Affects(node.Version) {
								observed.Remaining = append(observed.Remaining, a.ID)
							}
						}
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
				if d.Source != scanner.VersionSourceLockfile {
					continue
				}
				observed := ObservedDependency{Project: p.Name, Version: d.Current, AdvisoryStatus: "unavailable"}
				if reg.AdvisoryLookupSkipReason(name) != nil {
					observed.AdvisoryStatus = "skipped"
				} else if checks != nil && checks.Errors[name] == nil {
					if list, ok := checks.Advisories[name]; ok {
						observed.AdvisoryStatus = "checked"
						for _, a := range list {
							if a.Affects(d.Current) {
								observed.Remaining = append(observed.Remaining, a.ID)
							}
						}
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
				if containsString(target.Consumers, coverage.Project) && coverage.Status != "checked" {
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
			if !target.LockRefresh && !satisfiesRange(observed.Version, target.NewVersion) {
				target.Success = false
				target.Error += fmt.Sprintf(" Requested %s, but %s is installed in %s.", target.NewVersion, observed.Version, observed.Project)
			}
		}
		if target.SecurityPackage != "" {
			securityName := target.SecurityPackage
			verified := checks != nil && checks.Errors[securityName] == nil && reg.AdvisoryLookupSkipReason(securityName) == nil
			if verified {
				_, verified = checks.Advisories[securityName]
			}
			for _, coverage := range graph.Coverage {
				if containsString(target.Consumers, coverage.Project) && coverage.Status != "checked" {
					verified = false
				}
			}
			for _, node := range graph.Nodes {
				if node.Name != securityName || !containsString(target.Consumers, node.Project) || slices.Contains(target.OtherVersions, node.Version) {
					continue
				}
				observation := ObservedDependency{Project: node.Project, Version: node.Version, AdvisoryStatus: "unavailable"}
				if checks != nil {
					if checks.Errors[securityName] == nil {
						if advisories, ok := checks.Advisories[securityName]; ok {
							observation.AdvisoryStatus = "checked"
							for _, a := range advisories {
								if a.Affects(node.Version) {
									observation.Remaining = append(observation.Remaining, a.ID)
								}
							}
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
		if target.Success {
			run.Updated++
		}
	}
}
