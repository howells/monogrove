package updater

import "fmt"

// installHint says how to install a package manager that isn't on $PATH. The URL
// covers machines where the command doesn't apply.
type installHint struct {
	command string // empty if no canonical one-liner
	url     string
}

// pmHints has the install hint for each supported package manager.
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

// MissingPackageManagerError explains how to install a package manager that
// exec.LookPath can't find. An unknown one gets a general message.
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
