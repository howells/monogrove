// main.go is the entry point for the Monogrove CLI.
//
// In Go, the `main` package + `main` function is what gets executed when
// you run the binary — like the "start" script in package.json.
//
// This file handles CLI argument parsing and decides whether to run the
// interactive TUI or a non-interactive subcommand.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/howells/monogrove/internal/advisory"
	"github.com/howells/monogrove/internal/analyzer"
	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/config"
	"github.com/howells/monogrove/internal/desktop"
	"github.com/howells/monogrove/internal/desktophost"
	"github.com/howells/monogrove/internal/desktopprotocol"
	"github.com/howells/monogrove/internal/envpath"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
	"github.com/howells/monogrove/internal/tui"
	"github.com/howells/monogrove/internal/tui/firstrun"
	"github.com/howells/monogrove/internal/updater"
)

// version is set at build time via ldflags.
// When we build the binary, we can inject this with:
//
//	go build -ldflags "-X main.version=1.0.0"
//
// If not set, it defaults to "dev".
var version = "dev"

func exitOnArgError(err error, opts outputOptions) {
	if err != nil {
		exitWithError(err.Error(), opts)
	}
}

func exitWithError(message string, opts outputOptions) {
	if opts.json || opts.ndjson {
		writeErrorJSON(os.Stderr, "invalid_request", message)
	} else {
		fmt.Fprintf(os.Stderr, "Error: %s\n", message)
	}
	os.Exit(1)
}

// resolveRootDir scans args for a `--root <path>` or `--root=<path>` flag,
// strips it out, and returns the resolved absolute root path along with the
// remaining args.
//
// Resolution order, highest priority first:
//
//  1. `--root <path>` (or `--root=<path>`) on the command line
//  2. `MONOGROVE_ROOT` environment variable
//  3. `~/.config/monogrove/config.json` (the user's saved choice)
//  4. (none — empty string returned, caller runs first-run setup)
//
// A leading `~` is expanded to the user's home directory. The path is then
// made absolute so downstream consumers (scanner, registry cache, etc.) all
// see the same canonical form.
//
// An empty rootDir return is the signal to the caller that no source had
// a value — first-run setup is needed before any subcommand can run.
func resolveRootDir(args []string) (string, []string, error) {
	raw := ""

	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--root":
			if i+1 >= len(args) {
				return "", nil, fmt.Errorf("--root requires a path argument")
			}
			raw = args[i+1]
			i++
		case strings.HasPrefix(a, "--root="):
			raw = strings.TrimPrefix(a, "--root=")
		default:
			rest = append(rest, a)
		}
	}

	if raw == "" {
		raw = os.Getenv("MONOGROVE_ROOT")
	}

	if raw == "" {
		cfg, err := config.Load()
		if err != nil {
			return "", nil, err
		}
		if cfg != nil {
			raw = cfg.RootPath
		}
	}

	if raw == "" {
		// No source had a value. Caller decides whether to prompt.
		return "", rest, nil
	}

	expanded, err := expandHome(raw)
	if err != nil {
		return "", nil, err
	}

	abs, err := filepath.Abs(expanded)
	if err != nil {
		return "", nil, fmt.Errorf("resolving root path %q: %w", raw, err)
	}
	return abs, rest, nil
}

// expandHome replaces a leading `~` or `~/` with the user's home directory.
// `~user` (other-user expansion) is not supported — uncommon in practice and
// avoids pulling in os/user just for this.
func expandHome(p string) (string, error) {
	if p == "" || p[0] != '~' {
		return p, nil
	}
	if len(p) > 1 && p[1] != '/' && p[1] != filepath.Separator {
		return "", fmt.Errorf("unsupported ~user path: %q", p)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot determine home directory: %w", err)
	}
	if p == "~" {
		return home, nil
	}
	return filepath.Join(home, p[2:]), nil
}

