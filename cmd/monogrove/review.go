package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/howells/monogrove/internal/cache"
	"github.com/howells/monogrove/internal/desktop"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
)

type reviewResponse struct {
	RootDir        string                    `json:"rootDir"`
	Findings       []desktop.SecurityFinding `json:"findings"`
	Releases       []registry.Release        `json:"releases"`
	Graph          *desktop.GraphSummary     `json:"graph"`
	AdvisoryChecks map[string]scanner.Check  `json:"advisoryChecks"`
	Packages       []desktop.PackageSpread   `json:"packages"`
}

type deferResponse struct {
	Package  string   `json:"package"`
	Version  string   `json:"version"`
	Projects []string `json:"projects"`
	Deferred bool     `json:"deferred"`
}

type permissionResponse struct {
	Package string `json:"package"`
	Allowed bool   `json:"allowed"`
}

// takeSwitch removes a flag without a value from args and reports whether it was
// there.
func takeSwitch(args []string, name string) ([]string, bool) {
	rest := slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == name })
	return rest, len(rest) < len(args)
}

// readProjects removes `--projects a,b` from args and returns the names. It exits
// if they were called for wrongly, or left out when required.
func readProjects(args []string, required bool) ([]string, []string) {
	rest, projects, err := takeProjects(args)
	if err == nil && required && projects == nil {
		err = errors.New("choose the projects with --projects a,b")
	}
	exitOnUsageError(err, errorOptions(args))
	return rest, projects
}

func takeProjects(args []string) ([]string, []string, error) {
	args = splitFlags(args)
	i := slices.Index(args, "--projects")
	if i < 0 {
		return args, nil, nil
	}
	value, err := flagValue(args[i:])
	if err != nil {
		return args, nil, err
	}
	projects := splitCSV(value)
	if len(projects) == 0 {
		return args, nil, fmt.Errorf("--projects requires one or more project names")
	}
	return slices.Delete(args, i, i+2), projects, nil
}

func runReview(rootDir string, args []string) {
	args, refresh := takeSwitch(args, "--refresh")
	args, projects := readProjects(args, false)
	opts, _ := readArguments(args, 0, "monogrove review [--projects a,b] [--refresh] [--json]", reviewResponse{})

	ctx := context.Background()
	if refresh {
		ctx = cache.Force(ctx)
	}
	service := desktop.NewService(rootDir)
	snapshot, err := service.Load(ctx, projects, nil)
	exitOnError(err, opts)
	loaded := service.Loaded()
	exitOnError(checkLoaded(loaded, projects), opts)
	writeLoadDiagnostics(os.Stderr, loaded)
	if opts.json {
		exitOnError(writeJSON(os.Stdout, reviewResponse{
			RootDir: rootDir, Findings: snapshot.Findings, Releases: snapshot.Releases, Graph: snapshot.Graph,
			AdvisoryChecks: snapshot.AdvisoryChecks, Packages: snapshot.Packages,
		}, opts), opts)
		return
	}
	writeReview(os.Stdout, snapshot)
}

