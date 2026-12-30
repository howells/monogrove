package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/howells/monogrove/internal/desktop"
	"github.com/howells/monogrove/internal/updater"
)

const updateUsage = "monogrove update <package> --projects a,b|--all --dry-run, then the same with --yes --plan <id> instead of --dry-run"

type updateOptions struct {
	planID      string
	strategy    desktop.UpdateStrategy
	all         bool
	yes         bool
	dryRun      bool
	projects    []string
	packageName string
	output      outputOptions
}

type updatePayload struct {
	PlanID   string                 `json:"planId"`
	Strategy desktop.UpdateStrategy `json:"strategy"`
	Package  string                 `json:"package"`
	Projects []string               `json:"projects"`
	All      bool                   `json:"all"`
	Yes      bool                   `json:"yes"`
	DryRun   bool                   `json:"dryRun"`
}

func parseUpdateOptions(args []string) (updateOptions, error) {
	var opts updateOptions
	args = splitFlags(args)
	for len(args) > 0 {
		used, err := opts.output.takeFlag(args)
		if used == 0 && err == nil {
			used, err = opts.takeFlag(args)
		}
		if err != nil {
			return opts, err
		}
		args = args[used:]
	}
	if opts.strategy != "" {
		if _, err := parseStrategy(string(opts.strategy)); err != nil {
			return opts, err
		}
	}
	if opts.dryRun && opts.planID != "" {
		return opts, fmt.Errorf("--plan executes an existing review; do not combine it with --dry-run")
	}
	if opts.yes && opts.dryRun {
		return opts, fmt.Errorf("--yes and --dry-run cannot be used together")
	}
	if opts.all && len(opts.projects) > 0 {
		return opts, fmt.Errorf("--all and --projects cannot be used together")
	}
	return opts, nil
}

func parseStrategy(name string) (desktop.UpdateStrategy, error) {
	switch strategy := desktop.UpdateStrategy(name); strategy {
	case desktop.StrategyLatest, desktop.StrategyNextMajor, desktop.StrategyCurrentRange, desktop.StrategySecurity:
		return strategy, nil
	}
	return "", fmt.Errorf("unknown update strategy %q", name)
}

// takeFlag reads one flag, or the package name, from the front of args and
// returns how many arguments it used.
func (opts *updateOptions) takeFlag(args []string) (int, error) {
	switch args[0] {
	case "--all":
		opts.all = true
		return 1, nil
	case "--yes", "-y":
		opts.yes = true
		return 1, nil
	case "--dry-run":
		opts.dryRun = true
		return 1, nil
	case "--payload-stdin":
		return 1, opts.applyPayload(os.Stdin)
	case "--plan", "--strategy", "--projects", "--payload-json":
		value, err := flagValue(args)
		if err != nil {
			return 0, err
		}
		switch args[0] {
		case "--plan":
			opts.planID = value
		case "--strategy":
			opts.strategy = desktop.UpdateStrategy(value)
		case "--projects":
			opts.projects = splitCSV(value)
		case "--payload-json":
			err = opts.applyPayload(strings.NewReader(value))
		}
		return 2, err
	}
	if strings.HasPrefix(args[0], "-") || opts.packageName != "" {
		return 0, fmt.Errorf("unknown update option %q", args[0])
	}
	opts.packageName = args[0]
	return 1, nil
}

func (opts *updateOptions) applyPayload(reader io.Reader) error {
	var payload updatePayload
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return fmt.Errorf("invalid update payload: %w", err)
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("invalid update payload: expected one JSON object")
	}
	if payload.PlanID != "" {
		opts.planID = payload.PlanID
	}
	if payload.Strategy != "" {
		opts.strategy = payload.Strategy
	}
	if payload.Package != "" {
		opts.packageName = payload.Package
	}
	if payload.Projects != nil {
		opts.projects = payload.Projects
	}
	if payload.All {
		opts.all = true
	}
	if payload.Yes {
		opts.yes = true
	}
	if payload.DryRun {
		opts.dryRun = true
	}
	return nil
}

