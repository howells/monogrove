package scanner

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"sync"
)

// SettingsFiles say which registries a package manager uses. Those in the
// folders above a project can apply to it too.
var SettingsFiles = []string{".npmrc", ".yarnrc", ".yarnrc.yml", "bunfig.toml", "pnpm-workspace.yaml"}

// DependencyFiles are the files in a project that decide what a package manager
// installs, and from where.
var DependencyFiles = append([]string{
	"package.json", "package-lock.json", "npm-shrinkwrap.json", "pnpm-lock.yaml", "yarn.lock", "bun.lock", "bun.lockb",
	".pnpmfile.cjs", ".pnpmfile.mjs",
}, SettingsFiles...)

// AbsentInput stands for the hash of a file that doesn't exist.
const AbsentInput = "absent"

// InputHash is the hash that ScanResult.Inputs holds.
func InputHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// inputHashes reads files and remembers a hash of each.
type inputHashes struct {
	read func(string) ([]byte, error)
	mu   sync.Mutex
	sums map[string]string
}

func (h *inputHashes) readFile(path string) ([]byte, error) {
	data, err := h.read(path)
	sum := InputHash(data)
	if errors.Is(err, fs.ErrNotExist) {
		sum = AbsentInput
	} else if err != nil {
		return nil, err
	}
	h.mu.Lock()
	h.sums[path] = sum
	h.mu.Unlock()
	return data, err
}

// addProject remembers the files that decide what a project installs and that
// the scan itself had no need to read.
func (h *inputHashes) addProject(root, dir string) {
	for _, folder := range FoldersDownTo(root, dir) {
		names := SettingsFiles
		if folder == dir {
			names = DependencyFiles
		}
		for _, name := range names {
			path := filepath.Join(folder, name)
			h.mu.Lock()
			_, known := h.sums[path]
			h.mu.Unlock()
			if !known {
				_, _ = h.readFile(path) // planning an update reports a file it can't read
			}
		}
	}
}

// FoldersDownTo lists root, the folders between it and dir, and dir. It is only
// dir when that isn't inside root.
func FoldersDownTo(root, dir string) []string {
	folders := []string{dir}
	below, err := filepath.Rel(root, dir)
	if root == "" || err != nil || !filepath.IsLocal(below) {
		return folders
	}
	for folder := dir; folder != filepath.Clean(root); {
		folder = filepath.Dir(folder)
		folders = append(folders, folder)
	}
	slices.Reverse(folders)
	return folders
}
