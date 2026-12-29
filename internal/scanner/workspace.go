package scanner

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"golang.org/x/text/unicode/norm"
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
	// pnpm leaves out what an exclusion matches, wherever it is in the list.
	slices.SortStableFunc(pnpm.Packages, func(a, b string) int {
		return cmp.Compare(strings.Count(a[:min(len(a), 1)], "!"), strings.Count(b[:min(len(b), 1)], "!"))
	})
	return workspacePatterns{manifest.WorkspacePatterns(), pnpm.Packages, lerna.Packages}
}

// workspaceList is one of those lists, as a package manager reads it.
type workspaceList struct {
	manager  PackageManager
	patterns []string
}

// of returns the list a package manager goes by.
func (p workspacePatterns) of(manager PackageManager) workspaceList {
	if manager == PNPM {
		return workspaceList{PNPM, p.pnpm}
	}
	return workspaceList{manager, p.manifest}
}

// all returns every list that isn't empty, in a folder that uses manager. A package
// in any of them can be one that was never published.
func (p workspacePatterns) all(manager PackageManager) []workspaceList {
	if manager == PNPM {
		manager = NPM // pnpm doesn't read package.json's list
	}
	lists := []workspaceList{p.of(manager), p.of(PNPM), {NPM, p.lerna}}
	return slices.DeleteFunc(lists, func(list workspaceList) bool { return len(list.patterns) == 0 })
}

// leavesOut reports whether the package manager is sure to leave out the packages
// that an exclusion matches, in the workspace at root.
func (l workspaceList) leavesOut(root, exclusion string) bool {
	switch l.manager {
	case Yarn: // Yarn 1 lists the workspace without them, but installs them.
		lock, err := os.ReadFile(filepath.Join(root, "yarn.lock"))
		return err == nil && IsModernYarnLock(lock)
	case Bun:
		return exclusion == path.Clean(exclusion) && !strings.HasSuffix(exclusion, "/**")
	}
	return true
}

// expandWorkspace returns the package.json of every package that a workspace's
// patterns include, and of those that are left out or that may be. It only
// looks inside monorepoRoot, which must have no symlinks in its path. unlisted is
// a pattern or folder that can stand for packages missing from the others, if any.
func expandWorkspace(ctx context.Context, scanRoot, monorepoRoot string, list workspaceList) (members, excluded []string, unlisted string, err error) {
	type state struct{ included, certain bool }
	found := map[string]state{} // by folder, relative to monorepoRoot
	var folders []string        // in the order they were found
	var exclusions []string
	for _, pattern := range list.patterns {
		if err := ctx.Err(); err != nil {
			return nil, nil, "", err
		}
		pattern, exclusion := strings.CutPrefix(pattern, "!")
		alternatives, ok := expandBraces(pattern)
		if !ok || !readablePattern(pattern) {
			unlisted = cmp.Or(unlisted, pattern)
			continue
		}
		for _, pattern := range alternatives {
			leavesOut := exclusion && list.leavesOut(monorepoRoot, pattern)
			pattern = path.Clean(pattern)
			if exclusion {
				below := pattern
				if list.manager == Yarn { // it doesn't look below what it leaves out
					below += "/**"
				}
				exclusions = append(exclusions, pattern, below)
				for folder, was := range found {
					matched, exactly := matchName(pattern, folder)
					if !matched {
						matched, _ = matchName(below, folder)
					}
					if matched && exactly && leavesOut && !strings.Contains(folder, "/.") {
						found[folder] = state{false, true}
					} else if matched && was.included {
						found[folder] = state{true, false}
					}
				}
				continue
			}
			err := matchFolders(ctx, monorepoRoot, ".", strings.Split(pattern, "/"), nil, true, func(folder string, certain bool) {
				// npm only finds some of the hidden folders below "**", and doesn't always
				// include what was left out before.
				if strings.Contains(pattern, "**") && strings.Contains(folder, "/.") ||
					slices.ContainsFunc(exclusions, func(exclusion string) bool { matched, _ := matchName(exclusion, folder); return matched }) {
					certain = false
				}
				was, known := found[folder]
				if !known {
					folders = append(folders, folder)
				}
				if certain || !was.included {
					found[folder] = state{true, certain}
				}
			})
			if err != nil {
				return nil, nil, "", err
			}
		}
	}
	doubtful := map[string]string{} // the folder each package.json was found in
	for _, folder := range folders {
		file := filepath.Join(monorepoRoot, folder, "package.json")
		manifest, ok := canonicalRegularFile(scanRoot, file)
		switch is := found[folder]; {
		case !ok:
			// The folder can be a link to a package somewhere else.
			if _, err := os.Stat(file); err == nil && is.included {
				unlisted = cmp.Or(unlisted, folder)
			}
		case !is.certain:
			doubtful[manifest] = folder
		case is.included:
			members = append(members, manifest)
		default:
			excluded = append(excluded, manifest)
		}
	}
	for _, manifest := range slices.Sorted(maps.Keys(doubtful)) {
		if !slices.Contains(members, manifest) {
			unlisted = cmp.Or(unlisted, doubtful[manifest])
			excluded = append(excluded, manifest)
		}
	}
	return members, excluded, unlisted, nil
}