func runUpdateCommand(rootDir string, args []string) {
	opts, err := parseUpdateOptions(args)
	exitOnUsageError(err, errorOptions(args))
	opts.output = withNonTTYJSON(opts.output)
	exitOnUsageError(opts.check(), opts.output)

	// The package manager runs in its own process group, so a signal has to be
	// passed on by cancelling. The run then reports what was and wasn't done.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	service := desktop.NewService(rootDir)
	if opts.dryRun {
		previewUpdate(ctx, service, opts)
	} else {
		runReviewedUpdate(ctx, service, opts)
	}
}

// check returns an error unless opts ask for either a dry run or a reviewed
// plan.
func (opts updateOptions) check() error {
	if opts.packageName == "" {
		return errors.New("usage: " + updateUsage)
	}
	if err := updater.ValidatePackageName(opts.packageName); err != nil {
		return err
	}
	if opts.output.limit > 0 {
		return errors.New("--limit would hide some of the commands; use --projects to choose fewer")
	}
	if !opts.dryRun {
		if !opts.yes {
			return errors.New("refusing to change projects without confirmation; run --dry-run to review, then --yes --plan ID to apply")
		}
		if opts.planID == "" {
			return errors.New("execution requires --plan ID from a reviewed dry run")
		}
		return checkFields(desktop.UpdateRun{}, opts.output.fields)
	}
	if len(opts.projects) == 0 && !opts.all {
		return errors.New("select --projects or --all explicitly for the dry run")
	}
	if slices.Contains(opts.output.fields, "planId") && !slices.Contains(opts.output.fields, "projects") {
		return errors.New("--fields planId also needs projects, which has the commands to review")
	}
	return checkFields(desktop.UpdatePlan{}, opts.output.fields)
}

func (opts updateOptions) request() desktop.UpdateRequest {
	return desktop.UpdateRequest{Package: opts.packageName, Projects: opts.projects, Strategy: opts.strategy, PlanID: opts.planID}
}

// previewUpdate prints the commands an update would run and saves the plan, so
// that a later --yes can run exactly those.
func previewUpdate(ctx context.Context, service *desktop.Service, opts updateOptions) {
	loaded, err := service.LoadPackages(ctx, opts.projects, nil)
	exitOnError(err, opts.output)
	exitOnError(checkLoaded(loaded, opts.projects), opts.output)
	if !usesPackage(loaded, opts.packageName) {
		exitOnError(fmt.Errorf("no project uses %q", opts.packageName), opts.output)
	}

	plan, err := service.DryRunUpdate(ctx, opts.request())
	exitOnError(err, opts.output)
	if plan.Count == 0 {
		exitOnError(lookupError(loaded, opts.packageName), opts.output)
	} else {
		exitOnError(service.SaveReviewedPlan(plan.PlanID), opts.output)
	}
	if opts.output.json {
		exitOnError(writeJSON(os.Stdout, plan, opts.output), opts.output)
		return
	}
	if plan.Count == 0 {
		fmt.Printf("%s has nothing to update.\n", opts.packageName)
		return
	}
	for _, target := range plan.Projects {
		fmt.Printf("  %s: %s\n", target.Project, target.Command)
	}
	fmt.Printf("\nThe package manager may run install scripts. To run this plan, repeat the command with --yes --plan %s instead of --dry-run.\n", plan.PlanID)
}

// runReviewedUpdate runs a saved plan, and exits with an error if any project
// wasn't updated.
func runReviewedUpdate(ctx context.Context, service *desktop.Service, opts updateOptions) {
	run, err := service.RunSavedPlan(ctx, opts.request(), nil)
	exitOnError(err, opts.output)
	if opts.output.json {
		exitOnError(writeJSON(os.Stdout, run, opts.output), opts.output)
	} else {
		writeRun(os.Stdout, run)
	}
	if failed := run.Count - run.Updated; failed > 0 {
		exitOnError(fmt.Errorf("%s failed, out of %d", quantity(failed, "update", "updates"), run.Count), opts.output)
	}
}

func writeRun(w io.Writer, run *desktop.UpdateRun) {
	for _, target := range run.Projects {
		if target.Success {
			fmt.Fprintf(w, "  %s: updated %s %s → %s\n", target.Project, target.Package, target.OldVersion, target.NewVersion)
		} else {
			fmt.Fprintf(w, "  %s: failed. %s\n", target.Project, strings.TrimSpace(target.Error))
		}
	}
	if run.Verification != "" {
		fmt.Fprintf(w, "\n%s\n", run.Verification)
	}
}