func main() {
	args := os.Args[1:]
	if isDesktopServeInvocation(args) {
		if err := runDesktopServe(context.Background(), os.Stdin, os.Stdout, os.Stderr); err != nil {
			fmt.Fprintln(os.Stderr, "desktop helper stopped")
			os.Exit(1)
		}
		return
	}

	// Pull --root out of argv first so subcommands don't have to know about it.
	// Resolution order: --root flag > MONOGROVE_ROOT env > saved setting.
	rootDir, args, err := resolveRootDir(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	// `monogrove config ...` — read/write the saved config without
	// requiring a configured root. Run this BEFORE the first-run prompt
	// so users can pre-seed the config from a script.
	if len(args) > 0 && args[0] == "config" {
		runConfigCommand(args[1:])
		return
	}

	// `monogrove version|help` likewise don't need a root.
	if len(args) > 0 {
		switch args[0] {
		case "version", "--version", "-v":
			fmt.Printf("Monogrove %s\n", version)
			return
		case "help", "--help", "-h":
			opts, _, _ := parseOutputOptions(args[1:])
			if opts.json || opts.ndjson {
				if err := writeJSON(os.Stdout, schemaResponse(), opts); err != nil {
					exitWithError(fmt.Sprintf("encoding help: %v", err), opts)
				}
				return
			}
			printHelp()
			return
		case "schema":
			opts, _, _ := parseOutputOptions(args[1:])
			opts = withNonTTYJSON(opts)
			if err := writeJSON(os.Stdout, schemaResponse(), opts); err != nil {
				exitWithError(fmt.Sprintf("encoding schema: %v", err), opts)
			}
			return
		}
	}

	// No root anywhere — run first-run setup. Subcommands that produce
	// machine-readable output (--json) need a real root before they can
	// scan, so this can't be skipped in non-interactive contexts; we
	// detect that case and emit a clear error instead of trying to draw
	// a TUI to a piped stderr.
	if rootDir == "" {
		opts, _, _ := parseOutputOptions(args)
		if opts.json || opts.ndjson || !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
			exitWithError("Monogrove has no projects folder set. Run `monogrove` in a terminal to choose one, or set MONOGROVE_ROOT.", opts)
		}
		picked, err := firstrun.Run()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		rootDir = picked
	}

	// No arguments — run the interactive TUI
	if len(args) == 0 {
		runTUI(rootDir)
		return
	}

	// Handle subcommands
	switch args[0] {
	case "review", "investigate", "defer":
		runReviewCommand(rootDir, args)
	case "advisory-permission":
		confirmed := false
		permissionArgs := []string{}
		for _, arg := range args[1:] {
			if arg == "--yes" {
				confirmed = true
			} else {
				permissionArgs = append(permissionArgs, arg)
			}
		}
		opts, rest, err := parseOutputOptions(permissionArgs)
		opts = withNonTTYJSON(opts)
		exitOnArgError(err, opts)
		if !confirmed {
			exitWithError("advisory-permission requires --yes to save this change", opts)
		}
		if len(rest) != 2 || (rest[1] != "allow" && rest[1] != "revoke") {
			exitWithError("Usage: monogrove advisory-permission <package> allow|revoke --yes [--json]. Allowing sends this package name to OSV.dev.", opts)
		}
		err = desktop.NewService(rootDir).SetAdvisoryPermission(rest[0], rest[1] == "allow")
		exitOnArgError(err, opts)
		if opts.json {
			writeJSON(os.Stdout, map[string]any{"package": rest[0], "allowed": rest[1] == "allow"}, opts)
		} else {
			fmt.Println("Advisory permission saved.")
		}
	case "scan":
		opts, rest, err := parseOutputOptions(args[1:])
		opts = withNonTTYJSON(opts)
		exitOnArgError(err, opts)
		if len(rest) > 0 {
			exitWithError(fmt.Sprintf("unknown scan option %q", rest[0]), opts)
		}
		runScan(rootDir, opts)
	case "outdated":
		opts, rest, err := parseOutputOptions(args[1:])
		opts = withNonTTYJSON(opts)
		exitOnArgError(err, opts)
		if len(rest) > 0 {
			exitWithError(fmt.Sprintf("unknown outdated option %q", rest[0]), opts)
		}
		runOutdated(rootDir, opts)
	case "check":
		opts, rest, err := parseOutputOptions(args[1:])
		opts = withNonTTYJSON(opts)
		exitOnArgError(err, opts)
		if len(rest) < 1 {
			exitWithError("Usage: monogrove check <project-name>", opts)
		}
		if len(rest) > 1 {
			exitWithError(fmt.Sprintf("unknown check option %q", rest[1]), opts)
		}
		runCheck(rootDir, rest[0], opts)
	case "update":
		updateArgs := args[1:]
		packageName := ""
		if len(updateArgs) > 0 && !strings.HasPrefix(updateArgs[0], "--") {
			packageName = updateArgs[0]
			updateArgs = updateArgs[1:]
		}
		if len(updateArgs) == 0 && packageName == "" {
			fmt.Fprintln(os.Stderr, "Usage: monogrove update <package> --projects a,b|--all --dry-run, then the same with --yes --plan <id> instead of --dry-run")
			os.Exit(1)
		}
		opts, err := parseUpdateOptions(updateArgs)
		opts.output = withNonTTYJSON(opts.output)
		if err != nil {
			exitWithError(err.Error(), opts.output)
		}
		if opts.payloadPackage != "" {
			packageName = opts.payloadPackage
		}
		if packageName == "" {
			exitWithError("Usage: monogrove update <package> --projects a,b|--all --dry-run, then the same with --yes --plan <id> instead of --dry-run", opts.output)
		}
		runUpdate(rootDir, packageName, opts)
	case "internal":
		opts, rest, err := parseOutputOptions(args[1:])
		opts = withNonTTYJSON(opts)
		exitOnArgError(err, opts)
		if len(rest) > 0 {
			exitWithError(fmt.Sprintf("unknown internal option %q", rest[0]), opts)
		}
		runInternal(rootDir, opts)
	default:
		// schema/version/help are handled before first-run; if we got
		// here with one of those, something's gone wrong with the
		// dispatch above. Otherwise, unknown command.
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n\n", args[0])
		printHelp()
		os.Exit(1)
	}
}

