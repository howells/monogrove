package desktop

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/scanner"
	"github.com/howells/monogrove/internal/updater"
	"golang.org/x/mod/semver"
)

// refreshCommand updates a package in the lockfile at root, within the ranges that
// ask for it.
func refreshCommand(ctx context.Context, pm, name, root string) (updater.Command, error) {
	if err := updater.ValidatePackageName(name); err != nil {
		return updater.Command{}, err
	}
	switch pm {
	case "npm":
		return updater.Command{Name: "npm", Args: []string{"update", name}}, nil
	case "pnpm":
		args := []string{"update", name, "--depth", "100", "--no-save"}
		members, err := scanner.NewWorkspaces().Members(ctx, root, scanner.PNPM)
		if err != nil {
			return updater.Command{}, refuseUnreadable(err)
		}
		if len(members) > 0 {
			// Outside a workspace, this would update every project in the folders below.
			args = append([]string{"--recursive"}, args...)
		}
		return updater.Command{Name: "pnpm", Args: args}, nil
	}
	return updater.Command{}, errors.New("transitive packages can only be updated with npm or pnpm")
}
func (s *Service) transitiveSecurityTargets(ctx context.Context, result *groveapp.LoadResult, name, version string, projects []string) ([]UpdateTarget, error) {
	_, reg, _, _ := s.loadState()
	targets := []UpdateTarget{}
	seen := map[string]bool{}
	for _, finding := range result.Findings {
		if finding.Package != name || (version != "" && finding.Version != version) {
			continue
		}
		if finding.Check.Status != "checked" || finding.Check.Stale {
			return nil, fmt.Errorf("rescan to refresh security checks before planning a transitive fix")
		}
		for _, node := range finding.Instances {
			if !slices.Contains(projects, node.Project) || node.Direct {
				continue
			}
			for _, coverage := range result.Coverage {
				if coverage.Project == node.Project && coverage.Status != "checked" {
					return nil, fmt.Errorf("investigate %s: lockfile could not be read in full", name)
				}
			}
			if len(node.Path) < 2 {
				return nil, fmt.Errorf("investigate %s: could not identify the parent package", name)
			}
			parent := node.Path[len(node.Path)-2]
			separator := strings.LastIndex(parent, "@")
			if separator < 1 {
				return nil, fmt.Errorf("investigate %s: could not identify the parent package", name)
			}
			parentName, parentVersion := parent[:separator], parent[separator+1:]
			constraints, err := reg.DependencyConstraints(ctx, parentName, parentVersion)
			if err != nil {
				return nil, fmt.Errorf("investigate %s: could not read the parent package's dependencies: %w", name, err)
			}
			compatible := false
			for _, a := range result.AdvisoryData[name] {
				for _, fixed := range a.FixedIn {
					if !satisfiesRange(fixed, constraints[name]) {
						continue
					}
					safe := true
					for _, other := range result.AdvisoryData[name] {
						if other.Affects(fixed) {
							safe = false
						}
					}
					if safe {
						compatible = true
					}
				}
			}
			if !compatible {
				target, err := s.compatibleParentTarget(ctx, result, node, name, parentName, parentVersion)
				if err != nil {
					return nil, err
				}
				key := target.Path + "|" + target.Package + "|" + target.NewVersion
				if !seen[key] {
					targets = append(targets, target)
					seen[key] = true
				}
				continue
			}
			root := filepath.Dir(node.Lockfile)
			if seen[root] {
				continue
			}
			seen[root] = true
			pm := map[string]string{"package-lock.json": "npm", "pnpm-lock.yaml": "pnpm"}[filepath.Base(node.Lockfile)]
			// A refresh may touch every consumer of this lockfile. The shared impact
			// is attached to the reviewed plan before it can be confirmed.
			cmd, err := refreshCommand(ctx, pm, name, root)
			if err != nil {
				return nil, fmt.Errorf("investigate %s in %s: %w", name, node.Project, err)
			}
			targets = append(targets, UpdateTarget{Package: name, Project: node.Project, Path: root, PackageManager: pm, Kind: "transitive", OldVersion: finding.Version, NewVersion: "compatible refresh", Severity: finding.Severity, Command: cmd.String(), LockRefresh: true, SecurityPackage: name})
		}
	}
	return targets, nil
}

