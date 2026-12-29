package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/config"
	"github.com/howells/monogrove/internal/scanner"
	"github.com/howells/monogrove/internal/updater"
	"golang.org/x/mod/semver"
)

func workspaceRoot(p scanner.Project) string {
	if p.MonorepoRoot != "" {
		return p.MonorepoRoot
	}
	return p.Path
}

// attachBaseline records what the plan was reviewed against: the content of
// every file that decides what gets installed, and the projects it can affect.
func attachBaseline(ctx context.Context, plan *UpdatePlan, result *groveapp.LoadResult) error {
	projects := result.AllProjects
	if len(projects) == 0 { // Tests and small callers may omit AllProjects.
		projects = result.Scan.Projects
	}
	files := map[string]string{}
	impacted := map[string]bool{}
	roots := map[string]scanner.PackageManager{}
	for i := range plan.Projects {
		target := &plan.Projects[i]
		target.Workspace = target.Path
		for _, p := range projects {
			if p.Path == target.Path {
				target.Workspace = workspaceRoot(p)
			}
		}
		roots[target.Workspace] = packageManagerFromString(target.PackageManager)
		for _, folder := range scanner.SettingsFolders(target.Path) {
			for _, name := range scanner.SettingsFiles {
				files[filepath.Join(folder, name)] = ""
			}
		}
	}
	for _, p := range projects {
		if _, affected := roots[workspaceRoot(p)]; affected {
			impacted[p.Name] = true
			files[filepath.Join(p.Path, "package.json")] = ""
		}
	}
	workspaces := scanner.NewWorkspaces()
	for _, target := range plan.Projects {
		if err := checkOwner(ctx, workspaces, target); err != nil {
			return err
		}
	}
	plan.Members = map[string]string{}
	for root, manager := range roots {
		members, err := workspaces.Members(ctx, root, manager)
		if err != nil {
			return refuseUnreadable(err)
		}
		plan.Members[root] = membersHash(members)
		for _, manifest := range members {
			if _, scanned := result.Scan.Inputs[manifest]; !scanned && len(result.Scan.Inputs) > 0 {
				return newServiceError(ErrorCodeStalePlan, "%s was added since the last scan; rescan before planning an update", manifest)
			}
			// pnpm can keep a lockfile in each package instead of one for them all.
			files[manifest] = ""
			files[filepath.Join(filepath.Dir(manifest), "pnpm-lock.yaml")] = ""
		}
		// A package manager can install these too, whatever its own list says.
		leftOut, err := workspaces.LeftOut(ctx, root, manager)
		if err != nil {
			return refuseUnreadable(err)
		}
		for _, manifest := range leftOut {
			files[manifest] = ""
		}
		for _, name := range scanner.DependencyFiles {
			files[filepath.Join(root, name)] = ""
		}
	}
	for i := range plan.Projects {
		target := &plan.Projects[i]
		var fullGraph scanner.DependencyGraph
		if target.LockRefresh {
			fullGraph = scanner.ResolvedGraph(projects)
		}
		for _, p := range projects {
			if target.LockRefresh {
				if workspaceRoot(p) == target.Path {
					consumer := false
					for _, node := range fullGraph.Nodes {
						if node.Project == p.Name && node.Name == target.Package {
							consumer = true
						}
					}
					for _, coverage := range fullGraph.Coverage {
						if coverage.Project == p.Name && coverage.Status != "checked" {
							consumer = true
						}
					}
					if consumer {
						target.Consumers = append(target.Consumers, p.Name)
					}
				}
				continue
			}
			for _, d := range p.Dependencies {
				if d.Name != target.Package {
					continue
				}
				if target.CatalogFile != "" {
					if !d.IsCatalog || d.CatalogName != target.CatalogName || filepath.Join(catalogRootFor(p), "pnpm-workspace.yaml") != target.CatalogFile {
						continue
					}
				} else if p.Path != target.Path {
					continue
				}
				target.Consumers = append(target.Consumers, p.Name)
				if d.Source == scanner.VersionSourceLockfile {
					if target.Installed == nil {
						target.Installed = map[string]string{}
					}
					target.Installed[p.Name] = d.Current
				}
			}
		}
	}
	if err := checkDependencyGit(ctx, result.Scan.RootDir, files); err != nil {
		return err
	}
	for file := range files {
		hash, err := dependencyHash(file)
		if err != nil {
			return err
		}
		if scanned, ok := result.Scan.Inputs[file]; ok && scanned != hash {
			return newServiceError(ErrorCodeStalePlan, "%s changed since the last scan; rescan before planning an update", file)
		}
		files[file] = hash
	}
	plan.GitStatus = map[string]string{}
	for root := range roots {
		out, err := exec.CommandContext(ctx, "git", "-C", root, "rev-parse", "--is-inside-work-tree").Output()
		if err == nil && strings.TrimSpace(string(out)) == "true" {
			plan.GitStatus[root] = "No uncommitted changes to package.json or the lockfile"
		} else {
			plan.GitStatus[root] = "Not a Git project"
		}
	}
	plan.Baseline = files
	for name := range impacted {
		plan.ImpactedProjects = append(plan.ImpactedProjects, name)
	}
	sort.Strings(plan.ImpactedProjects)
	plan.Verification = "Package-manager lifecycle scripts may run. Installed versions will be rechecked afterwards; tests and builds are not run."
	return nil
}