// isDesktopServeInvocation recognizes the private native-app transport. It is
// intentionally exact so this mode cannot be combined with public CLI flags.
func isDesktopServeInvocation(args []string) bool {
	return len(args) == 2 && args[0] == "desktop-serve" && args[1] == "--stdio"
}

// runDesktopServe starts without resolving the normal CLI root or first-run
// configuration. The host treats missing or malformed configuration as setup.
func runDesktopServe(ctx context.Context, input io.Reader, output, diagnostics io.Writer) error {
	envpath.Augment()
	host := desktophost.New(version)
	server := desktopprotocol.NewServer(host, input, output, diagnostics)
	return server.Serve(ctx)
}

// isTerminal reports whether f is connected to an interactive
// terminal. Used to decide whether to draw a Bubbletea picker or fall
// back to a clear error message in piped/scripted contexts.
func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// runConfigCommand handles `monogrove config <subcommand>`. Supported:
//
//	get-root          prints the saved root path (or empty if none)
//	set-root <path>   saves the given path to config (validates first)
//	path              prints the on-disk config file path
//	show              prints the full config as JSON
//
// Kept deliberately small — power users can also edit the JSON file
// directly. The `path` subcommand is what they need to find it.
func runConfigCommand(args []string) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "Usage: monogrove config <get-root|set-root|path|show> [args...]")
		os.Exit(1)
	}
	switch args[0] {
	case "get-root":
		cfg, err := config.Load()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		if cfg == nil {
			return // empty output, exit 0 — easy to test in scripts
		}
		fmt.Println(cfg.RootPath)
	case "set-root":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "Usage: monogrove config set-root <path>")
			os.Exit(1)
		}
		expanded, err := expandHome(args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		abs, err := filepath.Abs(expanded)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		info, err := os.Stat(abs)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		if !info.IsDir() {
			fmt.Fprintf(os.Stderr, "Error: %s is not a directory\n", abs)
			os.Exit(1)
		}
		if err := config.Save(&config.Config{RootPath: abs}); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Saved root: %s\n", abs)
	case "path":
		p, err := config.Path()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		fmt.Println(p)
	case "show":
		cfg, err := config.Load()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		if cfg == nil {
			fmt.Println("{}")
			return
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(cfg)
	default:
		fmt.Fprintf(os.Stderr, "Unknown config subcommand: %s\n", args[0])
		fmt.Fprintln(os.Stderr, "Usage: monogrove config <get-root|set-root|path|show>")
		os.Exit(1)
	}
}

