package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/howells/monogrove/internal/config"
	"github.com/howells/monogrove/internal/desktop"
)

type projectsResponse struct {
	StarredPackages []string             `json:"starredPackages"`
	Projects        []desktop.Repository `json:"projects"`
}

type starResponse struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Starred bool   `json:"starred"`
}

type ignoreResponse struct {
	Project string `json:"project"`
	Ignored bool   `json:"ignored"`
}

// runProjects shows what each project has to update, the most urgent first.
func runProjects(rootDir string, args []string) {
	args, starredOnly := takeSwitch(args, "--starred")
	opts, _ := readArguments(args, 0, "monogrove projects [--starred] [--json]", projectsResponse{})

	ctx := context.Background()
	service := desktop.NewService(rootDir)
	loaded, err := service.LoadPackages(ctx, nil, nil)
	exitOnError(err, opts)
	exitOnError(checkLoaded(loaded, nil), opts)
	writeLoadDiagnostics(os.Stderr, loaded)
	repositories, starred, err := service.Repositories(ctx)
	exitOnError(err, opts)
	if starredOnly {
		repositories = slices.DeleteFunc(repositories, func(r desktop.Repository) bool { return r.Mark != config.ProjectStarred })
	}
	if opts.json {
		exitOnError(writeJSON(os.Stdout, projectsResponse{StarredPackages: starred, Projects: repositories}, opts), opts)
		return
	}
	writeProjects(os.Stdout, repositories, starred)
}

// writeProjects leaves ignored projects until last and says only how many of them
// have critical problems.
func writeProjects(w io.Writer, repositories []desktop.Repository, starred []string) {
	ignored, ignoredCritical := 0, 0
	for _, repository := range repositories {
		counts := map[string]int{}
		var behind []string
		for _, update := range repository.Updates {
			counts[update.Severity]++
			if slices.Contains(starred, update.Package) {
				behind = append(behind, update.Package)
			}
		}
		if repository.Mark == config.ProjectIgnored {
			ignored++
			if counts["CRITICAL"] > 0 {
				ignoredCritical++
			}
			continue
		}
		var parts []string
		for _, severity := range []string{"CRITICAL", "HIGH", "MODERATE", "LOW", "UNRATED"} {
			if counts[severity] > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", counts[severity], strings.ToLower(severity)))
			}
		}
		if len(repository.Updates) > 0 {
			parts = append(parts, quantity(len(repository.Updates), "update", "updates"))
		} else if repository.LatestUnknown == 0 {
			parts = append(parts, "up to date")
		}
		if repository.LatestUnknown > 0 {
			parts = append(parts, fmt.Sprintf("%d with no latest version found", repository.LatestUnknown))
		}
		if len(repository.SecurityGaps) > 0 {
			parts = append(parts, "not fully checked for security problems")
		}
		if len(behind) > 0 {
			parts = append(parts, "behind on "+strings.Join(behind, ", "))
		}
		star := " "
		if repository.Mark == config.ProjectStarred {
			star = "★"
		}
		fmt.Fprintf(w, "%s %-30s %s\n", star, repository.Name, strings.Join(parts, ", "))
	}
	if ignored > 0 {
		fmt.Fprintf(w, "\n%s ignored, %d with critical problems.\n", quantity(ignored, "project", "projects"), ignoredCritical)
	}
}

func runStar(rootDir string, args []string) {
	usage := "monogrove star package|project <name> --yes [--remove] [--json]"
	args, confirmed := takeSwitch(args, "--yes")
	args, remove := takeSwitch(args, "--remove")
	opts, rest := readArguments(args, 2, usage, starResponse{})
	kind, name := rest[0], rest[1]
	if kind != "package" && kind != "project" {
		exitWithUsage("usage: "+usage, opts)
	}
	if !confirmed {
		exitWithUsage("star requires --yes to save this change", opts)
	}
	service := desktop.NewService(rootDir)
	if kind == "package" {
		exitOnError(service.StarPackage(name, !remove), opts)
	} else {
		mark := config.ProjectStarred
		if remove {
			mark = ""
		}
		var err error
		name, err = service.MarkRepository(context.Background(), name, mark)
		exitOnError(err, opts)
	}
	if opts.json {
		exitOnError(writeJSON(os.Stdout, starResponse{Kind: kind, Name: name, Starred: !remove}, opts), opts)
		return
	}
	done := "Starred"
	if remove {
		done = "Removed the star from"
	}
	fmt.Printf("%s %s.\n", done, name)
}

func runIgnore(rootDir string, args []string) {
	args, confirmed := takeSwitch(args, "--yes")
	args, remove := takeSwitch(args, "--remove")
	opts, rest := readArguments(args, 1, "monogrove ignore <project> --yes [--remove] [--json]", ignoreResponse{})
	if !confirmed {
		exitWithUsage("ignore requires --yes to save this change", opts)
	}
	mark := config.ProjectIgnored
	if remove {
		mark = ""
	}
	name, err := desktop.NewService(rootDir).MarkRepository(context.Background(), rest[0], mark)
	exitOnError(err, opts)
	if opts.json {
		exitOnError(writeJSON(os.Stdout, ignoreResponse{Project: name, Ignored: !remove}, opts), opts)
		return
	}
	if remove {
		fmt.Printf("%s is no longer ignored.\n", name)
		return
	}
	fmt.Printf("Ignoring %s.\n", name)
}
