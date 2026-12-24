package app

import (
	"sort"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/howells/monogrove/internal/advisory"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
)

// Finding is one installed package version with known security problems. It
// keeps security separate from ordinary version drift.
type Finding struct {
	Package    string
	Version    string
	Severity   string              // of the worst advisory
	Advisories []advisory.Advisory // worst first
	FixedIn    []string            // later versions that no known advisory affects
	Instances  []scanner.ResolvedNode
	Check      scanner.Check
}

func BuildFindings(graph scanner.DependencyGraph, data map[string][]advisory.Advisory, checks map[string]scanner.Check, packages map[string]*registry.PackageInfo) []Finding {
	findings := []Finding{}
	index := map[string]int{}
	for _, node := range graph.Nodes {
		if checks[node.Name].Status == "skipped" {
			continue
		}
		key := node.Name + "@" + node.Version
		i, seen := index[key]
		if !seen {
			i = -1
			if affecting := advisoriesAffecting(data[node.Name], node.Version); len(affecting) > 0 {
				i = len(findings)
				findings = append(findings, Finding{
					Package:    node.Name,
					Version:    node.Version,
					Severity:   string(affecting[0].Severity),
					Advisories: affecting,
					FixedIn:    versionsClearing(data[node.Name], packages[node.Name], node.Version),
					Check:      checks[node.Name],
				})
			}
			index[key] = i
		}
		if i >= 0 {
			findings[i].Instances = append(findings[i].Instances, node)
		}
	}
	sort.Slice(findings, func(i, j int) bool {
		a, b := findings[i], findings[j]
		if rankA, rankB := a.Advisories[0].Severity.Rank(), b.Advisories[0].Severity.Rank(); rankA != rankB {
			return rankA > rankB
		}
		return a.Package+a.Version < b.Package+b.Version
	})
	return findings
}

func advisoriesAffecting(advisories []advisory.Advisory, version string) []advisory.Advisory {
	affecting := []advisory.Advisory{}
	for _, adv := range advisories {
		if adv.Affects(version) {
			affecting = append(affecting, adv)
		}
	}
	sort.SliceStable(affecting, func(i, j int) bool {
		return affecting[i].Severity.Rank() > affecting[j].Severity.Rank()
	})
	return affecting
}

// versionsClearing lists the later stable versions, in order, that leave a
// package with no known problem. A fix for one advisory can have another, so
// each is followed to the fix for that. When the advisories name no usable fix,
// the first clean release of each major version is.
func versionsClearing(known []advisory.Advisory, published *registry.PackageInfo, installed string) []string {
	clearing := []string{}
	seen := map[string]bool{}
	var follow func(version string)
	follow = func(version string) {
		for _, adv := range advisoriesAffecting(known, version) {
			for _, fixed := range adv.FixedIn {
				if seen[fixed] {
					continue
				}
				seen[fixed] = true
				if len(advisoriesAffecting(known, fixed)) > 0 {
					follow(fixed)
				} else if laterStable(fixed, installed) {
					clearing = append(clearing, fixed)
				}
			}
		}
	}
	follow(installed)
	if len(clearing) == 0 && published != nil {
		majors := map[string]bool{}
		for _, version := range published.Versions { // in order
			major := semver.Major("v" + version)
			if !majors[major] && laterStable(version, installed) && len(advisoriesAffecting(known, version)) == 0 {
				majors[major] = true
				clearing = append(clearing, version)
			}
		}
	}
	sort.Slice(clearing, func(i, j int) bool { return semver.Compare("v"+clearing[i], "v"+clearing[j]) < 0 })
	return clearing
}

func laterStable(version, installed string) bool {
	return semver.Prerelease("v"+version) == "" && semver.Compare("v"+version, "v"+installed) > 0
}

// NotableRelease finds explicit statements by the publisher. A match makes the
// release worth reviewing; it doesn't mean the change affects local code.
func NotableRelease(excerpt string) bool {
	text := strings.ToLower(excerpt)
	for _, statement := range []string{"performance", "faster", "security", "vulnerability", "cve-", "ghsa-", "breaking change", "deprecat", "end of support", "drop support", "compatibility", "experimental"} {
		if strings.Contains(text, statement) {
			return true
		}
	}
	return false
}
