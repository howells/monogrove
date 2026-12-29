package scanner

import (
	"cmp"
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

// workspacePatterns are the packages a folder says are in its workspace. Each
// package manager goes by one of these lists, but a folder can have several.
type workspacePatterns struct{ manifest, pnpm, lerna []string }

func readWorkspacePatterns(dir string, readFile func(string) ([]byte, error)) workspacePatterns {
	// A file that can't be parsed is reported with the project it belongs to.
	var manifest packageJSON
	if data, err := readFile(filepath.Join(dir, "package.json")); err == nil {
		_ = json.Unmarshal(data, &manifest)
	}
	var pnpm pnpmWorkspaceFile
	if data, err := readFile(filepath.Join(dir, "pnpm-workspace.yaml")); err == nil {
		_ = yaml.Unmarshal(data, &pnpm)
	}
	var lerna lernaConfig
	if data, err := readFile(filepath.Join(dir, "lerna.json")); err == nil {
		_ = json.Unmarshal(data, &lerna)
	}
	return workspacePatterns{manifest.WorkspacePatterns(), pnpm.Packages, lerna.Packages}
}

// of returns the list a package manager goes by.
func (p workspacePatterns) of(manager PackageManager) []string {
	if manager == PNPM {
		return p.pnpm
	}
	return p.manifest
}

// all returns every list that isn't empty. A package in any of them can be one
// that was never published.
func (p workspacePatterns) all() [][]string {
	return slices.DeleteFunc([][]string{p.manifest, p.pnpm, p.lerna}, func(patterns []string) bool { return len(patterns) == 0 })
}

// expandWorkspace returns the package.json of every package that a workspace's
// patterns include, and of those that a later pattern leaves out again. It only
// looks inside monorepoRoot, which must have no symlinks in its path. unlisted is
// a pattern or folder that can stand for packages missing from the others, if any.
func expandWorkspace(ctx context.Context, scanRoot, monorepoRoot string, patterns []string) (members, excluded []string, unlisted string, err error) {
	included := map[string]bool{} // by folder, relative to monorepoRoot
	var folders []string          // in the order they were found
	for _, pattern := range patterns {
		if err := ctx.Err(); err != nil {
			return nil, nil, "", err
		}
		if !readablePattern(strings.TrimPrefix(pattern, "!")) {
			unlisted = cmp.Or(unlisted, pattern)
			continue
		}
		if exclusion, ok := strings.CutPrefix(pattern, "!"); ok {
			for _, exclusion := range expandBraces(exclusion) {
				for folder := range included {
					if doublestar.MatchUnvalidated(path.Clean(exclusion), folder) {
						included[folder] = false
					}
				}
			}
			continue
		}
		include := func(folder string) {
			if _, known := included[folder]; !known {
				folders = append(folders, folder)
			}
			included[folder] = true
		}
		for _, pattern := range expandBraces(pattern) {
			if err := matchFolders(ctx, monorepoRoot, ".", strings.Split(path.Clean(pattern), "/"), nil, include); err != nil {
				return nil, nil, "", err
			}
		}
	}
	for _, folder := range folders {
		file := filepath.Join(monorepoRoot, folder, "package.json")
		manifest, ok := canonicalRegularFile(scanRoot, file)
		switch {
		case !ok:
			// The folder can be a link to a package somewhere else.
			if _, err := os.Stat(file); err == nil && included[folder] {
				unlisted = cmp.Or(unlisted, folder)
			}
		case included[folder]:
			members = append(members, manifest)
		default:
			excluded = append(excluded, manifest)
		}
	}
	return members, excluded, unlisted, nil
}

// matchFolders calls visit with every folder that parts, a pattern split at its
// slashes, match below folder, which is relative to root. Like package managers it
// follows links, leaves out node_modules, and doesn't match a hidden folder with a
// part that starts with a wildcard. Links below "**" can go round in circles, so it
// can't go through a folder that is in above, the real paths of the ones it has
// been through.
func matchFolders(ctx context.Context, root, folder string, parts, above []string, visit func(string)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(parts) == 0 {
		visit(folder)
		return nil
	}
	part, rest := parts[0], parts[1:]
	if part == "." || part == "" { // the pattern is for root itself, or starts with a slash
		return matchFolders(ctx, root, folder, rest, nil, visit)
	}
	if part == "**" {
		resolved, err := filepath.EvalSymlinks(filepath.Join(root, folder))
		if err != nil || slices.Contains(above, resolved) {
			return nil
		}
		above = append(slices.Clip(above), resolved)
		if err := matchFolders(ctx, root, folder, rest, nil, visit); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(filepath.Join(root, folder))
	if err != nil {
		return nil // a file, or a folder that can't be read
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && entry.Type()&fs.ModeSymlink == 0 || name == "node_modules" ||
			strings.HasPrefix(name, ".") && strings.ContainsAny(part[:1], "*?") {
			continue
		}
		if part == "**" {
			err = matchFolders(ctx, root, path.Join(folder, name), parts, above, visit)
		} else if doublestar.MatchUnvalidated(part, name) ||
			doublestar.MatchUnvalidated(strings.ToLower(part), strings.ToLower(name)) { // as npm does on a Mac
			err = matchFolders(ctx, root, path.Join(folder, name), rest, nil, visit)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// expandBraces returns the patterns that one with alternatives, such as
// "{apps,packages/ui}/*", stands for. Braces around a single one are part of a name.
func expandBraces(pattern string) []string {
	depth := 0
	var cuts []int // the first opening brace, its commas and its closing brace
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '\\':
			i++
		case '{':
			if depth == 0 {
				cuts = []int{i}
			}
			depth++
		case ',':
			if depth == 1 {
				cuts = append(cuts, i)
			}
		case '}':
			if depth--; depth != 0 {
				depth = max(depth, 0) // one in a class, such as "[}]", closes nothing
				continue
			}
			before, opened, closed := pattern[:cuts[0]], "", ""
			if len(cuts) == 1 {
				opened, closed = `\{`, `\}`
			}
			var expanded []string
			for n, end := range append(cuts, i)[1:] {
				for _, choice := range expandBraces(pattern[cuts[n]+1 : end]) {
					for _, after := range expandBraces(pattern[i+1:]) {
						expanded = append(expanded, before+opened+choice+closed+after)
					}
				}
			}
			return expanded
		}
	}
	return []string{pattern}
}

// readablePattern reports whether Monogrove can match a pattern the way package
// managers do, and it only matches folders inside the workspace. They also accept
// "../other", and forms such as "{1..3}", "@(a|b)" and "[[:alpha:]]".
func readablePattern(pattern string) bool {
	return pattern != "" && !path.IsAbs(pattern) && !strings.Contains(pattern, "..") && !strings.Contains(pattern, "(") && !strings.Contains(pattern, "[:") && doublestar.ValidatePattern(pattern)
}

// UnreadableWorkspaceError means that Monogrove can't tell which packages are in
// a workspace.
type UnreadableWorkspaceError struct{ Root, Pattern string }

func (e *UnreadableWorkspaceError) Error() string {
	return fmt.Sprintf("Monogrove can't tell which packages %q matches in the workspace in %s", e.Pattern, e.Root)
}

// Workspaces answers which packages a package manager counts as belonging
// together, by reading each workspace once. Folders must have no symlinks in
// their path.
type Workspaces struct {
	members map[lockfileKey][]string
}

// NewWorkspaces returns a Workspaces that has read nothing yet.
func NewWorkspaces() *Workspaces { return &Workspaces{members: map[lockfileKey][]string{}} }

// Members returns the package.json of every package in the workspace at root, in
// order. There are none when it isn't a workspace. The error is an
// UnreadableWorkspaceError when that can't be told.
func (w *Workspaces) Members(ctx context.Context, root string, manager PackageManager) ([]string, error) {
	key := lockfileKey{root, manager}
	if members, ok := w.members[key]; ok {
		return members, nil
	}
	members, _, unlisted, err := expandWorkspace(ctx, root, root, readWorkspacePatterns(root, os.ReadFile).of(manager))
	if err != nil {
		return nil, err
	}
	if unlisted != "" {
		return nil, &UnreadableWorkspaceError{root, unlisted}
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
	for folder := root; folder != filepath.Dir(folder); {
		folder = filepath.Dir(folder)
		for _, patterns := range readWorkspacePatterns(folder, os.ReadFile).all() {
			members, _, unlisted, err := expandWorkspace(ctx, folder, folder, patterns)
			if err != nil {
				return err
			}
			inside := func(manifest string) bool { return pathWithinRoot(root, manifest) }
			if slices.ContainsFunc(members, inside) || unlisted != "" {
				return fmt.Errorf("%s is part of the workspace in %s; choose that folder instead", root, folder)
			}
		}
	}
	return nil
}