// writeReview prints the security findings, the upgrades worth reading about and
// the projects that couldn't be fully checked.
func writeReview(w io.Writer, snapshot *desktop.Snapshot) {
	if len(snapshot.Findings) == 0 {
		fmt.Fprintln(w, "No security findings.")
	} else {
		fmt.Fprintf(w, "%s:\n", quantity(len(snapshot.Findings), "security finding", "security findings"))
	}
	for _, finding := range snapshot.Findings {
		rating, fix := "UNRATED", "no fixed version"
		if finding.Severity != "" {
			rating = finding.Severity
		}
		if len(finding.FixedIn) > 0 {
			fix = "fixed in " + strings.Join(finding.FixedIn, " or ")
		}
		var projects []string
		for _, exposure := range finding.Exposures {
			projects = append(projects, exposure.Project)
		}
		fmt.Fprintf(w, "  [%s] %s %s, %s\n    %s\n", rating, finding.Package, finding.Version, fix, strings.Join(projects, ", "))
	}

	var upgrades []string
	smaller := 0
	for _, release := range snapshot.Releases {
		projects := slices.DeleteFunc(slices.Clone(release.Projects), func(project string) bool {
			return slices.Contains(release.DeferredProjects, project)
		})
		switch {
		case len(projects) == 0:
		case release.ReviewCandidate:
			upgrades = append(upgrades, fmt.Sprintf("  %s %s\n    %s\n", release.Package, release.Version, strings.Join(projects, ", ")))
		default:
			smaller++
		}
	}
	if len(upgrades) > 0 {
		fmt.Fprintf(w, "\n%s to review:\n%s", quantity(len(upgrades), "upgrade", "upgrades"), strings.Join(upgrades, ""))
	}
	if smaller > 0 {
		fmt.Fprintf(w, "\n%s. Run monogrove outdated to list them.\n", quantity(smaller, "smaller update", "smaller updates"))
	}

	if snapshot.Graph == nil {
		return
	}
	if gaps := scanner.Gaps(snapshot.Graph.Coverage); len(gaps) > 0 {
		fmt.Fprintf(w, "\n%s not fully checked for security problems:\n", quantity(len(gaps), "project", "projects"))
		for _, gap := range gaps {
			fmt.Fprintf(w, "  %s: %s\n", gap.Project, gap.Reason)
		}
	}
}

func runInvestigate(rootDir string, args []string) {
	args, projects := readProjects(args, true)
	opts, rest := readArguments(args, 1, "monogrove investigate <package> --projects a,b [--json]", desktop.Investigation{})

	ctx := context.Background()
	service := desktop.NewService(rootDir)
	_, err := service.Load(ctx, projects, nil)
	exitOnError(err, opts)
	exitOnError(checkLoaded(service.Loaded(), projects), opts)
	investigation, err := service.Investigate(ctx, desktop.InvestigationRequest{Package: rest[0], Projects: projects})
	exitOnError(err, opts)
	if opts.json {
		exitOnError(writeJSON(os.Stdout, investigation, opts), opts)
		return
	}
	fmt.Println(investigation.Prompt)
	fmt.Println("\nOpen your local shell in:", investigation.Directory)
}

func runDefer(rootDir string, args []string) {
	args, confirmed := takeSwitch(args, "--yes")
	args, restore := takeSwitch(args, "--restore")
	args, projects := readProjects(args, true)
	opts, rest := readArguments(args, 2, "monogrove defer <package> <version> --projects a,b --yes [--restore] [--json]", deferResponse{})
	if !confirmed {
		exitWithUsage("defer requires --yes to save this change", opts)
	}

	ctx := context.Background()
	service := desktop.NewService(rootDir)
	_, err := service.LoadPackages(ctx, projects, nil)
	exitOnError(err, opts)
	exitOnError(service.DeferRelease(ctx, rest[0], rest[1], projects, !restore), opts)
	if opts.json {
		exitOnError(writeJSON(os.Stdout, deferResponse{Package: rest[0], Version: rest[1], Projects: projects, Deferred: !restore}, opts), opts)
		return
	}
	done := "Deferred"
	if restore {
		done = "Restored"
	}
	fmt.Printf("%s %s %s in %s.\n", done, rest[0], rest[1], strings.Join(projects, ", "))
}

func runAdvisoryPermission(rootDir string, args []string) {
	usage := "monogrove advisory-permission <package> allow|revoke --yes [--json]. Allowing sends this package name to OSV.dev"
	args, confirmed := takeSwitch(args, "--yes")
	opts, rest := readArguments(args, 2, usage, permissionResponse{})
	if rest[1] != "allow" && rest[1] != "revoke" {
		exitWithUsage("usage: "+usage, opts)
	}
	if !confirmed {
		exitWithUsage("advisory-permission requires --yes to save this change", opts)
	}
	allowed := rest[1] == "allow"
	exitOnError(desktop.NewService(rootDir).SetAdvisoryPermission(rest[0], allowed), opts)
	if opts.json {
		exitOnError(writeJSON(os.Stdout, permissionResponse{Package: rest[0], Allowed: allowed}, opts), opts)
		return
	}
	fmt.Println("Advisory permission saved.")
}