// refuseUnreadable says what to do about a workspace whose packages can't be told.
func refuseUnreadable(err error) error {
	if unreadable := (*scanner.UnreadableWorkspaceError)(nil); errors.As(err, &unreadable) {
		return newServiceError(ErrorCodeRefused, "%v; update it with its package manager", err)
	}
	return err
}

// checkOwner refuses a target unless its package manager would count it as part of
// the workspace that was scanned, because it would change another one otherwise.
func checkOwner(ctx context.Context, workspaces *scanner.Workspaces, target UpdateTarget) error {
	manager := packageManagerFromString(target.PackageManager)
	for _, dir := range []string{target.Path, target.Workspace} {
		root, err := workspaces.RootOf(ctx, dir, manager)
		if err != nil {
			return refuseUnreadable(err)
		}
		if root != target.Workspace {
			return newServiceError(ErrorCodeRefused, "%s would update the workspace in %s, not the one in %s that was scanned; update it with its package manager", target.PackageManager, root, target.Workspace)
		}
	}
	if target.Path == target.Workspace {
		return nil
	}
	members, err := workspaces.Members(ctx, target.Workspace, manager)
	if err != nil {
		return refuseUnreadable(err)
	}
	if !slices.Contains(members, filepath.Join(target.Path, "package.json")) {
		return newServiceError(ErrorCodeRefused, "%s leaves %s out of the workspace in %s; update it with its package manager", target.PackageManager, target.Path, target.Workspace)
	}
	return nil
}

// checkYarn refuses a target whose lockfile was written by another generation of
// Yarn than the one that would run. That one would rewrite the lockfile in its own
// format, and can install packages that the workspace leaves out.
func checkYarn(ctx context.Context, target UpdateTarget, validate func() error) error {
	if packageManagerFromString(target.PackageManager) != scanner.Yarn {
		return nil
	}
	lock, err := os.ReadFile(filepath.Join(target.Workspace, "yarn.lock"))
	if errors.Is(err, fs.ErrNotExist) || err == nil && len(bytes.TrimSpace(lock)) == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	result := updater.RunUpdate(ctx, target.Path, updater.Command{Name: "yarn", Args: []string{"--version"}}, validate)
	if result.MissingPackageManager != "" {
		return nil // the update says so
	}
	if !result.Success {
		return fmt.Errorf("yarn --version: %s %s", result.Error, result.Output)
	}
	// Corepack can say that it's downloading Yarn first.
	lines := strings.Split(strings.TrimSpace(result.Output), "\n")
	version := "v" + strings.TrimSpace(lines[len(lines)-1])
	if !semver.IsValid(version) {
		return newServiceError(ErrorCodeRefused, "Monogrove can't tell which version of Yarn would run in %s; update it with Yarn", target.Path)
	}
	if modern := semver.Compare(version, "v2.0.0-0") >= 0; modern != scanner.IsModernYarnLock(lock) {
		wrote := "Yarn 1"
		if !modern {
			wrote = "Yarn 2 or later"
		}
		return newServiceError(ErrorCodeRefused, "%s wrote the yarn.lock in %s, but Yarn %s would run; set \"packageManager\" in its package.json to the version it uses", wrote, target.Workspace, version[1:])
	}
	return nil
}

