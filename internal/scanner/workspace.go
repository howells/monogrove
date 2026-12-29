package scanner

import (
	"context"
	"encoding/json"
	"fmt"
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
// Returns nil if the project isn't a monorepo. pnpm goes by pnpm-workspace.yaml,
// and the others by package.json's `workspaces` field. Either is still a monorepo
// to list when only the other's file is there, or lerna.json.
func findWorkspacePatterns(projectDir string, manager PackageManager, readFile func(string) ([]byte, error)) []string {
	var manifest packageJSON
	if data, err := readFile(filepath.Join(projectDir, "package.json")); err == nil {
		_ = json.Unmarshal(data, &manifest) // reported when the project is parsed
	}
	var pnpm pnpmWorkspaceFile
	if data, err := readFile(filepath.Join(projectDir, "pnpm-workspace.yaml")); err == nil {
		_ = yaml.Unmarshal(data, &pnpm)
	}
	var lerna lernaConfig
	if data, err := readFile(filepath.Join(projectDir, "lerna.json")); err == nil {
		_ = json.Unmarshal(data, &lerna)
	}
	declared := [][]string{manifest.WorkspacePatterns(), pnpm.Packages, lerna.Packages}
	if manager == PNPM {
		declared[0], declared[1] = declared[1], declared[0]
	}
	for _, patterns := range declared {
		if len(patterns) > 0 {
			return patterns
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
		if !readablePattern(pattern) {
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

// readablePattern reports whether Monogrove can match a pattern the way package
// managers do, and it only matches folders inside the workspace. They also accept
// "../other", and forms such as "{1..3}" and "@(a|b)".
func readablePattern(pattern string) bool {
	return pattern != "" && !path.IsAbs(pattern) && !strings.Contains(pattern, "..") && !strings.Contains(pattern, "(") && doublestar.ValidatePattern(pattern)
}

// UnreadablePattern returns the first of a workspace's patterns that Monogrove
// can't match, so can't tell which packages it includes or leaves out. It is ""
// when there is none.
func UnreadablePattern(root string, manager PackageManager) string {
	for _, pattern := range findWorkspacePatterns(root, manager, os.ReadFile) {
		if !readablePattern(strings.TrimPrefix(pattern, "!")) {
			return pattern
		}
	}
	return ""
}

// Workspaces answers which packages belong together, by reading each workspace
// once. Folders must have no symlinks in their path.
type Workspaces struct {
	members map[lockfileKey][]string
}

// NewWorkspaces returns a Workspaces that has read nothing yet.
func NewWorkspaces() *Workspaces { return &Workspaces{members: map[lockfileKey][]string{}} }

// Members returns the package.json of every package in the workspace at root, in
// order. There are none when it isn't a workspace.
func (w *Workspaces) Members(ctx context.Context, root string, manager PackageManager) ([]string, error) {
	key := lockfileKey{root, manager}
	if members, ok := w.members[key]; ok {
		return members, nil
	}
	members, _, err := expandWorkspace(ctx, root, root, findWorkspacePatterns(root, manager, os.ReadFile))
	if err != nil {
		return nil, err
	}
	slices.Sort(members)
	w.members[key] = members
	return members, nil
}

// RootOf returns the folder whose workspace a package manager works on when it
// runs in dir, however far above it is. That is dir itself when there is none.
func (w *Workspaces) RootOf(ctx context.Context, dir string, manager PackageManager) (string, error) {
	for folder := dir; ; folder = filepath.Dir(folder) {
		if manager == PNPM {
			// The nearest one counts, even if it leaves dir out.
			if _, err := os.Lstat(filepath.Join(folder, "pnpm-workspace.yaml")); err == nil {
				return folder, nil
			}
		} else if folder != dir {
			members, err := w.Members(ctx, folder, manager)
			if err != nil {
				return "", err
			}
			if slices.Contains(members, filepath.Join(dir, "package.json")) {
				return folder, nil
			}
		}
		if folder == filepath.Dir(folder) {
			return dir, nil
		}
	}
}

// refusePartOfWorkspace returns an error if a workspace above root has packages in
// it. Which of them are private, and where they come from, is only known there.
func refusePartOfWorkspace(ctx context.Context, root string) error {
	workspaces := NewWorkspaces()
	for folder := root; folder != filepath.Dir(folder); {
		folder = filepath.Dir(folder)
		for _, manager := range []PackageManager{NPM, PNPM} { // they can be declared apart
			members, err := workspaces.Members(ctx, folder, manager)
			if err != nil {
				return err
			}
			inside := func(manifest string) bool { return pathWithinRoot(root, manifest) }
			if slices.ContainsFunc(members, inside) || UnreadablePattern(folder, manager) != "" {
				return fmt.Errorf("%s is part of the workspace in %s; choose that folder instead", root, folder)
			}
		}
	}
	return nil
}
