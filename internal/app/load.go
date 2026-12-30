// Package app wires Monogrove's scanner, registry, and analyzer packages together.
package app

import (
	"context"
	"slices"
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
// AdvisoryData maps each queried package name to its GHSA/CVE advisories. An
// empty slice means the lookup found none. AdvisoryErrors records failed OSV
// requests, and AdvisorySkips the names kept back because they may be private.
// They are separate so that a privacy skip is never shown as a network failure.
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
	Checkouts      []Checkout // filled in by LoadCheckouts
}

// Load scans projects, optionally filters to a project subset, fetches
// registry metadata for the surviving deps, and analyzes dependency drift.
//
// projectFilter lists the project names to include. Empty or nil includes all.
//
// adv may be nil, which skips advisories and leaves severity to version drift.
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

	// Any project can show that a package is private, even one that was filtered
	// out, so all of them say where packages come from.
	graph := scanner.ResolvedGraph(allProjects)
	reg.UseProjects(allProjects, graph.Nodes)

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
		scanResult.TotalDeps, scanResult.UniqueDeps = scanner.CountDependencies(filtered)
		graph.Nodes = slices.DeleteFunc(graph.Nodes, func(node scanner.ResolvedNode) bool {
			_, ok := allow[node.Project]
			return !ok
		})
		graph.Coverage = slices.DeleteFunc(graph.Coverage, func(coverage scanner.GraphCoverage) bool {
			_, ok := allow[coverage.Project]
			return !ok
		})
	} else {
		for _, skipped := range scanResult.Skipped {
			graph.Coverage = append(graph.Coverage, scanner.GraphCoverage{Project: skipped.Path, Status: "unreadable", Reason: skipped.Reason})
		}
	}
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

	// Fetch registry and advisory data at the same time. Only the registry
	// fetch reports progress.
	var (
		fetchResult *registry.FetchManyResult
		advResult   *advisory.FetchManyResult
		regErr      error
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
			// A failed lookup isn't fatal: severity still comes from version
			// drift. Each package's error is in the result.
			advResult, _ = adv.FetchMany(ctx, advisoryNames, nil)
		}()
	}
	wg.Wait()

	if fetchResult == nil {
		return nil, regErr
	}
	if regErr != nil {
		return nil, regErr
	}

	var advData map[string][]advisory.Advisory
	var advErrors map[string]error
	if advResult != nil {
		advData = advResult.Advisories
		advErrors = advResult.Errors
	}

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
				if dep.Severity != scanner.Critical { // an advisory still applies
					dep.Severity = scanner.Unknown
				}
			}
			dep.AdvisoryCheck = scanner.Check{Status: "unresolved", Reason: "No supported lockfile gives the installed version", LastAttempt: now}
			if dep.Source == scanner.VersionSourceLockfile {
				dep.AdvisoryCheck = advisoryChecks[name]
			}

		}
	}
	return &LoadResult{
		Coverage:       graph.Coverage,
		Findings:       BuildFindings(graph, advData, advisoryChecks, fetchResult.Packages),
		AdvisoryChecks: advisoryChecks,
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

// LoadReleases adds the release notes of every available update to result. It is
// separate from Load because it makes a request for each outdated package, and
// only reviews show the notes.
func LoadReleases(ctx context.Context, reg *registry.Client, result *LoadResult) {
	candidates := map[string]string{}
	majors := map[string]bool{}
	for _, p := range result.Scan.Projects {
		for _, d := range p.Dependencies {
			if d.Drift > scanner.Current && d.Latest != "" {
				name := d.RegistryPackageName()
				candidates[name] = d.Latest
				majors[name] = majors[name] || d.Drift == scanner.Major
			}
		}
	}
	releases := []registry.Release{}
	jobs := make(chan string)
	var mu sync.Mutex
	var workers sync.WaitGroup
	for range 4 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for name := range jobs {
				release := reg.ReleaseEvidence(ctx, name, candidates[name])
				release.ReviewCandidate = majors[name] || NotableRelease(release.Excerpt)
				mu.Lock()
				releases = append(releases, release)
				mu.Unlock()
			}
		}()
	}
send:
	for name := range candidates {
		select {
		case jobs <- name:
		case <-ctx.Done():
			break send
		}
	}
	close(jobs)
	workers.Wait()
	sort.Slice(releases, func(i, j int) bool { return releases[i].Package < releases[j].Package })
	prefs, prefErr := config.LoadReviewPreferences()
	for i := range releases {
		r := &releases[i]
		for _, p := range result.Scan.Projects {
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
	result.Releases = releases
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
