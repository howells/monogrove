package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/howells/monogrove/internal/advisory"
	"github.com/howells/monogrove/internal/analyzer"
	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
)

// runScan lists the projects without looking anything up.
func runScan(rootDir string, args []string) {
	opts, _ := readArguments(args, 0, "monogrove scan [--json]", scanResponse{})
	result, err := scanner.New(rootDir).Scan()
	exitOnError(err, opts)
	for _, skipped := range result.Skipped {
		fmt.Fprintf(os.Stderr, "Warning: skipped %s: %s\n", skipped.Path, skipped.Reason)
	}
	if opts.json {
		exitOnError(writeJSON(os.Stdout, newScanResponse(result), opts), opts)
		return
	}

	fmt.Printf("Found %s with %s in %s (scanned in %dms)\n",
		quantity(len(result.Projects), "project", "projects"),
		quantity(result.UniqueDeps, "unique dependency", "unique dependencies"), rootDir, result.ScanTimeMs)
	for _, p := range result.Projects {
		fmt.Printf("  %-30s %s (%s)\n", p.Name, quantity(len(p.Dependencies), "dependency", "dependencies"), p.PackageManager)
	}
}

// runOutdated lists every outdated or vulnerable package.
func runOutdated(rootDir string, args []string) {
	opts, _ := readArguments(args, 0, "monogrove outdated [--json]", packageSpreadResponse{})
	outdated := filterPackageSpreads(scanAndFetch(rootDir, opts).Spreads, func(spread analyzer.PackageSpread) bool {
		return spread.WorstSeverity > scanner.Current
	})
	if opts.json {
		exitOnError(writeJSON(os.Stdout, newPackageSpreadResponses(outdated), opts), opts)
		return
	}
	if len(outdated) == 0 {
		fmt.Println("No outdated packages found. Check whether any projects were skipped.")
		return
	}
	for _, spread := range outdated {
		fmt.Printf("  [%s] %-30s latest: %-10s (%s)\n",
			strings.ToUpper(scanner.SeverityLabel(spread.WorstSeverity, spread.Security)),
			spread.Name, spread.LatestVersion, quantity(spread.ProjectCount, "project", "projects"))
	}
	fmt.Printf("\n%s found.\n", quantity(len(outdated), "outdated package", "outdated packages"))
}

// runCheck shows the dependencies of one project.
func runCheck(rootDir string, args []string) {
	opts, rest := readArguments(args, 1, "monogrove check <project> [--json]", checkResponse{})
	loaded := scanAndFetch(rootDir, opts)
	i := slices.IndexFunc(loaded.Scan.Projects, func(p scanner.Project) bool { return p.Name == rest[0] })
	if i < 0 {
		exitOnError(unknownProject(rest[0]), opts)
	}
	project := loaded.Scan.Projects[i]
	if opts.json {
		exitOnError(writeJSON(os.Stdout, newCheckResponse(project), opts), opts)
		return
	}

	fmt.Printf("%s (%s): %s\n\n", project.Name, project.PackageManager, quantity(len(project.Dependencies), "dependency", "dependencies"))
	for _, gap := range scanner.Gaps(loaded.Coverage) {
		if gap.Project != project.Name {
			continue
		}
		extent := "Not fully checked"
		if gap.Status == scanner.CoverageMissing {
			extent = "Not checked"
		}
		fmt.Printf("  %s for security problems. %s.\n\n", extent, gap.Reason)
	}
	writeHealth(os.Stdout, project)
}

// runInternal lists the packages that the projects publish and use.
func runInternal(rootDir string, args []string) {
	opts, _ := readArguments(args, 0, "monogrove internal [--json]", packageSpreadResponse{})
	internal := filterPackageSpreads(scanAndFetch(rootDir, opts).Spreads, func(spread analyzer.PackageSpread) bool {
		return spread.IsInternal
	})
	if opts.json {
		exitOnError(writeJSON(os.Stdout, newPackageSpreadResponses(internal), opts), opts)
		return
	}
	if len(internal) == 0 {
		fmt.Println("None of these projects use a package that another one publishes.")
		return
	}
	for _, spread := range internal {
		fmt.Printf("  %-30s latest: %-10s (%s)\n",
			spread.Name, spread.LatestVersion, quantity(spread.ProjectCount, "project", "projects"))
		for _, vu := range spread.VersionSpread {
			fmt.Printf("    %-10s  %s  [%s]\n",
				vu.Version, quantity(len(vu.Projects), "project", "projects"), scanner.SeverityLabel(vu.Severity, vu.Security))
		}
		fmt.Println()
	}
}

