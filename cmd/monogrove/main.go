// Command monogrove finds outdated and vulnerable npm packages across
// JavaScript projects. With no arguments it opens the terminal app.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/howells/monogrove/internal/config"
	"github.com/howells/monogrove/internal/desktophost"
	"github.com/howells/monogrove/internal/desktopprotocol"
	"github.com/howells/monogrove/internal/envpath"
	"github.com/howells/monogrove/internal/tui"
	"github.com/howells/monogrove/internal/tui/firstrun"
)

// version is set at build time:
//
//	go build -ldflags "-X main.version=1.0.0"
var version = "dev"

// folderCommands are the commands that work on a projects folder. The others
// are in main, because they must also work before a folder is chosen.
var folderCommands = map[string]func(rootDir string, args []string){
	"projects":            runProjects,
	"star":                runStar,
	"ignore":              runIgnore,
	"scan":                runScan,
	"outdated":            runOutdated,
	"check":               runCheck,
	"internal":            runInternal,
	"review":              runReview,
	"prompt":              runPrompt,
	"defer":               runDefer,
	"advisory-permission": runAdvisoryPermission,
	"update":              runUpdateCommand,
}

func main() {
	args := os.Args[1:]
	if isDesktopServeInvocation(args) {
		// If the Mac app dies, writing to it must fail rather than kill the helper,
		// which still has to stop any package manager it started.
		signal.Ignore(syscall.SIGPIPE)
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		defer stop()
		if err := runDesktopServe(ctx, os.Stdin, os.Stdout, os.Stderr); err != nil {
			fmt.Fprintln(os.Stderr, "desktop helper stopped")
			os.Exit(1)
		}
		return
	}

	// Remove --root first so the commands don't have to know about it.
	rootFlag, args, err := takeRoot(args)
	exitOnUsageError(err, errorOptions(args))

	if len(args) == 0 {
		runTUI(chooseRoot(rootFlag, args))
		return
	}
	command, args := args[0], args[1:]
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		command = "help"
	}
	switch command {
	case "version", "--version", "-v":
		exitOnUsageError(checkArguments(args, 0, "monogrove version"), errorOptions(args))
		fmt.Printf("Monogrove %s\n", version)
		return
	case "help", "--help", "-h":
		runHelp(args)
		return
	case "schema":
		runSchema(args)
		return
	case "config":
		err := runConfig(os.Stdout, args)
		if errors.Is(err, errConfigUsage) {
			exitWithUsage(err.Error(), errorOptions(args))
		}
		exitOnError(err, errorOptions(args))
		return
	}

	run, ok := folderCommands[command]
	if !ok {
		exitWithUsage(fmt.Sprintf("unknown command %q; run monogrove help to list them", command), errorOptions(args))
	}
	run(chooseRoot(rootFlag, args), args)
}

// chooseRoot returns the projects folder, and asks for one if none is set.
// Nobody can answer when output is JSON or piped, so those cases get an error.
func chooseRoot(flag string, args []string) string {
	opts := errorOptions(args)
	root, err := findRoot(flag)
	exitOnError(err, opts)
	if root != "" {
		return root
	}
	if opts.json || !isTerminal(os.Stdin) {
		exitWithUsage("Monogrove has no projects folder set. Run `monogrove` in a terminal to choose one, or set MONOGROVE_ROOT.", opts)
	}
	picked, err := firstrun.Run()
	exitOnError(err, opts)
	return picked
}

// takeRoot removes `--root <path>` or `--root=<path>` from args and returns the
// path, which is empty if the flag isn't there.
func takeRoot(args []string) (string, []string, error) {
	root := ""
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		value, joined := strings.CutPrefix(args[i], "--root=")
		if !joined {
			if args[i] != "--root" {
				rest = append(rest, args[i])
				continue
			}
			var err error
			if value, err = flagValue(args[i:]); err != nil {
				return "", args, err
			}
			i++
		}
		if value == "" {
			return "", args, errors.New("--root requires a folder")
		}
		root = value
	}
	return root, rest, nil
}

// findRoot returns the absolute path of the projects folder. It comes from
// --root, then MONOGROVE_ROOT, then the saved setting, and is empty if none of
// them is set.
func findRoot(flag string) (string, error) {
	root := cmp.Or(flag, os.Getenv("MONOGROVE_ROOT"))
	if root == "" {
		cfg, err := config.Load()
		if err != nil {
			return "", err
		}
		if cfg == nil || cfg.RootPath == "" {
			return "", nil
		}
		root = cfg.RootPath
	}
	expanded, err := expandHome(root)
	if err != nil {
		return "", err
	}
	return filepath.Abs(expanded)
}

// expandHome replaces a leading `~` or `~/` with the user's home directory.
// `~user` is not supported.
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

// isDesktopServeInvocation recognizes the Mac app's private transport. The
// match is exact, so this mode can't be combined with public CLI flags.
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

// runTUI runs the terminal app. Pressing `r` quits it, shows the folder picker
// and starts a new one for the chosen folder. Restarting avoids resetting the
// scanner, registry cache, advisories, filters and cursors by hand.
func runTUI(rootDir string) {
	// Resolve Lipgloss's renderer after the terminal process owns its final PTY.
	// This preserves NO_COLOR while preventing capable terminals such as
	// Ghostty from being cached as monochrome during package initialization.
	tui.ConfigureColorProfile()

	// Closing the terminal window or killing Monogrove must also stop a package
	// manager it started. Ctrl-C arrives as a key press instead.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	for {
		model := tui.NewModel(ctx, rootDir)
		p := tea.NewProgram(model, tea.WithAltScreen(), tea.WithContext(ctx), tea.WithoutSignalHandler())

		final, err := p.Run()
		if ctx.Err() != nil {
			model.Wait()
			os.Exit(1)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error running Monogrove: %v\n", err)
			os.Exit(1)
		}

		// Run returns the final model, which says whether the user asked for
		// another folder.
		fm, ok := final.(tui.Model)
		if ok && fm.StoppedUpdate != "" {
			fmt.Fprintf(os.Stderr, "Update stopped: %s\n", fm.StoppedUpdate)
			os.Exit(1)
		}
		if !ok || !fm.RequestRootChange {
			return
		}

		// The picker also saves the new folder.
		picked, err := firstrun.Run()
		if err != nil {
			// User cancelled the picker.
			if err == firstrun.ErrQuit {
				return
			}
			exitOnError(err, outputOptions{})
		}
		rootDir = picked
	}
}

// quantity writes a number with the right form of its noun.
func quantity(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
