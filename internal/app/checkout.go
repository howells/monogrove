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
	"time"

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
	// WeeklyCommits counts the commits in each of the last 52 weeks, oldest first.
	// It is nil if Git couldn't say.
	WeeklyCommits []int
}

// LoadCheckouts groups the projects by checkout and asks Git for each one's recent
// commits. It is separate from Load because only the overview shows them.
func LoadCheckouts(ctx context.Context, result *LoadResult) {
	result.Checkouts = Checkouts(result.Scan.RootDir, result.Scan.Projects)
	now := time.Now()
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
			checkout.LastCommit, checkout.WeeklyCommits = recentCommits(ctx, checkout.Path, now)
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

const (
	week        = 7 * 24 * time.Hour
	weeksOfWork = 52
)

// recentCommits finds the last commit, and how many there were in each week of the
// year before now.
func recentCommits(ctx context.Context, path string, now time.Time) (int64, []int) {
	dates, err := commitDates(ctx, path, "--since="+now.Add(-weeksOfWork*week).Format(time.RFC3339))
	if err != nil {
		return 0, nil // no commits yet, or a checkout Git won't read
	}
	weeks := make([]int, weeksOfWork)
	for _, date := range dates {
		// A clock that was wrong can put a commit in the future.
		ago := max(0, int(now.Sub(time.Unix(date, 0))/week))
		if ago < weeksOfWork {
			weeks[weeksOfWork-1-ago]++
		}
	}
	if len(dates) == 0 {
		if dates, err = commitDates(ctx, path, "-1"); err != nil || len(dates) == 0 {
			return 0, nil
		}
	}
	return dates[0], weeks
}

// commitDates lists commit dates in Unix seconds, newest first. It turns
// signatures off because checking one runs a program that the checkout's own
// settings choose.
func commitDates(ctx context.Context, path, which string) ([]int64, error) {
	out, err := exec.CommandContext(ctx, "git", "-C", path, "-c", "log.showSignature=false", "log", which, "--format=%ct").Output()
	if err != nil {
		return nil, err
	}
	var dates []int64
	for _, line := range strings.Fields(string(out)) {
		date, err := strconv.ParseInt(line, 10, 64)
		if err != nil {
			return nil, err
		}
		dates = append(dates, date)
	}
	return dates, nil
}