// runTUI starts the interactive terminal UI. Loops if the user presses
// `r` mid-session to change the workspace root: the TUI quits, we run
// the first-run picker, save the new root, and re-enter with a fresh
// TUI scoped to it. This avoids the complexity of in-place re-scoping
// (resetting scanner, registry cache, advisories, filters, cursors).
func runTUI(rootDir string) {
	// Resolve Lipgloss's renderer after the terminal process owns its final PTY.
	// This preserves NO_COLOR while preventing capable terminals such as
	// Ghostty from being cached as monochrome during package initialization.
	tui.ConfigureColorProfile()

	for {
		p := tea.NewProgram(
			tui.NewModel(rootDir),
			tea.WithAltScreen(),       // Full-screen mode
			tea.WithMouseCellMotion(), // Enable mouse support
		)

		final, err := p.Run()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error running Monogrove: %v\n", err)
			os.Exit(1)
		}

		// Bubbletea returns the final model as a tea.Model interface;
		// type-assert to read TUI-specific state (the change-root flag).
		fm, ok := final.(tui.Model)
		if !ok || !fm.RequestRootChange {
			return
		}

		// User asked to change root. Run the picker (which also
		// persists to config), then loop with the new path.
		picked, err := firstrun.Run()
		if err != nil {
			// User cancelled the picker — exit gracefully.
			if err == firstrun.ErrQuit {
				return
			}
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		rootDir = picked
	}
}

// runScan does a quick scan and prints summary stats.
func runScan(rootDir string, opts outputOptions) {
	if !opts.json {
		fmt.Printf("Scanning %s...\n", rootDir)
	}

	s := scanner.New(rootDir)
	result, err := s.Scan()
	if err != nil {
		exitWithError(err.Error(), opts)
	}

	if opts.json {
		if err := writeJSON(os.Stdout, newScanResponse(result), opts); err != nil {
			exitWithError(fmt.Sprintf("encoding scan JSON: %v", err), opts)
		}
		return
	}

	fmt.Printf("\nFound %d projects with %d unique dependencies (scanned in %dms)\n",
		len(result.Projects), result.UniqueDeps, result.ScanTimeMs)

	for _, p := range result.Projects {
		fmt.Printf("  %-30s %d deps (%s)\n", p.Name, len(p.Dependencies), p.PackageManager)
	}
}

// runOutdated scans, fetches registry data, and shows all outdated packages.
func runOutdated(rootDir string, opts outputOptions) {
	loaded := scanAndFetch(rootDir, opts.json)
	result := loaded.Scan

	spreads := analyzer.BuildPackageSpreads(result)

	if opts.json {
		out := newPackageSpreadResponses(filterPackageSpreads(spreads, func(spread analyzer.PackageSpread) bool {
			return spread.WorstSeverity > scanner.Current
		}))
		if err := writeJSON(os.Stdout, out, opts); err != nil {
			exitWithError(fmt.Sprintf("encoding outdated JSON: %v", err), opts)
		}
		return
	}

	// Human-readable output
	outdatedCount := 0
	for _, spread := range spreads {
		if spread.WorstSeverity <= scanner.Current {
			continue
		}
		outdatedCount++
		severityLabel := strings.ToUpper(spread.WorstSeverity.String())
		fmt.Printf("  [%s] %-30s latest: %-10s (%d projects)\n",
			severityLabel, spread.Name, spread.LatestVersion, spread.ProjectCount)
	}

	if outdatedCount == 0 {
		fmt.Println("No outdated packages found. Check whether any projects were skipped.")
	} else {
		fmt.Printf("\n%d outdated packages found.\n", outdatedCount)
	}
}

