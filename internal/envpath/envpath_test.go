package envpath

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAugmentPrependsExistingDirOnce(t *testing.T) {
	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	if err := os.Mkdir(binDir, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("HOME", tmp)

	// Drop our own candidate in via a path the augmenter checks.
	// On both darwin/linux, ~/.local/bin is in the candidate list.
	localBin := filepath.Join(tmp, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		t.Fatal(err)
	}

	Augment()

	got := os.Getenv("PATH")
	if !strings.Contains(got, localBin) {
		t.Errorf("expected PATH to contain %q, got %q", localBin, got)
	}

	// Calling again must not duplicate.
	Augment()
	got2 := os.Getenv("PATH")
	if strings.Count(got2, localBin) != 1 {
		t.Errorf("expected %q to appear exactly once, got %q", localBin, got2)
	}
}

func TestAugmentSkipsMissingDirs(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("HOME", tmp) // empty home, so no candidate dirs exist

	before := os.Getenv("PATH")
	Augment()
	after := os.Getenv("PATH")

	// On a system without Homebrew, /opt/homebrew/bin shouldn't appear.
	if strings.Contains(after, "/opt/homebrew/bin") {
		// Allowed only if the test host actually has it.
		if _, err := os.Stat("/opt/homebrew/bin"); err != nil {
			t.Errorf("PATH gained nonexistent /opt/homebrew/bin: before=%q after=%q", before, after)
		}
	}
}
