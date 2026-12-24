// Package updater runs package manager commands to update dependencies
// within projects. It detects which package manager a project uses
// and runs the appropriate update command.
//
// This is the "write" side of Monogrove — everything else is read-only.
// Updates are always confirmed before execution.
package updater

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/howells/monogrove/internal/scanner"
)

var packageNamePattern = regexp.MustCompile(`^(?:@[A-Za-z0-9][A-Za-z0-9._~-]*/)?[A-Za-z0-9][A-Za-z0-9._~-]*$`)

const maxCapturedOutputBytes = 16 * 1024

// Command is an executable plus arguments. Keeping argv structured avoids the
// "build a shell string, then split it" trap.
type Command struct {
	Name string
	Args []string
}

// String returns a display form for confirmation dialogs and logs.
func (c Command) String() string {
	if len(c.Args) == 0 {
		return c.Name
	}
	return c.Name + " " + strings.Join(c.Args, " ")
}

// UpdateResult holds the outcome of running an update command.
type UpdateResult struct {
	Project    string // Project name
	Package    string // Package that was updated
	OldVersion string // Version before update
	NewVersion string // Version after update (from registry)
	Command    string // The command that was run
	Output     string // stdout + stderr from the command
	Success    bool   // Whether the command exited with code 0
	Error      string // Error message if it failed

	// OutputTruncated reports that Output contains only the retained prefix.
	// MutationApplied reports that a file mutation completed before a later
	// step failed. OutcomeUnknown tells callers not to infer rollback or a
	// clean pre-update state from a failed/cancelled command.
	OutputTruncated bool
	MutationApplied bool
	OutcomeUnknown  bool

	// MissingPackageManager carries the package-manager name (e.g. "pnpm")
	// when the failure was a missing binary on PATH, otherwise empty.
	// This lets the UI collapse identical missing-PM failures into a single
	// banner instead of repeating the same error across every project card.
	MissingPackageManager string
}

// ValidatePackageName applies a conservative npm package name check before a
// package name is used as a package-manager argument.
func ValidatePackageName(packageName string) error {
	if !packageNamePattern.MatchString(packageName) ||
		strings.HasPrefix(packageName, ".") ||
		strings.HasPrefix(packageName, "_") ||
		strings.HasPrefix(packageName, "-") ||
		strings.Contains(packageName, "..") {
		return fmt.Errorf("invalid package name %q", packageName)
	}
	return nil
}

// BuildUpdateCommand creates the argv for updating a single package in a
// project. It doesn't run it — just builds structured command arguments.
func BuildUpdateCommand(pm scanner.PackageManager, packageName string) (Command, error) {
	return BuildUpdateCommandForDependency(pm, scanner.Production, packageName, "latest")
}

// BuildUpdateCommandForDependency creates an update command that preserves
// whether the package lives in dependencies or devDependencies, and targets
// an explicit version (use "latest" for the dist-tag, or a specific version
// like "5.6.3").
func BuildUpdateCommandForDependency(pm scanner.PackageManager, kind scanner.DependencyKind, packageName string, targetVersion string) (Command, error) {
	if err := ValidatePackageName(packageName); err != nil {
		return Command{}, err
	}
	return BuildUpdateCommandForDependencySpec(pm, kind, packageName, "", targetVersion)
}

// BuildUpdateCommandForDependencySpec creates an update command for a manifest
// dependency. When registryName differs from packageName, the dependency is an
// npm alias and the install spec must preserve that alias relationship.
func BuildUpdateCommandForDependencySpec(pm scanner.PackageManager, kind scanner.DependencyKind, packageName string, registryName string, targetVersion string) (Command, error) {
	if err := ValidatePackageName(packageName); err != nil {
		return Command{}, err
	}
	if registryName != "" {
		if err := ValidatePackageName(registryName); err != nil {
			return Command{}, err
		}
	}

	if targetVersion == "" {
		targetVersion = "latest"
	}
	if strings.ContainsAny(targetVersion, " \t\r\n") {
		return Command{}, fmt.Errorf("invalid target version %q", targetVersion)
	}
	target := packageName + "@" + targetVersion
	if registryName != "" && registryName != packageName {
		target = packageName + "@npm:" + registryName + "@" + targetVersion
	}

	if kind == scanner.Optional || kind == scanner.Peer {
		if pm != scanner.NPM && pm != scanner.PNPM {
			return Command{}, fmt.Errorf("optional and peer updates support npm and pnpm")
		}
		flag := "--save-optional"
		if kind == scanner.Peer {
			flag = "--save-peer"
		}
		verb := "install"
		binary := "npm"
		if pm == scanner.PNPM {
			verb = "add"
			binary = "pnpm"
		}
		return Command{Name: binary, Args: []string{verb, flag, target}}, nil
	}
	// Each package manager has a slightly different update syntax.
	switch pm {
	case scanner.PNPM:
		if kind == scanner.Dev {
			return Command{Name: "pnpm", Args: []string{"add", "-D", target}}, nil
		}
		return Command{Name: "pnpm", Args: []string{"add", target}}, nil
	case scanner.Yarn:
		if kind == scanner.Dev {
			return Command{Name: "yarn", Args: []string{"add", "-D", target}}, nil
		}
		return Command{Name: "yarn", Args: []string{"add", target}}, nil
	case scanner.Bun:
		if kind == scanner.Dev {
			return Command{Name: "bun", Args: []string{"add", "-d", target}}, nil
		}
		return Command{Name: "bun", Args: []string{"add", target}}, nil
	default: // NPM
		if kind == scanner.Dev {
			return Command{Name: "npm", Args: []string{"install", "--save-dev", target}}, nil
		}
		return Command{Name: "npm", Args: []string{"install", target}}, nil
	}
}