// runCheck shows the dependency status for a single project.
func runCheck(rootDir string, projectName string, opts outputOptions) {
	loaded := scanAndFetch(rootDir, opts.json)
	result := loaded.Scan

	// Find the project
	for _, p := range result.Projects {
		if p.Name == projectName {
			if opts.json {
				if err := writeJSON(os.Stdout, newCheckResponse(p), opts); err != nil {
					exitWithError(fmt.Sprintf("encoding check JSON: %v", err), opts)
				}
				return
			}
			health := p.HealthSummary()
			fmt.Printf("%s (%s): %d dependencies\n\n", p.Name, p.PackageManager, len(p.Dependencies))
			for _, gap := range scanner.Gaps(loaded.Coverage) {
				if gap.Project != p.Name {
					continue
				}
				extent := "Not fully checked"
				if gap.Status == scanner.CoverageMissing {
					extent = "Not checked"
				}
				fmt.Printf("  %s for security problems. %s.\n\n", extent, gap.Reason)
			}

			for severity, count := range health {
				if count > 0 {
					fmt.Printf("  %-10s %d\n", severity, count)
				}
			}

			// Show outdated deps
			fmt.Println()
			for _, dep := range p.Dependencies {
				if dep.Severity > scanner.Current && dep.Latest != "" {
					fmt.Printf("  [%s] %-30s %s → %s\n",
						strings.ToUpper(dep.Severity.String()),
						dep.Name, dep.Current, dep.Latest)
				}
			}
			return
		}
	}

	exitWithError(fmt.Sprintf("project %q not found in %s", projectName, rootDir), opts)
}

