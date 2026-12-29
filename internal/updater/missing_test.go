package updater

import (
	"context"
	"strings"
	"testing"
)

func TestMissingPackageManagerError_KnownWithCommand(t *testing.T) {
	got := MissingPackageManagerError("pnpm")
	if !strings.Contains(got, "pnpm") {
		t.Errorf("expected message to name the PM, got %q", got)
	}
	if !strings.Contains(got, "corepack enable pnpm") {
		t.Errorf("expected install command in message, got %q", got)
	}
	if !strings.Contains(got, "https://pnpm.io") {
		t.Errorf("expected URL in message, got %q", got)
	}
}

func TestMissingPackageManagerError_KnownWithoutCommand(t *testing.T) {
	got := MissingPackageManagerError("npm")
	if !strings.Contains(got, "npm") {
		t.Errorf("expected message to name the PM, got %q", got)
	}
	if !strings.Contains(got, "nodejs.org") {
		t.Errorf("expected install URL for npm, got %q", got)
	}
}

func TestMissingPackageManagerError_Unknown(t *testing.T) {
	got := MissingPackageManagerError("whatever-pm")
	if !strings.Contains(got, "whatever-pm") {
		t.Errorf("expected message to name the unknown PM, got %q", got)
	}
	if !strings.Contains(got, "PATH") {
		t.Errorf("expected PATH mention in fallback, got %q", got)
	}
}

func TestRunUpdate_MissingBinaryReturnsFriendlyError(t *testing.T) {
	cmd := Command{Name: "pnpm-totally-not-installed-12345", Args: []string{"add", "lodash"}}
	result := RunUpdate(context.Background(), t.TempDir(), cmd, nil)

	if result.Success {
		t.Fatal("expected failure for missing binary")
	}
	if result.Error == "" {
		t.Fatal("expected non-empty error message")
	}
	// Must NOT be the raw exec error.
	if strings.Contains(result.Error, "executable file not found") {
		t.Errorf("got raw exec error, expected friendly message: %q", result.Error)
	}
}
