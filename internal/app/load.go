// Package app wires Monogrove's scanner, registry, and analyzer packages together.
package app

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/howells/monogrove/internal/advisory"
	"github.com/howells/monogrove/internal/analyzer"
	"github.com/howells/monogrove/internal/config"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
)

// LoadResult is the analyzed data needed by both the CLI and TUI.
//
// AllProjects holds every project found under the workspace root, even when
// a filter narrowed the analyzed subset. This lets the GUI populate its
// project picker without doing a second scan.
//
// AdvisoryData maps each queried package name to the list of GHSA/CVE
// advisories affecting it. An empty slice means the lookup succeeded with no
// known vulnerabilities. AdvisoryErrors records failed OSV requests;
// AdvisorySkips records package names deliberately withheld for registry
// privacy. Keeping those cases separate prevents a safety decision from being
// presented as a network failure.
type LoadResult struct {
	Releases       []registry.Release
	Coverage       []scanner.GraphCoverage
	Findings       []Finding
	AdvisoryChecks map[string]scanner.Check
	Scan           *scanner.ScanResult
	AllProjects    []scanner.Project
	RegistryData   map[string]*registry.PackageInfo
	RegistryErrors map[string]error
	AdvisoryData   map[string][]advisory.Advisory
	AdvisoryErrors map[string]error
	AdvisorySkips  map[string]error
	Stats          analyzer.OverallStats
	Spreads        []analyzer.PackageSpread
}

