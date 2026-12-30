package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/howells/monogrove/internal/desktop"
)

const promptUsage = "monogrove prompt [<package>...] [--projects a,b] [--strategy suggested] [--investigate] [--json]"

type promptOptions struct {
	request  desktop.PromptRequest
	projects []string
	output   outputOptions
}

func parsePromptOptions(args []string) (promptOptions, error) {
	opts := promptOptions{request: desktop.PromptRequest{Task: desktop.PromptUpdate, Strategy: desktop.StrategySuggested}}
	args, investigate := takeSwitch(args, "--investigate")
	if investigate {
		opts.request.Task = desktop.PromptInvestigate
	}
	args, projects, err := takeProjects(args)
	if err != nil {
		return opts, err
	}
	opts.projects = projects
	if i := slices.Index(args, "--strategy"); i >= 0 {
		value, err := flagValue(args[i:])
		if err != nil {
			return opts, err
		}
		if value != string(desktop.StrategySuggested) {
			if opts.request.Strategy, err = parseStrategy(value); err != nil {
				return opts, err
			}
		}
		args = slices.Delete(args, i, i+2)
	}
	output, packages, err := parseOutputOptions(args)
	opts.output = output
	if err != nil {
		return opts, err
	}
	opts.request.Packages = packages
	for _, name := range packages {
		if strings.HasPrefix(name, "-") {
			return opts, fmt.Errorf("unknown option %q; usage: %s", name, promptUsage)
		}
	}
	return opts, checkFields(desktop.Prompt{}, output.fields)
}

// runPrompt writes text even when piped, because the text is what an agent takes.
func runPrompt(rootDir string, args []string) {
	opts, err := parsePromptOptions(args)
	errorOutput := withNonTTYJSON(opts.output)
	exitOnUsageError(err, errorOutput)

	ctx := context.Background()
	service := desktop.NewService(rootDir)
	_, err = service.LoadPackages(ctx, opts.projects, nil)
	exitOnError(err, errorOutput)
	exitOnError(checkLoaded(service.Loaded(), opts.projects), errorOutput)
	prompt, err := writePrompt(ctx, service, opts.request)
	exitOnError(err, errorOutput)
	if opts.output.json {
		exitOnError(writeJSON(os.Stdout, prompt, opts.output), opts.output)
		return
	}
	fmt.Print(prompt.Text)
}

// writePrompt covers everything the task could when no package is named.
func writePrompt(ctx context.Context, service *desktop.Service, request desktop.PromptRequest) (*desktop.Prompt, error) {
	named := request.Packages
	prompt, err := service.WritePrompt(ctx, request)
	if err != nil {
		return nil, err
	}
	for _, name := range named {
		if !slices.ContainsFunc(prompt.Packages, func(p desktop.PromptPackage) bool { return p.Name == name }) {
			return nil, fmt.Errorf("%s has nothing to %s in these projects with this strategy", name, request.Task)
		}
	}
	if len(named) > 0 {
		return prompt, nil
	}
	if len(prompt.Packages) == 0 {
		return nil, errors.New("nothing to " + string(request.Task) + " in these projects with this strategy")
	}
	for _, pkg := range prompt.Packages {
		request.Packages = append(request.Packages, pkg.Name)
	}
	return service.WritePrompt(ctx, request)
}