func (s *Service) compatibleParentTarget(ctx context.Context, result *groveapp.LoadResult, node scanner.ResolvedNode, securityName, parentName, parentVersion string) (UpdateTarget, error) {
	unavailable := func(reason string) (UpdateTarget, error) {
		return UpdateTarget{}, fmt.Errorf("investigate %s: %s", securityName, reason)
	}
	if len(node.Path) != 2 {
		return unavailable("the immediate parent is also transitive; a deeper compatibility analysis is required")
	}
	_, reg, _, _ := s.loadState()
	for _, project := range result.Scan.Projects {
		if project.Name != node.Project {
			continue
		}
		// Updating package.json leaves copies of the parent that other packages
		// pull in where they are.
		for _, other := range scanner.ResolvedGraph([]scanner.Project{project}).Nodes {
			if other.Name == parentName && other.Version == parentVersion && !other.Direct {
				return unavailable("the immediate parent is also transitive; a deeper compatibility analysis is required")
			}
		}
		for _, dep := range project.Dependencies {
			if dep.RegistryPackageName() != parentName || dep.Current != parentVersion {
				continue
			}
			if dep.AdvisoryCheck.Status != "checked" || dep.AdvisoryCheck.Stale {
				return unavailable("the parent package's security check is incomplete")
			}
			info := result.RegistryData[parentName]
			if info == nil || result.RegistryErrors[parentName] != nil || time.Since(info.FetchedAt) > 24*time.Hour {
				return unavailable("the parent package's registry data is incomplete or out of date")
			}
			versions := append([]string(nil), info.Versions...)
			sort.Slice(versions, func(i, j int) bool { return semver.Compare("v"+versions[i], "v"+versions[j]) < 0 })
			constraint := dep.Range
			if dep.IsCatalog {
				constraint = dep.CatalogRange
			}
			attempts := 0
			for _, candidate := range versions {
				if !compatibleLine(dep.Current, candidate) || !satisfiesRange(candidate, constraint) || semver.Compare("v"+candidate, "v"+dep.Current) <= 0 {
					continue
				}
				safe := true
				for _, a := range result.AdvisoryData[parentName] {
					if a.Affects(candidate) {
						safe = false
					}
				}
				if !safe {
					continue
				}
				attempts++
				if attempts > 16 {
					return unavailable("too many parent versions to check automatically; investigate manually")
				}
				deps, err := reg.DependencyConstraints(ctx, parentName, candidate)
				if err != nil {
					return unavailable("could not read the parent package's dependencies")
				}
				// An install may keep the old child if the new parent still permits it.
				if satisfiesRange(node.Version, deps[securityName]) {
					continue
				}
				fixed := false
				for _, a := range result.AdvisoryData[securityName] {
					for _, v := range a.FixedIn {
						if !satisfiesRange(v, deps[securityName]) {
							continue
						}
						clearsAll := true
						for _, other := range result.AdvisoryData[securityName] {
							if other.Affects(v) {
								clearsAll = false
							}
						}
						if clearsAll {
							fixed = true
						}
					}
				}
				if !fixed {
					continue
				}
				cmd, err := updater.BuildUpdateCommand(project.PackageManager, dep.Kind, dep.Name, dep.RegistryName, candidate)
				if err != nil {
					return UpdateTarget{}, err
				}
				target := UpdateTarget{Package: dep.Name, Project: project.Name, Path: project.Path, PackageManager: project.PackageManager.String(), Kind: dep.Kind.String(), RegistryName: dep.RegistryName, OldVersion: dep.Current, NewVersion: candidate, Severity: "critical", Command: cmd.String(), SecurityPackage: securityName}
				if dep.IsCatalog {
					shadow := dep
					shadow.Latest = candidate
					catalog, ok := newCatalogTarget(project, shadow, info, StrategyLatest, map[string]struct{}{})
					if !ok {
						return unavailable("parent catalog cannot be planned")
					}
					target = catalog
					target.SecurityPackage = securityName
				}
				return target, nil
			}
		}
	}
	return unavailable("no compatible parent update fixes this; a breaking change or range update may be needed")
}