func membersHash(manifests []string) string {
	return scanner.InputHash([]byte(strings.Join(manifests, "\n")))
}

// lockWorkspaces stops another Monogrove process, or another plan in this one,
// from updating the same workspaces at the same time.
func lockWorkspaces(plan *UpdatePlan) (release func(), err error) {
	var roots []string
	for _, target := range plan.Projects {
		roots = append(roots, target.Workspace)
	}
	slices.Sort(roots) // One order for everyone, so that two plans can't each hold half.
	var releases []func()
	release = func() {
		for _, r := range releases {
			r()
		}
	}
	for _, root := range slices.Compact(roots) {
		unlock, err := config.TryLock(filepath.Join("updates", scanner.InputHash([]byte(root))[:24]))
		if err != nil {
			release()
			if errors.Is(err, config.ErrLocked) {
				return nil, newServiceError(ErrorCodeRefused, "another update is running in %s; try again when it finishes", root)
			}
			return nil, err
		}
		releases = append(releases, unlock)
	}
	return release, nil
}

// dependencyHash returns the hash the scan would have for a file.
func dependencyHash(file string) (string, error) {
	info, err := os.Lstat(file)
	if os.IsNotExist(err) {
		return scanner.AbsentInput, nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("dependency input is not a regular file: %s", file)
	}
	// A package manager would change the file's other names along with it.
	if slices.Contains(managedFiles, filepath.Base(file)) && hasMultipleHardLinks(info) {
		return "", newServiceError(ErrorCodeUnsafePath, "%s has another name elsewhere on this Mac (a hard link), which an update would change too", file)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	return scanner.InputHash(b), nil
}

// checkBaseline returns an error if anything these targets of a plan were reviewed
// against has changed.
func checkBaseline(ctx context.Context, projectsFolder string, plan *UpdatePlan, targets []UpdateTarget, checkGit bool) error {
	workspaces := scanner.NewWorkspaces()
	for _, target := range targets {
		if err := checkOwner(ctx, workspaces, target); err != nil {
			return err
		}
		members, err := workspaces.Members(ctx, target.Workspace, packageManagerFromString(target.PackageManager))
		if err != nil {
			return refuseUnreadable(err)
		}
		if membersHash(members) != plan.Members[target.Workspace] {
			return newServiceError(ErrorCodeStalePlan, "packages were added to or removed from %s since the dry run; run a new dry run", target.Workspace)
		}
	}
	for file, want := range plan.Baseline {
		have, err := dependencyHash(file)
		if err != nil {
			return err
		}
		if have != want {
			return newServiceError(ErrorCodeStalePlan, "a dependency file changed since the dry run: %s; run a new dry run", file)
		}
	}
	if checkGit {
		return checkDependencyGit(ctx, projectsFolder, plan.Baseline)
	}
	return nil
}

// checkDependencyGit refuses files with uncommitted changes, which an update would
// mix with its own. Those above the projects folder are never updated.
func checkDependencyGit(ctx context.Context, projectsFolder string, files map[string]string) error {
	byDir := map[string][]string{}
	for file := range files {
		if !pathIsWithinRoot(projectsFolder, file) {
			continue
		}
		dir := filepath.Dir(file)
		byDir[dir] = append(byDir[dir], filepath.Base(file))
	}
	for dir, names := range byDir {
		probe := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--is-inside-work-tree")
		output, err := probe.CombinedOutput()
		if err != nil {
			if strings.Contains(string(output), "not a git repository") {
				continue
			}
			return fmt.Errorf("could not inspect dependency Git state in %s: %s", dir, strings.TrimSpace(string(output)))
		}
		if strings.TrimSpace(string(output)) != "true" {
			return fmt.Errorf("dependency directory is not a working tree: %s", dir)
		}
		args := append([]string{"-C", dir, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--"}, names...)
		out, err := exec.CommandContext(ctx, "git", args...).Output()
		if err != nil {
			return err
		}
		if len(out) > 0 {
			return fmt.Errorf("package.json, the lockfile or package manager settings have uncommitted changes in %s; commit or stash them before a dry run", dir)
		}
	}
	return nil
}
