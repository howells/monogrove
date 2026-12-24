// Package envpath augments the process $PATH at startup so that package
// managers installed in user-specific or Homebrew locations are discoverable
// when Monogrove is launched as a GUI app.
//
// macOS GUI apps inherit a minimal PATH from launchd (/usr/bin:/bin:/usr/sbin:/sbin)
// and never see the user's shell config. Without this, exec.LookPath("pnpm")
// fails for every user who installed pnpm via Homebrew, the standalone
// installer, or corepack — which is most of them.
package envpath

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Augment prepends well-known package-manager and Homebrew directories to
// the process $PATH. Only existing directories are added, and duplicates
// are skipped. Safe to call multiple times.
func Augment() {
	candidates := candidatePaths()

	current := os.Getenv("PATH")
	existing := make(map[string]struct{}, 16)
	for _, p := range filepath.SplitList(current) {
		existing[p] = struct{}{}
	}

	var prepend []string
	for _, dir := range candidates {
		if dir == "" {
			continue
		}
		if _, seen := existing[dir]; seen {
			continue
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			continue
		}
		prepend = append(prepend, dir)
		existing[dir] = struct{}{}
	}

	if len(prepend) == 0 {
		return
	}

	parts := append(prepend, current)
	os.Setenv("PATH", strings.Join(parts, string(filepath.ListSeparator)))
}

func candidatePaths() []string {
	home, _ := os.UserHomeDir()

	switch runtime.GOOS {
	case "darwin":
		return []string{
			"/opt/homebrew/bin",                 // Apple Silicon Homebrew
			"/usr/local/bin",                    // Intel Homebrew + symlinks
			filepath.Join(home, "Library/pnpm"), // pnpm standalone (macOS)
			filepath.Join(home, ".bun/bin"),     // bun installer
			filepath.Join(home, ".volta/bin"),   // volta
			filepath.Join(home, ".yarn/bin"),    // yarn classic
			filepath.Join(home, ".local/bin"),   // common user-local bin
			filepath.Join(home, ".cargo/bin"),   // rust toolchain (rare PMs)
		}
	case "linux":
		return []string{
			"/usr/local/bin",
			filepath.Join(home, ".local/share/pnpm"),
			filepath.Join(home, ".local/bin"),
			filepath.Join(home, ".bun/bin"),
			filepath.Join(home, ".volta/bin"),
			filepath.Join(home, ".yarn/bin"),
			filepath.Join(home, ".cargo/bin"),
		}
	}
	return nil
}