type updateOptions struct {
	planID         string
	strategy       desktop.UpdateStrategy
	all            bool
	yes            bool
	dryRun         bool
	projects       []string
	payloadPackage string
	output         outputOptions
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
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--plan", "--strategy":
			if i+1 >= len(args) {
				return opts, fmt.Errorf("%s requires a value", arg)
			}
			i++
			if arg == "--plan" {
				opts.planID = args[i]
			} else {
				opts.strategy = desktop.UpdateStrategy(args[i])
			}
		case "--all":
			opts.all = true
		case "--yes", "-y":
			opts.yes = true
		case "--dry-run":
			opts.dryRun = true
		case "--payload-json":
			if i+1 >= len(args) {
				return opts, fmt.Errorf("--payload-json requires a JSON object")
			}
			i++
			if err := opts.applyPayload(strings.NewReader(args[i])); err != nil {
				return opts, err
			}
		case "--payload-stdin":
			if err := opts.applyPayload(os.Stdin); err != nil {
				return opts, err
			}
		case "--projects":
			if i+1 >= len(args) {
				return opts, fmt.Errorf("--projects requires a comma-separated value")
			}
			i++
			opts.projects = splitCSV(args[i])
		case "--json":
			opts.output.json = true
		case "--ndjson":
			opts.output.json = true
			opts.output.ndjson = true
		case "--fields":
			if i+1 >= len(args) {
				return opts, fmt.Errorf("--fields requires a comma-separated value")
			}
			i++
			opts.output.fields = splitCSV(args[i])
		case "--limit":
			if i+1 >= len(args) {
				return opts, fmt.Errorf("--limit requires a number")
			}
			i++
			parsed, err := parseLimit(args[i])
			if err != nil {
				return opts, err
			}
			opts.output.limit = parsed
		default:
			switch {
			case strings.HasPrefix(arg, "--projects="):
				opts.projects = splitCSV(strings.TrimPrefix(arg, "--projects="))
			case strings.HasPrefix(arg, "--fields="):
				opts.output.fields = splitCSV(strings.TrimPrefix(arg, "--fields="))
			case strings.HasPrefix(arg, "--limit="):
				parsed, err := parseLimit(strings.TrimPrefix(arg, "--limit="))
				if err != nil {
					return opts, err
				}
				opts.output.limit = parsed
			default:
				return opts, fmt.Errorf("unknown update option %q", arg)
			}
		}
	}
	if opts.strategy != "" && opts.strategy != desktop.StrategyLatest && opts.strategy != desktop.StrategyNextMajor && opts.strategy != desktop.StrategyCurrentRange && opts.strategy != desktop.StrategySecurity {
		return opts, fmt.Errorf("unknown update strategy %q", opts.strategy)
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

func (opts *updateOptions) applyPayload(reader io.Reader) error {
	var payload updatePayload
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return fmt.Errorf("invalid update payload: %w", err)
	}
	opts.planID = payload.PlanID
	opts.strategy = payload.Strategy
	if payload.Package != "" {
		opts.payloadPackage = payload.Package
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

func parseLimit(value string) (int, error) {
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 0 {
		return 0, fmt.Errorf("--limit must be a non-negative integer")
	}
	return parsed, nil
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

// runUpdate updates a specific package across all projects (or one project).
func runUpdate(rootDir string, packageName string, opts updateOptions) {
	if !opts.yes && !opts.dryRun {
		exitWithError("refusing to change projects without confirmation; run --dry-run to review, then --yes --plan ID to apply", opts.output)
	}
	if err := updater.ValidatePackageName(packageName); err != nil {
		exitWithError(err.Error(), opts.output)
	}
	service := desktop.NewService(rootDir)
	ctx := context.Background()
	req := desktop.UpdateRequest{Package: packageName, Projects: opts.projects, Strategy: opts.strategy, PlanID: opts.planID}
	if !opts.dryRun {
		if opts.planID == "" {
			exitWithError("execution requires --plan ID from a reviewed dry run", opts.output)
		}
		run, err := service.RunSavedPlan(ctx, req, nil)
		if err != nil {
			exitWithError(err.Error(), opts.output)
		}
		if opts.output.json {
			if err = writeJSON(os.Stdout, run, opts.output); err != nil {
				exitWithError(err.Error(), opts.output)
			}
		} else {
			for _, target := range run.Projects {
				fmt.Printf("%s: success=%t %s\n", target.Project, target.Success, target.Error)
			}
		}
		for _, target := range run.Projects {
			if !target.Success {
				os.Exit(1)
			}
		}
		return
	}
	if len(req.Projects) == 0 && !opts.all {
		exitWithError("select --projects or --all explicitly for the dry run", opts.output)
	}
	if _, err := service.Load(ctx, opts.projects, nil); err != nil {
		exitWithError(err.Error(), opts.output)
	}
	plan, err := service.DryRunUpdate(ctx, req)
	if err != nil {
		exitWithError(err.Error(), opts.output)
	}
	if err = service.SaveReviewedPlan(plan.PlanID); err != nil {
		exitWithError(err.Error(), opts.output)
	}
	if opts.output.json {
		if err = writeJSON(os.Stdout, plan, opts.output); err != nil {
			exitWithError(err.Error(), opts.output)
		}
	} else {
		for _, target := range plan.Projects {
			fmt.Printf("%s: %s\n", target.Project, target.Command)
		}
		fmt.Printf("Reviewed plan: %s\nPackage-manager lifecycle scripts may run. Run with --yes --plan %s and the same projects and strategy to apply.\n", plan.PlanID, plan.PlanID)
	}
}

// runInternal shows the packages the scanned projects publish and use.
func runInternal(rootDir string, opts outputOptions) {
	loaded := scanAndFetch(rootDir, opts.json)
	result := loaded.Scan
	spreads := analyzer.BuildPackageSpreads(result)

	internal := filterPackageSpreads(spreads, func(spread analyzer.PackageSpread) bool {
		return spread.IsInternal
	})
	if opts.json {
		if err := writeJSON(os.Stdout, newPackageSpreadResponses(internal), opts); err != nil {
			exitWithError(fmt.Sprintf("encoding internal JSON: %v", err), opts)
		}
		return
	}

	found := false
	for _, spread := range internal {
		found = true
		fmt.Printf("  %-30s latest: %-10s (%d projects)\n",
			spread.Name, spread.LatestVersion, spread.ProjectCount)
		for _, vu := range spread.VersionSpread {
			fmt.Printf("    %-10s  %d projects  [%s]\n",
				vu.Version, len(vu.Projects), vu.Severity)
		}
		fmt.Println()
	}

	if !found {
		fmt.Println("None of these projects use a package that another one publishes.")
	}
}

// scanAndFetch is a helper that runs both scan + registry fetch.
// Used by the non-interactive CLI commands.
func scanAndFetch(rootDir string, quiet bool) *groveapp.LoadResult {
	if !quiet {
		fmt.Fprintf(os.Stderr, "Scanning %s...\n", rootDir)
	}
	reg := registry.New(registry.WithNPMConfigFromRoot(rootDir))
	adv := advisory.New()
	ctx := context.Background()
	loadResult, err := groveapp.Load(ctx, rootDir, reg, adv, nil, func(done, total int) {
		if !quiet {
			fmt.Fprintf(os.Stderr, "\rFetching: %d/%d packages", done, total)
		}
	})
	if err != nil {
		exitWithError(fmt.Sprintf("loading data: %v", err), outputOptions{json: quiet})
	}
	if !quiet {
		fmt.Fprintln(os.Stderr) // New line after progress
	}
	writeLoadDiagnostics(os.Stderr, loadResult)

	return loadResult
}

// writeLoadDiagnostics keeps failures and intentional privacy skips distinct.
// In particular, a configured npm token means package names may be private;
// those names are deliberately not sent to OSV and must not be described as a
// failed request. Reasons are aggregated so stderr never reveals package names.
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

// safeAdvisorySkipReason maps only registry-owned sentinel errors to user
// facing text. Treating an arbitrary error string as safe could accidentally
// place a package name or registry URL on stderr after a future refactor.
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

// printHelp shows usage information.
func printHelp() {
	fmt.Print(helpText())
}

func helpText() string {
	return fmt.Sprintf(`Monogrove %s: find and update outdated and vulnerable npm packages

Usage:
  monogrove                    Open the terminal app
  monogrove scan [--json]      Scan projects and show summary
  monogrove outdated [--json]  Show all outdated dependencies
  monogrove check <project> [--json]  Check a single project
  monogrove update <pkg> --projects a,b --dry-run [--json]  Preview updates for selected projects
  monogrove update <pkg> --all --dry-run       Preview updates for all outdated projects
  monogrove update <pkg> --projects a,b --plan <id> --yes  Run a reviewed plan
  monogrove update --payload-stdin --dry-run   Read update JSON payload from stdin
  monogrove review --projects a,b --refresh --json  Review security findings and upgrades
  monogrove investigate <pkg> --projects a,b --json Print an upgrade investigation prompt
  monogrove defer <pkg> <version> --projects a --yes [--restore]
  monogrove advisory-permission <pkg> allow|revoke --yes
  monogrove internal [--json]         Show packages your own projects publish
  monogrove schema --json             Show machine-readable command schema
  monogrove help               Show this help
  monogrove version            Show version

Projects folder:
  --root <path>           Folder containing your projects (overrides saved setting)
  MONOGROVE_ROOT=<path>   Same via environment variable (--root wins)
  Examples:
    monogrove --root ~/work
    monogrove --root=/srv/monorepo outdated --json
    MONOGROVE_ROOT=~/oss monogrove

Read/JSON flags:
  --json                  Output JSON
  --ndjson                Output newline-delimited JSON for lists
  --fields name,count     Keep only listed top-level fields
  --limit 20              Limit list output

Update payload:
  {"package":"typescript","projects":["web","docs"],"dryRun":true}

`, version)
}
