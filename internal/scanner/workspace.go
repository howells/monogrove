package scanner

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"gopkg.in/yaml.v3"
)

// lernaConfig mirrors the shape of lerna.json (only the packages field).
type lernaConfig struct {
	Packages []string `json:"packages"`
}

// findWorkspacePatterns reads workspace declarations from a project root.
// Returns nil if the project isn't a monorepo. Checks (in order):
//   - package.json's `workspaces` field (npm, yarn, bun)
//   - pnpm-workspace.yaml (pnpm)
//   - lerna.json (lerna)
func findWorkspacePatterns(projectDir string, readFile func(string) ([]byte, error)) []string {
	// 1. package.json workspaces
	if data, err := readFile(filepath.Join(projectDir, "package.json")); err == nil {
		var pkg packageJSON
		if err := json.Unmarshal(data, &pkg); err == nil {
			if patterns := pkg.WorkspacePatterns(); len(patterns) > 0 {
				return patterns
			}
		}
	}
	// 2. pnpm-workspace.yaml
	if data, err := readFile(filepath.Join(projectDir, "pnpm-workspace.yaml")); err == nil {
		var pw pnpmWorkspaceFile
		if err := yaml.Unmarshal(data, &pw); err == nil && len(pw.Packages) > 0 {
			return pw.Packages
		}
	}
	// 3. lerna.json
	if data, err := readFile(filepath.Join(projectDir, "lerna.json")); err == nil {
		var lerna lernaConfig
		if err := json.Unmarshal(data, &lerna); err == nil && len(lerna.Packages) > 0 {
			return lerna.Packages
		}
	}
	return nil
}

// expandWorkspace returns the package.json of every package that a workspace's
// patterns include, and of those that a later pattern leaves out again. It only
// looks inside monorepoRoot, which must have no symlinks in its path.
func expandWorkspace(ctx context.Context, scanRoot, monorepoRoot string, patterns []string) (members, excluded []string, err error) {
	included := map[string]bool{} // by folder, relative to monorepoRoot
	var folders []string          // in the order they were found
	for _, pattern := range patterns {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if exclusion, ok := strings.CutPrefix(pattern, "!"); ok {
			exclusion = path.Clean(exclusion)
			for folder := range included {
				if doublestar.MatchUnvalidated(exclusion, folder) {
					included[folder] = false
				}
			}
			continue
		}
		if !insideWorkspace(pattern) {
			continue
		}
		err := doublestar.GlobWalk(os.DirFS(monorepoRoot), path.Clean(pattern), func(folder string, entry fs.DirEntry) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if entry.Name() == "node_modules" && entry.IsDir() {
				return doublestar.SkipDir
			}
			if slices.Contains(strings.Split(folder, "/"), "node_modules") {
				return nil
			}
			if _, known := included[folder]; !known {
				folders = append(folders, folder)
			}
			included[folder] = true
			return nil
		}, doublestar.WithNoHidden(), doublestar.WithNoFollow())
		if err != nil {
			return nil, nil, err
		}
	}
	for _, folder := range folders {
		manifest, ok := canonicalRegularFile(scanRoot, filepath.Join(monorepoRoot, folder, "package.json"))
		switch {
		case !ok:
		case included[folder]:
			members = append(members, manifest)
		default:
			excluded = append(excluded, manifest)
		}
	}
	return members, excluded, nil
}

// insideWorkspace reports whether a pattern can be read and only matches folders
// inside the workspace. Package managers also accept ones that lead outside it.
func insideWorkspace(pattern string) bool {
	return pattern != "" && !path.IsAbs(pattern) && !slices.Contains(strings.FieldsFunc(pattern, func(r rune) bool {
		return strings.ContainsRune(`/\{},`, r)
	}), "..") && doublestar.ValidatePattern(pattern)
}

// Workspaces answers which packages belong together, by reading each workspace
// once. Folders must have no symlinks in their path.
type Workspaces struct {
	members map[string][]string
}

// NewWorkspaces returns a Workspaces that has read nothing yet.
func NewWorkspaces() *Workspaces { return &Workspaces{members: map[string][]string{}} }

// Members returns the package.json of every package in the workspace at root, in
// order. There are none when it isn't a workspace.
func (w *Workspaces) Members(ctx context.Context, root string) ([]string, error) {
	if members, ok := w.members[root]; ok {
		return members, nil
	}
	members, _, err := expandWorkspace(ctx, root, root, findWorkspacePatterns(root, os.ReadFile))
	if err != nil {
		return nil, err
	}
	slices.Sort(members)
	w.members[root] = members
	return members, nil
}

// RootOf returns the root of the workspace that package managers count dir as
// part of, however far above it is. That is dir itself when there is none.
func (w *Workspaces) RootOf(ctx context.Context, dir string) (string, error) {
	// pnpm goes by the nearest of these.
	if _, err := os.Stat(filepath.Join(dir, "pnpm-workspace.yaml")); err == nil {
		return dir, nil
	}
	for folder := dir; folder != filepath.Dir(folder); {
		folder = filepath.Dir(folder)
		members, err := w.Members(ctx, folder)
		if err != nil {
			return "", err
		}
		if slices.Contains(members, filepath.Join(dir, "package.json")) {
			return folder, nil
		}
	}
	return dir, nil
}

// OutsidePattern returns the first of a workspace's patterns that can match
// packages outside it, or that can't be read, and "" when there is none.
func OutsidePattern(root string) string {
	for _, pattern := range findWorkspacePatterns(root, os.ReadFile) {
		if !strings.HasPrefix(pattern, "!") && !insideWorkspace(pattern) {
			return pattern
		}
	}
	return ""
}