// Load scans projects, optionally filters to a project subset, fetches
// registry metadata for the surviving deps, and analyzes dependency drift.
//
// projectFilter is the list of project names to include. An empty / nil
// filter loads everything (default behavior).
//
// adv may be nil — in that case advisory fetching is skipped and severity
// is computed from version drift only. When provided, advisory fetches run
// concurrently with registry fetches and feed into the analyzer.
func Load(
	ctx context.Context,
	rootDir string,
	reg *registry.Client,
	adv *advisory.Client,
	projectFilter []string,
	progressFn func(done, total int),
) (*LoadResult, error) {
	s := scanner.New(rootDir)
	scanResult, err := s.ScanContext(ctx)
	if err != nil {
		return nil, err
	}

	// Snapshot the full project list before any filtering so the picker
	// always sees the complete workspace.
	allProjects := append([]scanner.Project(nil), scanResult.Projects...)

	if len(projectFilter) > 0 {
		allow := make(map[string]struct{}, len(projectFilter))
		for _, name := range projectFilter {
			allow[name] = struct{}{}
		}
		filtered := scanResult.Projects[:0]
		for _, project := range scanResult.Projects {
			if _, ok := allow[project.Name]; ok {
				filtered = append(filtered, project)
			}
		}
		scanResult.Projects = filtered
	}

	graph := scanner.ResolvedGraph(scanResult.Projects)
	reg.UseRegistries(registry.PackageRegistries(scanResult.Projects, graph.Nodes))
	pkgNames := PackageNames(scanResult)
	advisoryNames := pkgNames
	skippedAdvisories := map[string]error(nil)
	if adv != nil {
		advisoryNames, skippedAdvisories = AdvisoryPackageNames(scanResult, reg.AdvisoryLookupSkipReason)
	}

	if adv != nil {
		seen := map[string]bool{}
		for _, n := range advisoryNames {
			seen[n] = true
		}
		for _, node := range graph.Nodes {
			if seen[node.Name] {
				continue
			}
			if reason := reg.AdvisoryLookupSkipReason(node.Name); reason != nil {
				skippedAdvisories[node.Name] = reason
				continue
			}
			advisoryNames = append(advisoryNames, node.Name)
			seen[node.Name] = true
		}
	}

	// Fan out: registry + advisory fetches in parallel. Both target the
	// same package list. We surface registry progress to progressFn (since
	// it's the user-visible "fetching" indicator) and let advisory data
	// arrive silently in the background.
	var (
		fetchResult *registry.FetchManyResult
		advResult   *advisory.FetchManyResult
		regErr      error
		advErr      error
		wg          sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		fetchResult, regErr = reg.FetchMany(ctx, pkgNames, progressFn)
	}()
	if adv != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			advResult, advErr = adv.FetchMany(ctx, advisoryNames, nil)
		}()
	}
	wg.Wait()

	if fetchResult == nil {
		return nil, regErr
	}
	if regErr != nil {
		return nil, regErr
	}
	// advErr is non-fatal — if OSV is down, we still have version drift severity

	var advData map[string][]advisory.Advisory
	var advErrors map[string]error
	if advResult != nil {
		advData = advResult.Advisories
		advErrors = advResult.Errors
	}
	_ = advErr // recorded indirectly via advErrors per package

	analyzer.Analyze(scanResult, fetchResult.Packages, advData)
	now := time.Now().UTC()
	advisoryChecks := map[string]scanner.Check{}
	for _, name := range advisoryNames {
		check := scanner.Check{Status: "unavailable", Reason: "Security lookup unavailable", LastAttempt: now}
		if advResult != nil {
			if success, ok := advResult.CheckedAt[name]; ok {
				check = scanner.Check{Status: "checked", LastAttempt: now, LastSuccess: &success}
			}
			if err := advResult.Errors[name]; err != nil {
				check.Status = "failed"
				check.Reason = err.Error()
				check.Stale = check.LastSuccess != nil
			}
		}
		advisoryChecks[name] = check
	}
	for name, err := range skippedAdvisories {
		advisoryChecks[name] = scanner.Check{Status: "skipped", Reason: err.Error(), LastAttempt: now}
	}

	for i := range scanResult.Projects {
		for j := range scanResult.Projects[i].Dependencies {
			dep := &scanResult.Projects[i].Dependencies[j]
			if dep.Unpublished {
				dep.RegistryCheck = scanner.Check{Status: "unresolved", Reason: "Not from a package registry", LastAttempt: now}
				dep.AdvisoryCheck = dep.RegistryCheck
				continue
			}
			name := dep.RegistryPackageName()
			dep.RegistryCheck = scanner.Check{Status: "unresolved", Reason: "No registry result", LastAttempt: now}
			if info := fetchResult.Packages[name]; info != nil {
				checked := info.FetchedAt
				dep.RegistryCheck = scanner.Check{Status: "checked", LastAttempt: now, LastSuccess: &checked}
			}
			if err := fetchResult.Errors[name]; err != nil {
				dep.RegistryCheck.Status = "failed"
				dep.RegistryCheck.Reason = err.Error()
				dep.RegistryCheck.Stale = dep.RegistryCheck.LastSuccess != nil
				dep.Severity = scanner.Unknown
			}
			dep.AdvisoryCheck = scanner.Check{Status: "unresolved", Reason: "No supported lockfile gives the installed version", LastAttempt: now}
			if dep.Source == scanner.VersionSourceLockfile {
				dep.AdvisoryCheck = advisoryChecks[name]
			}

		}
	}
	releases := []registry.Release{}
	candidates := map[string]string{}
	majors := map[string]bool{}
	for _, p := range scanResult.Projects {
		for _, d := range p.Dependencies {
			if d.Drift > scanner.Current && d.Latest != "" {
				name := d.RegistryPackageName()
				candidates[name] = d.Latest
				majors[name] = majors[name] || d.Drift == scanner.Major
			}
		}
	}
	jobs := make(chan string)
	var releaseMu sync.Mutex
	var releaseWorkers sync.WaitGroup
	for range 4 {
		releaseWorkers.Add(1)
		go func() {
			defer releaseWorkers.Done()
			for name := range jobs {
				release := reg.ReleaseEvidence(ctx, name, candidates[name])
				release.ReviewCandidate = majors[name] || NotableRelease(release.Excerpt)
				releaseMu.Lock()
				releases = append(releases, release)
				releaseMu.Unlock()
			}
		}()
	}
	for name := range candidates {
		jobs <- name
	}
	close(jobs)
	releaseWorkers.Wait()
	sort.Slice(releases, func(i, j int) bool { return releases[i].Package < releases[j].Package })
	prefs, prefErr := config.LoadReviewPreferences()
	for i := range releases {
		r := &releases[i]
		for _, p := range scanResult.Projects {
			for _, d := range p.Dependencies {
				if d.RegistryPackageName() != r.Package || d.Drift <= scanner.Current {
					continue
				}
				r.Projects = append(r.Projects, p.Name)
				if prefErr == nil && prefs.ReleaseDeferrals[config.ReleaseKey(r.Package, r.Version, p.Path)] {
					r.DeferredProjects = append(r.DeferredProjects, p.Name)
				}
			}
		}
	}
	return &LoadResult{Releases: releases,
		Coverage: graph.Coverage, Findings: BuildFindings(graph, advData, advisoryChecks, fetchResult.Packages), AdvisoryChecks: advisoryChecks,
		Scan:           scanResult,
		AllProjects:    allProjects,
		RegistryData:   fetchResult.Packages,
		RegistryErrors: fetchResult.Errors,
		AdvisoryData:   advData,
		AdvisoryErrors: advErrors,
		AdvisorySkips:  skippedAdvisories,
		Stats:          analyzer.ComputeStats(scanResult),
		Spreads:        analyzer.BuildPackageSpreads(scanResult),
	}, nil
}

// PackageNames returns unique registry-backed package names from a scan result.
func PackageNames(scanResult *scanner.ScanResult) []string {
	uniquePkgs := make(map[string]bool)
	for _, project := range scanResult.Projects {
		for _, dep := range project.Dependencies {
			if !dep.Unpublished {
				uniquePkgs[dep.RegistryPackageName()] = true
			}
		}
	}

	names := make([]string, 0, len(uniquePkgs))
	for name := range uniquePkgs {
		names = append(names, name)
	}
	return names
}

// AdvisoryPackageNames returns the subset of registry-backed package names that
// are safe to send to a public advisory service, plus privacy-safe reasons for
// every skipped name. A nil eligibility function permits all package names.
func AdvisoryPackageNames(scanResult *scanner.ScanResult, skipReason func(string) error) ([]string, map[string]error) {
	names := PackageNames(scanResult)
	out := make([]string, 0, len(names))
	skipped := make(map[string]error)
	for _, name := range names {
		if skipReason == nil {
			out = append(out, name)
			continue
		}
		if reason := skipReason(name); reason != nil {
			skipped[name] = reason
			continue
		}
		out = append(out, name)
	}
	return out, skipped
}