// matchFolders calls visit with every folder that parts, a pattern split at its
// slashes, match below folder, which is relative to root. It leaves out
// node_modules. A match isn't certain when package managers disagree about it: they
// differ over letter case, over links below "**", and over whether "[^_]*" matches a
// hidden folder. Those links can also go round in circles, so it doesn't go through a
// folder that is in above, the real paths of the ones it has been through.
func matchFolders(ctx context.Context, root, folder string, parts, above []string, certain bool, visit func(folder string, certain bool)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(parts) == 0 {
		visit(folder, certain)
		return nil
	}
	part, rest := parts[0], parts[1:]
	if part == "." || part == "" { // the pattern is for root itself, or starts with a slash
		return matchFolders(ctx, root, folder, rest, nil, certain, visit)
	}
	if part == "**" {
		resolved, err := filepath.EvalSymlinks(filepath.Join(root, folder))
		if err != nil || slices.Contains(above, resolved) {
			return nil
		}
		above = append(slices.Clip(above), resolved)
		if err := matchFolders(ctx, root, folder, rest, nil, certain, visit); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(filepath.Join(root, folder))
	if err != nil {
		return nil // a file, or a folder that can't be read
	}
	for _, entry := range entries {
		name, link, hidden := entry.Name(), entry.Type()&fs.ModeSymlink != 0, strings.HasPrefix(entry.Name(), ".")
		if !entry.IsDir() && !link || name == "node_modules" || hidden && strings.ContainsAny(part[:1], "*?") {
			continue
		}
		if part == "**" {
			err = matchFolders(ctx, root, path.Join(folder, name), parts, above, certain && !link, visit)
		} else if matched, exactly := matchName(part, name); matched {
			// A disk can find a folder by another spelling of its name.
			exactly = exactly || !strings.ContainsAny(part, "*?[") && sameFolder(filepath.Join(root, folder, part), filepath.Join(root, folder, name))
			err = matchFolders(ctx, root, path.Join(folder, name), rest, nil, certain && exactly && (!hidden || strings.HasPrefix(part, ".")), visit)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func sameFolder(a, b string) bool {
	first, err := os.Stat(a)
	if err != nil {
		return false
	}
	second, err := os.Stat(b)
	return err == nil && os.SameFile(first, second)
}

// matchName reports whether a pattern matches a name or path, and whether it does
// exactly as they are written. Some package managers ignore letter case, or the way
// an accent is stored.
func matchName(pattern, name string) (matched, exactly bool) {
	if doublestar.MatchUnvalidated(pattern, name) {
		return true, true
	}
	alike := func(s string) string { return strings.ToLower(norm.NFC.String(s)) }
	return doublestar.MatchUnvalidated(alike(pattern), alike(name)), false
}

// expandBraces returns the patterns that one with alternatives, such as
// "{apps,packages/ui}/*", stands for. It isn't ok to have braces around a single
// one: they are part of the name to some package managers.
func expandBraces(pattern string) (expanded []string, ok bool) {
	depth := 0
	var cuts []int // the first opening brace, its commas and its closing brace
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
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
			if depth--; depth > 0 {
				continue
			}
			if len(cuts) < 2 {
				return nil, false
			}
			for n, end := range append(cuts, i)[1:] {
				more, ok := expandBraces(pattern[:cuts[0]] + pattern[cuts[n]+1:end] + pattern[i+1:])
				if !ok {
					return nil, false
				}
				expanded = append(expanded, more...)
			}
			return expanded, true
		}
	}
	return []string{pattern}, true
}

// readablePattern reports whether Monogrove can match a pattern the way package
// managers do, and it only matches folders inside the workspace. They also accept
// "../other", and forms such as "{1..3}", "@(a|b)" and "[[:alpha:]]", and npm takes
// a backslash for a slash.
func readablePattern(pattern string) bool {
	return pattern != "" && !path.IsAbs(pattern) && !strings.Contains(pattern, "..") && !strings.ContainsAny(pattern, `(\`) && !strings.Contains(pattern, "[:") && doublestar.ValidatePattern(pattern)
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
	members, leftOut map[lockfileKey][]string
}

// NewWorkspaces returns a Workspaces that has read nothing yet.
func NewWorkspaces() *Workspaces {
	return &Workspaces{members: map[lockfileKey][]string{}, leftOut: map[lockfileKey][]string{}}
}

// LeftOut returns the package.json of every package that the workspace at root
// would have if it didn't have a pattern that leaves it out.
func (w *Workspaces) LeftOut(ctx context.Context, root string, manager PackageManager) ([]string, error) {
	_, err := w.Members(ctx, root, manager)
	return w.leftOut[lockfileKey{root, manager}], err
}

// Members returns the package.json of every package in the workspace at root, in
// order. There are none when it isn't a workspace. The error is an
// UnreadableWorkspaceError when that can't be told.
func (w *Workspaces) Members(ctx context.Context, root string, manager PackageManager) ([]string, error) {
	key := lockfileKey{root, manager}
	if members, ok := w.members[key]; ok {
		return members, nil
	}
	members, leftOut, unlisted, err := expandWorkspace(ctx, root, root, readWorkspacePatterns(root, os.ReadFile).of(manager))
	if err != nil {
		return nil, err
	}
	if unlisted != "" {
		return nil, &UnreadableWorkspaceError{root, unlisted}
	}
	slices.Sort(members)
	w.members[key], w.leftOut[key] = members, leftOut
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
		for _, list := range readWorkspacePatterns(folder, os.ReadFile).all(detectPackageManager(folder, os.ReadFile)) {
			members, _, unlisted, err := expandWorkspace(ctx, folder, folder, list)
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
