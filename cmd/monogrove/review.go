package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/howells/monogrove/internal/cache"
	"github.com/howells/monogrove/internal/desktop"
)

func runReviewCommand(root string, args []string) {
	command := args[0]
	opts := withNonTTYJSON(outputOptions{})
	projects := []string{}
	rest := []string{}
	force := false
	deferred := true
	confirmed := false
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--projects":
			if i+1 >= len(args) {
				exitWithError("--projects requires one or more project names", opts)
			}
			i++
			projects = strings.Split(args[i], ",")
		case "--refresh":
			force = true
		case "--yes":
			confirmed = true
		case "--restore":
			deferred = false
		default:
			rest = append(rest, args[i])
		}
	}
	var err error
	opts, rest, err = parseOutputOptions(rest)
	opts = withNonTTYJSON(opts)
	exitOnArgError(err, opts)
	if command == "defer" && !confirmed {
		exitWithError("defer requires --yes to save this change", opts)
	}
	service := desktop.NewService(root)
	ctx := context.Background()
	if force {
		ctx = cache.Force(ctx)
	}
	snapshot, err := service.Load(ctx, projects, nil)
	exitOnArgError(err, opts)
	var value any
	switch command {
	case "review":
		if len(rest) > 0 {
			exitWithError("unknown review argument "+rest[0], opts)
		}
		value = map[string]any{"rootDir": root, "findings": snapshot.Findings, "releases": snapshot.Releases, "graph": snapshot.Graph, "advisoryChecks": snapshot.AdvisoryChecks, "packages": snapshot.Packages}
	case "investigate":
		if len(rest) != 1 {
			exitWithError("Usage: monogrove investigate <package> --projects a,b", opts)
		}
		value, err = service.Investigate(ctx, desktop.InvestigationRequest{Package: rest[0], Projects: projects})
	case "defer":
		if len(rest) != 2 {
			exitWithError("Usage: monogrove defer <package> <version> --projects a,b --yes [--restore]", opts)
		}
		err = service.DeferRelease(ctx, rest[0], rest[1], projects, deferred)
		value = map[string]any{"package": rest[0], "version": rest[1], "projects": projects, "deferred": deferred}
	}
	exitOnArgError(err, opts)
	if prompt, ok := value.(*desktop.Investigation); ok && !opts.json {
		fmt.Println(prompt.Prompt)
		fmt.Println("\nOpen your local shell in:", prompt.Directory)
		return
	}
	if err = writeJSON(os.Stdout, value, opts); err != nil {
		exitWithError(err.Error(), opts)
	}
}