// scanAndFetch loads every project with its registry and security data, and
// exits if none of it could be fetched.
func scanAndFetch(rootDir string, opts outputOptions) *groveapp.LoadResult {
	var progress func(done, total int)
	if !opts.json {
		fmt.Fprintf(os.Stderr, "Scanning %s...\n", rootDir)
		progress = func(done, total int) {
			fmt.Fprintf(os.Stderr, "\rFetching: %d/%d packages", done, total)
		}
	}
	reg := registry.New(registry.WithNPMConfigFromRoot(rootDir))
	loaded, err := groveapp.Load(context.Background(), rootDir, reg, advisory.New(), nil, progress)
	if !opts.json {
		fmt.Fprintln(os.Stderr) // the progress line has no newline of its own
	}
	exitOnError(err, opts)
	exitOnError(checkLoaded(loaded, nil), opts)
	writeLoadDiagnostics(os.Stderr, loaded)
	return loaded
}

// checkLoaded returns an error if loaded can't answer a question about the named
// projects: one of them doesn't exist, or no registry lookup worked. Without it
// both would read as "nothing is outdated".
func checkLoaded(loaded *groveapp.LoadResult, projects []string) error {
	for _, name := range projects {
		if !slices.ContainsFunc(loaded.AllProjects, func(p scanner.Project) bool { return p.Name == name }) {
			return unknownProject(name)
		}
	}
	if len(loaded.RegistryErrors) > 0 && len(loaded.RegistryData) == 0 {
		return fmt.Errorf("none of the %s could be looked up; check your connection and npm sign-in",
			quantity(len(loaded.RegistryErrors), "package", "packages"))
	}
	return nil
}

func unknownProject(name string) error {
	return fmt.Errorf("no project is called %q; run monogrove scan to list them", name)
}

// usesPackage reports whether a project depends on the package, directly or
// through another one that a security fix would reach.
func usesPackage(loaded *groveapp.LoadResult, name string) bool {
	return slices.ContainsFunc(loaded.Findings, func(f groveapp.Finding) bool { return f.Package == name }) ||
		slices.ContainsFunc(loaded.Scan.Projects, func(p scanner.Project) bool {
			return slices.ContainsFunc(p.Dependencies, func(d scanner.Dependency) bool {
				return d.Name == name || d.RegistryPackageName() == name
			})
		})
}

// lookupError says why a package's versions aren't known, if its lookup failed.
// An alias is looked up under the name of the package it stands for.
func lookupError(loaded *groveapp.LoadResult, name string) error {
	for _, project := range loaded.Scan.Projects {
		for _, dep := range project.Dependencies {
			if dep.Name != name && dep.RegistryPackageName() != name {
				continue
			}
			if err := loaded.RegistryErrors[dep.RegistryPackageName()]; err != nil {
				return fmt.Errorf("%s could not be looked up: %w", dep.RegistryPackageName(), err)
			}
		}
	}
	return nil
}

func filterPackageSpreads(spreads []analyzer.PackageSpread, keep func(analyzer.PackageSpread) bool) []analyzer.PackageSpread {
	filtered := make([]analyzer.PackageSpread, 0, len(spreads))
	for _, spread := range spreads {
		if keep(spread) {
			filtered = append(filtered, spread)
		}
	}
	return filtered
}

