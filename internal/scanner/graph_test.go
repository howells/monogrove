package scanner

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

func TestResolvedGraphFollowsNPMWorkspaceAndNestedVersions(t *testing.T) {
	root := t.TempDir()
	body := `{"lockfileVersion":3,"packages":{"":{"dependencies":{"parent":"1.0.0"}},"node_modules/parent":{"version":"1.0.0","dependencies":{"child":"1"}},"node_modules/child":{"version":"1.2.0"},"node_modules/unreachable":{"version":"9.0.0"}}}`
	os.WriteFile(filepath.Join(root, "package-lock.json"), []byte(body), 0600)
	projects := []Project{{Name: "app", Path: root, PackageManager: NPM}}
	graph := ResolvedGraph(projects)
	if len(graph.Nodes) != 2 {
		t.Fatalf("reachable graph: %+v", graph)
	}
	found := false
	for _, n := range graph.Nodes {
		if n.Name == "child" {
			found = true
			if n.Version != "1.2.0" || len(n.Path) != 2 || n.Path[0] != "parent@1.0.0" {
				t.Fatalf("wrong evidence: %+v", n)
			}
		}
	}
	if !found {
		t.Fatal("missing transitive child")
	}
}

func TestResolvedGraphFollowsPnpmSnapshotsAndAliases(t *testing.T) {
	root := t.TempDir()
	body := `lockfileVersion: '9.0'
importers:
  .:
    dependencies:
      alias:
        version: parent@1.0.0(peer@2.0.0)
snapshots:
  parent@1.0.0(peer@2.0.0):
    dependencies:
      child: 1.2.0
      peer: 2.0.0
  child@1.2.0: {}
  peer@2.0.0: {}
`
	os.WriteFile(filepath.Join(root, "pnpm-lock.yaml"), []byte(body), 0600)
	graph := ResolvedGraph([]Project{{Name: "app", Path: root, PackageManager: PNPM}})
	if len(graph.Nodes) != 3 || graph.Coverage[0].Status != "checked" {
		t.Fatalf("graph: %+v", graph)
	}
	for _, n := range graph.Nodes {
		if n.Name == "child" && (len(n.Path) != 2 || n.Path[0] != "parent@1.0.0") {
			t.Fatalf("wrong path: %+v", n)
		}
	}
}

func TestGraphRetainsDirectAndMultipleParentRoutes(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "package-lock.json"), []byte(`{"lockfileVersion":3,"packages":{"":{"dependencies":{"a":"1","b":"1","z":"1"}},"node_modules/a":{"version":"1.0.0","dependencies":{"z":"1"}},"node_modules/b":{"version":"1.0.0","dependencies":{"z":"1"}},"node_modules/z":{"version":"1.0.0","dependencies":{"a":"1"}}}}`), 0600)
	g := ResolvedGraph([]Project{{Name: "app", Path: root, PackageManager: NPM}})
	direct := false
	parents := map[string]bool{}
	for _, n := range g.Nodes {
		if n.Name == "z" {
			if n.Direct {
				direct = true
			} else {
				parents[n.Path[0]] = true
			}
		}
	}
	if !direct || !parents["a@1.0.0"] || !parents["b@1.0.0"] {
		t.Fatalf("lost route: %+v", g)
	}
}

func TestGraphReportsProjectsItCannotFullyCheck(t *testing.T) {
	root := t.TempDir()
	write := func(project, name, contents string) string {
		dir := filepath.Join(root, project)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if name != "" {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	graph := ResolvedGraph([]Project{
		{Name: "locked", Path: write("locked", "package-lock.json", `{"lockfileVersion":3,"packages":{"":{}}}`), PackageManager: NPM},
		{Name: "npm-new", Path: write("npm-new", "", ""), PackageManager: NPM},
		{Name: "bun-new", Path: write("bun-new", "", ""), PackageManager: Bun},
		{Name: "bun-locked", Path: write("bun-locked", "bun.lockb", "binary"), PackageManager: Bun},
		{Name: "broken", Path: write("broken", "package-lock.json", "{"), PackageManager: NPM},
	})
	got := map[string]string{}
	for _, gap := range Gaps(graph.Coverage) {
		got[gap.Project] = gap.Status
	}
	want := map[string]string{"npm-new": CoverageMissing, "bun-new": CoverageMissing, "bun-locked": "unsupported", "broken": "unresolved"}
	if !maps.Equal(got, want) {
		t.Fatalf("gaps = %v, want %v", got, want)
	}
	if got, want := GapSummary(Gaps(graph.Coverage)), "4 projects not fully checked, 2 with no lockfile"; got != want {
		t.Fatalf("summary = %q, want %q", got, want)
	}
	if got := GapSummary(nil); got != "" {
		t.Fatalf("summary without gaps = %q", got)
	}
}

// Every layer doubles the routes to the next, so listing routes would need 2^40.
func TestResolvedGraphStaysProportionalToTheLockfile(t *testing.T) {
	const layers = 40
	packages := map[string]any{"": map[string]any{"dependencies": map[string]string{"a0": "1", "b0": "1"}}}
	for layer := range layers {
		entry := map[string]any{"version": "1.0.0"}
		if layer < layers-1 {
			entry["dependencies"] = map[string]string{fmt.Sprintf("a%d", layer+1): "1", fmt.Sprintf("b%d", layer+1): "1"}
		}
		packages[fmt.Sprintf("node_modules/a%d", layer)] = entry
		packages[fmt.Sprintf("node_modules/b%d", layer)] = entry
	}
	body, err := json.Marshal(map[string]any{"lockfileVersion": 3, "packages": packages})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package-lock.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	graph := ResolvedGraph([]Project{{Name: "app", Path: root, PackageManager: NPM}})
	if graph.Coverage[0].Status != "checked" {
		t.Fatalf("coverage = %+v", graph.Coverage[0])
	}
	// Two direct packages, then two parents for each package below them.
	if want := 2 + (layers-1)*4; len(graph.Nodes) != want {
		t.Fatalf("nodes = %d, want %d", len(graph.Nodes), want)
	}
	for _, node := range graph.Nodes {
		if node.Name == "b39" && len(node.Path) != layers {
			t.Fatalf("route has %d steps, want %d", len(node.Path), layers)
		}
	}
}

func TestPnpmLockfileWithPinnedPnpmDocument(t *testing.T) {
	root := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("package.json", `{"name":"app","packageManager":"pnpm@12.0.0","dependencies":{"parent":"^1.0.0"}}`)
	write("pnpm-lock.yaml", `---
lockfileVersion: '9.0'
importers:
  .:
    packageManagerDependencies:
      pnpm:
        specifier: 12.0.0
        version: 12.0.0
snapshots:
  pnpm@12.0.0: {}

---
lockfileVersion: '9.0'
importers:
  .:
    dependencies:
      parent:
        specifier: ^1.0.0
        version: 1.2.0
snapshots:
  parent@1.2.0:
    dependencies:
      child: 3.0.0
  child@3.0.0: {}
`)
	scan, err := New(root).ScanContext(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(scan.Projects) != 1 || len(scan.Projects[0].Dependencies) != 1 {
		t.Fatalf("projects = %+v", scan.Projects)
	}
	if dep := scan.Projects[0].Dependencies[0]; dep.Current != "1.2.0" || dep.Source != VersionSourceLockfile {
		t.Fatalf("installed version = %q from %v, want 1.2.0 from the lockfile", dep.Current, dep.Source)
	}
	graph := ResolvedGraph(scan.Projects)
	if len(graph.Nodes) != 2 || graph.Coverage[0].Status != "checked" {
		t.Fatalf("graph = %+v", graph)
	}
}
