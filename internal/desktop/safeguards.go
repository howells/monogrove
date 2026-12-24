package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/scanner"
)

func attachBaseline(ctx context.Context, plan *UpdatePlan, result *groveapp.LoadResult) error {
	files := map[string]string{}
	impacted := map[string]bool{}
	roots := map[string]bool{}
	for _, target := range plan.Projects {
		root := target.Path
		for _, p := range result.Scan.Projects {
			if p.Path == target.Path && p.MonorepoRoot != "" {
				root = p.MonorepoRoot
			}
		}
		roots[root] = true
	}
	for _, p := range result.AllProjects {
		root := p.MonorepoRoot
		if root == "" {
			root = p.Path
		}
		if roots[root] {
			impacted[p.Name] = true
			files[filepath.Join(p.Path, "package.json")] = ""
		}
	}
	// Tests and small callers may omit AllProjects.
	for _, p := range result.Scan.Projects {
		root := p.MonorepoRoot
		if root == "" {
			root = p.Path
		}
		if roots[root] {
			impacted[p.Name] = true
			files[filepath.Join(p.Path, "package.json")] = ""
		}
	}
	for root := range roots {
		for _, name := range []string{"package.json", "package-lock.json", "npm-shrinkwrap.json", "pnpm-lock.yaml", "pnpm-workspace.yaml", "yarn.lock", "bun.lock", "bun.lockb", ".npmrc"} {
			files[filepath.Join(root, name)] = ""
		}
	}
	for i := range plan.Projects {
		target := &plan.Projects[i]
		source := result.AllProjects
		if len(source) == 0 {
			source = result.Scan.Projects
		}
		var fullGraph scanner.DependencyGraph
		if target.LockRefresh {
			fullGraph = scanner.ResolvedGraph(source)
		}
		for _, p := range source {
			if target.LockRefresh {
				root := p.MonorepoRoot
				if root == "" {
					root = p.Path
				}
				if root == target.Path {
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
			}
		}
	}
	if err := checkDependencyGit(ctx, files); err != nil {
		return err
	}
	for file := range files {
		hash, err := dependencyHash(file)
		if err != nil {
			return err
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
func dependencyHash(file string) (string, error) {
	info, err := os.Lstat(file)
	if os.IsNotExist(err) {
		return "absent", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("dependency input is not a regular file: %s", file)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
func checkBaseline(ctx context.Context, baseline map[string]string, checkGit bool) error {
	for file, want := range baseline {
		have, err := dependencyHash(file)
		if err != nil {
			return err
		}
		if have != want {
			return newServiceError(ErrorCodeStalePlan, "a dependency file changed since the dry run: %s; run a new dry run", file)
		}
	}
	if checkGit {
		return checkDependencyGit(ctx, baseline)
	}
	return nil
}
func checkDependencyGit(ctx context.Context, files map[string]string) error {
	byDir := map[string][]string{}
	for file := range files {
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
			return fmt.Errorf("package.json or the lockfile has uncommitted changes in %s; commit or stash them before a dry run", dir)
		}
	}
	return nil
}
