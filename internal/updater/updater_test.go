package updater

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/howells/monogrove/internal/scanner"
)

func TestBuildUpdateCommandReturnsStructuredArgv(t *testing.T) {
	t.Parallel()

	cmd, err := BuildUpdateCommand(scanner.NPM, "@howells/lint")
	if err != nil {
		t.Fatalf("BuildUpdateCommand returned error: %v", err)
	}

	if cmd.Name != "npm" {
		t.Fatalf("Name = %q, want npm", cmd.Name)
	}

	wantArgs := []string{"install", "@howells/lint@latest"}
	if len(cmd.Args) != len(wantArgs) {
		t.Fatalf("Args = %v, want %v", cmd.Args, wantArgs)
	}
	for i, want := range wantArgs {
		if cmd.Args[i] != want {
			t.Fatalf("Args[%d] = %q, want %q", i, cmd.Args[i], want)
		}
	}
}

func TestBuildUpdateCommandForDependencyPreservesDevDependencies(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		pm   scanner.PackageManager
		want string
	}{
		{name: "npm", pm: scanner.NPM, want: "npm install --save-dev typescript@latest"},
		{name: "pnpm", pm: scanner.PNPM, want: "pnpm add -D typescript@latest"},
		{name: "yarn", pm: scanner.Yarn, want: "yarn add -D typescript@latest"},
		{name: "bun", pm: scanner.Bun, want: "bun add -d typescript@latest"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd, err := BuildUpdateCommandForDependency(tt.pm, scanner.Dev, "typescript", "latest")
			if err != nil {
				t.Fatalf("BuildUpdateCommandForDependency returned error: %v", err)
			}
			if got := cmd.String(); got != tt.want {
				t.Fatalf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBuildUpdateCommandForDependencySpecPreservesNpmAlias(t *testing.T) {
	t.Parallel()

	cmd, err := BuildUpdateCommandForDependencySpec(scanner.PNPM, scanner.Production, "palette", "@acme/palette", "0.11.0")
	if err != nil {
		t.Fatalf("BuildUpdateCommandForDependencySpec returned error: %v", err)
	}
	if got := cmd.String(); got != "pnpm add palette@npm:@acme/palette@0.11.0" {
		t.Fatalf("String() = %q, want alias-preserving command", got)
	}
}

func TestBuildUpdateCommandRejectsArgumentInjection(t *testing.T) {
	t.Parallel()

	badNames := []string{
		"next --ignore-scripts",
		"-bad",
		"../escape",
		"@scope/pkg --flag",
		"",
	}

	for _, name := range badNames {
		if _, err := BuildUpdateCommand(scanner.NPM, name); err == nil {
			t.Fatalf("BuildUpdateCommand(%q) returned nil error", name)
		}
	}
}

func TestBuildUpdateAllCommand(t *testing.T) {
	t.Parallel()

	cmd := BuildUpdateAllCommand(scanner.PNPM)
	if got := cmd.String(); got != "pnpm update --latest" {
		t.Fatalf("String() = %q, want pnpm update --latest", got)
	}
}

func TestTruncateOutputBoundsCapturedOutput(t *testing.T) {
	t.Parallel()

	got := truncateOutput(strings.Repeat("x", 12), 5)
	if !strings.Contains(got, "output truncated") {
		t.Fatalf("truncateOutput did not mark truncation: %q", got)
	}
	if !strings.HasPrefix(got, "xxxxx") {
		t.Fatalf("truncateOutput prefix = %q, want five bytes", got)
	}
}

func TestRunUpdateStopsBeforeSpawnWhenContextIsCancelled(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "started")
	command := Command{Name: "/bin/sh", Args: []string{"-c", "touch \"$1\"", "sh", marker}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result := RunUpdate(ctx, dir, command)

	if result.Success {
		t.Fatal("cancelled update unexpectedly succeeded")
	}
	if !strings.Contains(result.Error, context.Canceled.Error()) {
		t.Fatalf("Error = %q, want context cancellation", result.Error)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("command started after cancellation; stat error = %v", err)
	}
}

func TestRunUpdateMarksCapturedOutputTruncation(t *testing.T) {
	dir := t.TempDir()
	command := Command{Name: "/bin/sh", Args: []string{"-c", "head -c 20000 /dev/zero | tr '\\0' x"}}

	result := RunUpdate(context.Background(), dir, command)

	if !result.Success {
		t.Fatalf("RunUpdate failed: %s", result.Error)
	}
	if !result.OutputTruncated {
		t.Fatal("OutputTruncated = false, want true")
	}
	if len(result.Output) > maxCapturedOutputBytes+len("\n... output truncated ...") {
		t.Fatalf("captured output length = %d, want bounded", len(result.Output))
	}
}