// writeHealth prints a project's totals, then what needs attention, both worst
// first.
func writeHealth(w io.Writer, project scanner.Project) {
	health := project.HealthSummary()
	for severity := scanner.Critical; severity >= scanner.Unknown; severity-- {
		label := severity.String()
		if severity == scanner.Critical {
			label = "vulnerable"
		}
		if health[severity] > 0 {
			fmt.Fprintf(w, "  %-10s %d\n", label, health[severity])
		}
	}
	fmt.Fprintln(w)
	for _, dep := range bySeverity(project.Dependencies) {
		if dep.Severity <= scanner.Current {
			break
		}
		latest := dep.Latest
		if latest == "" {
			latest = "latest version not found"
		}
		fmt.Fprintf(w, "  [%s] %-30s %s → %s\n",
			strings.ToUpper(scanner.SeverityLabel(dep.Severity, dep.SecuritySeverity)), dep.Name, dep.Current, latest)
	}
}

// bySeverity returns the dependencies worst first, then by name.
func bySeverity(deps []scanner.Dependency) []scanner.Dependency {
	return slices.SortedFunc(slices.Values(deps), func(a, b scanner.Dependency) int {
		return cmp.Or(cmp.Compare(b.Severity, a.Severity), cmp.Compare(a.Name, b.Name))
	})
}

// writeLoadDiagnostics keeps failures and intentional privacy skips distinct.
// A configured npm token means package names may be private, so those names are
// never sent to OSV and must not be reported as failed requests. Reasons are
// counted so stderr never shows package names.
func writeLoadDiagnostics(output io.Writer, result *groveapp.LoadResult) {
	if len(result.RegistryErrors) > 0 {
		packageLabel := "packages"
		if len(result.RegistryErrors) == 1 {
			packageLabel = "package"
		}
		fmt.Fprintf(output, "Warning: %d %s could not be checked against the registry.\n", len(result.RegistryErrors), packageLabel)
	}
	if len(result.AdvisoryErrors) > 0 {
		lookupLabel := "lookups"
		if len(result.AdvisoryErrors) == 1 {
			lookupLabel = "lookup"
		}
		fmt.Fprintf(output, "Warning: %d security %s failed.\n", len(result.AdvisoryErrors), lookupLabel)
	}
	if summary := scanner.GapSummary(scanner.Gaps(result.Coverage)); summary != "" {
		fmt.Fprintf(output, "Warning: %s. Run monogrove review for details.\n", summary)
	}
	if len(result.AdvisorySkips) == 0 {
		return
	}

	reasonCounts := make(map[string]int)
	for _, err := range result.AdvisorySkips {
		reason := safeAdvisorySkipReason(err)
		reasonCounts[reason]++
	}
	reasons := make([]string, 0, len(reasonCounts))
	for reason, count := range reasonCounts {
		if len(reasonCounts) == 1 {
			reasons = append(reasons, reason)
		} else {
			reasons = append(reasons, fmt.Sprintf("%d: %s", count, reason))
		}
	}
	sort.Strings(reasons)
	packageLabel := "packages"
	if len(result.AdvisorySkips) == 1 {
		packageLabel = "package"
	}
	verb := "were"
	if len(result.AdvisorySkips) == 1 {
		verb = "was"
	}
	fmt.Fprintf(
		output,
		"Notice: %d %s %s not sent to OSV.dev for security checks (%s).\n",
		len(result.AdvisorySkips),
		packageLabel,
		verb,
		strings.Join(reasons, "; "),
	)
}

// safeAdvisorySkipReason passes on only the registry package's own errors. Any
// other error could contain a package name or registry URL, so it gets a general
// message instead.
func safeAdvisorySkipReason(err error) string {
	switch {
	case errors.Is(err, registry.ErrAdvisoryInvalidPackage):
		return registry.ErrAdvisoryInvalidPackage.Error()
	case errors.Is(err, registry.ErrAdvisoryAuthenticatedRegistry):
		return registry.ErrAdvisoryAuthenticatedRegistry.Error()
	case errors.Is(err, registry.ErrAdvisoryCustomRegistry):
		return registry.ErrAdvisoryCustomRegistry.Error()
	default:
		return "skipped to keep private package names private"
	}
}
