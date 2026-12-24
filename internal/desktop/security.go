package desktop

import (
	"fmt"
	"sort"
	"strings"
	"time"

	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/scanner"
	"github.com/howells/monogrove/internal/updater"
	"golang.org/x/mod/semver"
)

// securityTargets prefers the smallest published stable version that clears
// every known advisory, within the installed compatibility line. An empty
// version means every affected one.
func securityTargets(result *groveapp.LoadResult, name, version string, projects []string) ([]UpdateTarget, error) {
	if err := updater.ValidatePackageName(name); err != nil {
		return nil, err
	}
	if len(projects) == 0 {
		return nil, fmt.Errorf("security fixes require explicit projects")
	}
	targets := []UpdateTarget{}
	catalogs := map[string]bool{}
	for _, p := range result.Scan.Projects {
		if !containsString(projects, p.Name) {
			continue
		}
		for _, d := range p.Dependencies {
			if d.Unpublished || (d.Name != name && d.RegistryPackageName() != name) || (version != "" && d.Current != version) {
				continue
			}
			real := d.RegistryPackageName()
			if d.Source != scanner.VersionSourceLockfile || d.AdvisoryCheck.Status != "checked" || d.AdvisoryCheck.Stale {
				return nil, fmt.Errorf("investigate %s: security check is incomplete or out of date in %s", name, p.Name)
			}
			info := result.RegistryData[real]
			if info == nil || result.RegistryErrors[real] != nil || time.Since(info.FetchedAt) > 24*time.Hour {
				return nil, fmt.Errorf("rescan to refresh registry data before planning a security fix")
			}
			affected := false
			for _, a := range result.AdvisoryData[real] {
				if a.Affects(d.Current) {
					affected = true
				}
			}
			if !affected {
				continue
			}
			versions := append([]string(nil), info.Versions...)
			sort.Slice(versions, func(i, j int) bool { return semver.Compare("v"+versions[i], "v"+versions[j]) < 0 })
			chosen := ""
			for _, v := range versions {
				constraint := d.Range
				if d.IsCatalog {
					constraint = d.CatalogRange
				}
				if !satisfiesRange(v, constraint) || !compatibleLine(d.Current, v) || semver.Compare("v"+v, "v"+d.Current) <= 0 {
					continue
				}
				safe := true
				for _, a := range result.AdvisoryData[real] {
					if a.Affects(v) {
						safe = false
						break
					}
				}
				if safe {
					chosen = v
					break
				}
			}
			if chosen == "" {
				reason := "no fixed version is listed in the registry"
				for _, v := range versions {
					if semver.Compare("v"+v, "v"+d.Current) <= 0 || semver.Prerelease("v"+v) != "" {
						continue
					}
					safe := true
					for _, a := range result.AdvisoryData[real] {
						if a.Affects(v) {
							safe = false
						}
					}
					if safe {
						reason = "available fixes require a breaking change"
						if compatibleLine(d.Current, v) {
							reason = "available fixes are outside the range in package.json"
							break
						}
					}
				}
				return nil, fmt.Errorf("investigate %s in %s: %s", name, p.Name, reason)
			}
			command, err := updater.BuildUpdateCommandForDependencySpec(p.PackageManager, d.Kind, d.Name, d.RegistryName, chosen)
			if err != nil {
				return nil, err
			}
			target := UpdateTarget{Package: d.Name, Project: p.Name, Path: p.Path, PackageManager: p.PackageManager.String(), Kind: d.Kind.String(), RegistryName: d.RegistryName, OldVersion: d.Current, NewVersion: chosen, Severity: "critical", Command: command.String(), SecurityPackage: real}
			if d.IsCatalog {
				c, ok := newCatalogTarget(p, scanner.Dependency{Name: d.Name, RegistryName: d.RegistryName, Latest: chosen, Kind: d.Kind, CatalogRange: d.CatalogRange, CatalogName: d.CatalogName, Severity: scanner.Critical}, info, StrategyLatest, map[string]struct{}{})
				if !ok {
					return nil, fmt.Errorf("could not prepare catalog security fix")
				}
				key := c.CatalogFile + "\x00" + c.CatalogName + "\x00" + c.Package
				if catalogs[key] {
					continue
				}
				catalogs[key] = true
				target = c
				target.SecurityPackage = real
			}
			targets = append(targets, target)
		}
	}

	return targets, nil
}
func compatibleLine(current, candidate string) bool {
	a, b := "v"+strings.TrimPrefix(current, "v"), "v"+strings.TrimPrefix(candidate, "v")
	if !semver.IsValid(a) || !semver.IsValid(b) || semver.Prerelease(b) != "" {
		return false
	}
	if semver.Major(a) != semver.Major(b) {
		return false
	}
	if semver.Major(a) == "v0" {
		return semver.MajorMinor(a) == semver.MajorMinor(b)
	}
	return true
}