// BuildUpdateAllCommand creates the command to update all dependencies
// in a project. This runs the package manager's built-in update command.
func BuildUpdateAllCommand(pm scanner.PackageManager) Command {
	switch pm {
	case scanner.PNPM:
		return Command{Name: "pnpm", Args: []string{"update", "--latest"}}
	case scanner.Yarn:
		return Command{Name: "yarn", Args: []string{"upgrade", "--latest"}}
	case scanner.Bun:
		return Command{Name: "bun", Args: []string{"update"}}
	default:
		return Command{Name: "npm", Args: []string{"update"}}
	}
}

// RunUpdate executes an update command in a project directory.
//
// ctx is for cancellation (if the user presses Ctrl+C during the update).
// projectPath is the absolute path to the project directory.
// command is the structured command to run (from BuildUpdateCommand).
//
// The process is placed in its own group so context cancellation can terminate
// package-manager descendants as well as the direct child.
func RunUpdate(ctx context.Context, projectPath string, command Command) *UpdateResult {
	return runUpdateValidated(ctx, projectPath, command, nil)
}

// runUpdateValidated executes an update after calling validate immediately
// before process creation. Desktop callers use this to close the gap between
// dry-run review and mutation; CLI/TUI callers retain RunUpdate's public API.
func runUpdateValidated(ctx context.Context, projectPath string, command Command, validate func() error) *UpdateResult {
	result := &UpdateResult{
		Command: command.String(),
	}

	if err := ctx.Err(); err != nil {
		result.Error = err.Error()
		return result
	}
	if command.Name == "" {
		result.Error = "empty command name"
		return result
	}

	// Preflight: confirm the package manager is on $PATH before spawning.
	// Without this, GUI launches with a stripped PATH surface a useless
	// "executable file not found" 93 times in a row.
	if _, err := exec.LookPath(command.Name); err != nil {
		result.Error = MissingPackageManagerError(command.Name)
		result.MissingPackageManager = command.Name
		return result
	}

	cmd := exec.Command(command.Name, command.Args...)
	configureProcessGroup(cmd)

	// Set the working directory to the project
	cmd.Dir = projectPath

	output := newLimitedOutput(maxCapturedOutputBytes)
	cmd.Stdout = output
	cmd.Stderr = output

	if validate != nil {
		if err := validate(); err != nil {
			result.Error = err.Error()
			return result
		}
	}
	if err := ctx.Err(); err != nil {
		result.Error = err.Error()
		return result
	}
	if err := cmd.Start(); err != nil {
		result.Error = err.Error()
		return result
	}

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	var err error
	select {
	case err = <-waitCh:
	case <-ctx.Done():
		result.OutcomeUnknown = true
		terminateProcessGroup(cmd)
		err = waitForProcessGroupExit(cmd, waitCh)
		result.Error = ctx.Err().Error()
	}

	result.Output, result.OutputTruncated = output.Result()
	if result.Error != "" {
		result.Success = false
		return result
	}
	if err != nil {
		result.Error = err.Error()
		result.Success = false
	} else {
		result.Success = true
	}

	return result
}

// RunUpdateValidated is the desktop mutation seam. Validation is performed
// immediately before the package-manager process is started.
func RunUpdateValidated(ctx context.Context, projectPath string, command Command, validate func() error) *UpdateResult {
	return runUpdateValidated(ctx, projectPath, command, validate)
}

type limitedOutput struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	maxBytes  int
	truncated bool
}

func newLimitedOutput(maxBytes int) *limitedOutput {
	return &limitedOutput{maxBytes: maxBytes}
}

func (w *limitedOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	originalLen := len(p)
	remaining := w.maxBytes - w.buf.Len()
	if remaining <= 0 {
		w.truncated = w.truncated || originalLen > 0
		return originalLen, nil
	}
	if len(p) > remaining {
		p = p[:remaining]
		w.truncated = true
	}
	_, _ = w.buf.Write(p)
	return originalLen, nil
}

func (w *limitedOutput) Result() (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	output := w.buf.String()
	if w.truncated {
		output += "\n... output truncated ..."
	}
	return output, w.truncated
}

func waitForProcessGroupExit(cmd *exec.Cmd, waitCh <-chan error) error {
	deadline := time.NewTimer(processTerminationGracePeriod)
	defer deadline.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()

	var (
		waitErr  error
		waitDone bool
	)
	for processGroupAlive(cmd) {
		select {
		case waitErr = <-waitCh:
			waitDone = true
		case <-ticker.C:
		case <-deadline.C:
			killProcessGroup(cmd)
			if waitDone {
				return waitErr
			}
			return <-waitCh
		}
	}
	if !waitDone {
		waitErr = <-waitCh
	}
	return waitErr
}

func truncateOutput(output string, maxBytes int) string {
	if maxBytes <= 0 || len(output) <= maxBytes {
		return output
	}
	return output[:maxBytes] + "\n... output truncated ..."
}
