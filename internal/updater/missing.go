package updater

import "fmt"

// installHint is a per-package-manager install instruction shown when the
// binary isn't found on $PATH. Two pieces: a short install command (or empty
// if there isn't a clean one-liner) and a homepage URL with the canonical
// instructions.
//
// We keep both because:
//   - The command is what most users want to copy-paste.
//   - The URL is the source of truth if the command above changes upstream
//     or the user is on a platform where it doesn't apply (e.g. Windows).
type installHint struct {
	command string // empty if no canonical one-liner
	url     string
}

// pmCorepack is the standard hint for package managers that ship via
// corepack alongside Node. Used as a fallback when Node is the realistic
// prerequisite already in place.
var pmHints = map[string]installHint{
	"npm": {
		command: "",
		url:     "https://nodejs.org/",
	},
	"pnpm": {
		command: "corepack enable pnpm",
		url:     "https://pnpm.io/installation",
	},
	"yarn": {
		command: "corepack enable yarn",
		url:     "https://yarnpkg.com/getting-started/install",
	},
	"bun": {
		command: "curl -fsSL https://bun.sh/install | bash",
		url:     "https://bun.sh/",
	},
}

// MissingPackageManagerError formats a friendly error for the UI when
// exec.LookPath fails for a package-manager binary. Falls back to a generic
// message for any unknown PM so future additions don't crash silently.
func MissingPackageManagerError(name string) string {
	hint, known := pmHints[name]
	if !known {
		return fmt.Sprintf("%q isn't on your PATH. Install it and relaunch Monogrove.", name)
	}

	if hint.command != "" {
		return fmt.Sprintf(
			"%s isn't on your PATH.\nInstall it with: %s\nOr see %s",
			name, hint.command, hint.url,
		)
	}
	return fmt.Sprintf(
		"%s isn't on your PATH.\nSee %s for install instructions.",
		name, hint.url,
	)
}
