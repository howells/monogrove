package app

import (
	"cmp"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/howells/monogrove/internal/scanner"
)

// Checkout is one Git checkout with the projects in it. A project outside Git is
// a checkout of its own, and so is a monorepo outside Git.
type Checkout struct {
	Name     string
	Path     string
	InGit    bool
	Projects []string
	// LastCommit is in Unix seconds, or 0 if Git couldn't say.
	LastCommit int64
}

// LoadCheckouts groups the projects by checkout and asks Git for each one's last
// commit. It is separate from Load because only the overview shows them.
func LoadCheckouts(ctx context.Context, result *LoadResult) {
	result.Checkouts = Checkouts(result.Scan.RootDir, result.Scan.Projects)
	limit := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i := range result.Checkouts {
		checkout := &result.Checkouts[i]
		if !checkout.InGit {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			limit <- struct{}{}
			defer func() { <-limit }()
			checkout.LastCommit = lastCommit(ctx, checkout.Path)
		}()
	}
	wg.Wait()
}

// Checkouts groups projects by checkout, without asking Git anything.
func Checkouts(rootDir string, projects []scanner.Project) []Checkout {
	list := []Checkout{}
	index := map[string]int{}
	for _, project := range projects {
		path, inGit := checkoutPath(rootDir, cmp.Or(project.MonorepoRoot, project.Path))
		i, seen := index[path]
		if !seen {
			i = len(list)
			index[path] = i
			name, err := filepath.Rel(rootDir, path)
			if err != nil || name == "." {
				name = filepath.Base(path)
			}
			list = append(list, Checkout{Name: name, Path: path, InGit: inGit})
		}
		if project.Path == path {
			list[i].Name = project.Name
		}
		list[i].Projects = append(list[i].Projects, project.Name)
	}
	slices.SortFunc(list, func(a, b Checkout) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Path, b.Path)) })
	return list
}

// checkoutPath finds the checkout that a folder is in, looking no higher than the
// folders directly inside rootDir. It returns the folder itself if there is none.
func checkoutPath(rootDir, folder string) (string, bool) {
	inside := strings.TrimSuffix(rootDir, string(filepath.Separator)) + string(filepath.Separator)
	for path := folder; path == folder || strings.HasPrefix(path, inside); path = filepath.Dir(path) {
		if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
			return path, true
		}
		if path == filepath.Dir(path) {
			break
		}
	}
	return folder, false
}

// lastCommit turns signatures off because checking one runs a program that the
// checkout's own settings choose.
func lastCommit(ctx context.Context, path string) int64 {
	out, err := exec.CommandContext(ctx, "git", "-C", path, "-c", "log.showSignature=false", "log", "-1", "--format=%ct").Output()
	if err != nil {
		return 0 // no commits yet, or a checkout Git won't read
	}
	seconds, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return 0
	}
	return seconds
}
