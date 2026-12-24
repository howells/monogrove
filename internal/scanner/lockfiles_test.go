package scanner

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeTestFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// Each lockfile was written by the real package manager from these manifests,
// and each .installed file lists what it then put in node_modules.
func TestLockfilesMatchWhatWasInstalled(t *testing.T) {
	for _, test := range []struct {
		name, lockfile, root, lib string
		manager                   PackageManager
	}{
		{"bun", "bun.lock", `"overrides":{"color-name":"1.1.3"}`, "workspace:*", Bun},
		{"yarn1", "yarn.lock", `"resolutions":{"color-name":"1.1.3"}`, "1.0.0", Yarn},
		{"yarn4", "yarn.lock", `"packageManager":"yarn@4.9.2","resolutions":{"color-name":"1.1.3"}`, "workspace:*", Yarn},
	} {
		t.Run(test.name, func(t *testing.T) {
			lock, err := os.ReadFile(filepath.Join("testdata", "lockfiles", test.name+".lock"))
			if err != nil {
				t.Fatal(err)
			}
			installed, err := os.ReadFile(filepath.Join("testdata", "lockfiles", test.name+".installed"))
			if err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			writeTestFiles(t, root, map[string]string{
				test.lockfile:               string(lock),
				"package.json":              `{"name":"fixture","private":true,"workspaces":["packages/*"],` + test.root + `,"dependencies":{"debug":"^4.3.0"}}`,
				"packages/web/package.json": `{"name":"web","version":"1.0.0","dependencies":{"lib":"` + test.lib + `","ms":"2.0.0","debug2":"npm:debug@2.6.9"},"devDependencies":{"chalk":"^4.1.0"}}`,
				"packages/lib/package.json": `{"name":"lib","version":"1.0.0","dependencies":{"semver":"^7.5.0","debug":"^3.2.0"},"optionalDependencies":{"fsevents":"^2.3.0"}}`,
			})
			scan, err := New(root).ScanContext(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(scan.Projects) != 3 {
				t.Fatalf("projects = %d, want 3", len(scan.Projects))
			}

			got := map[string]string{}
			for _, project := range scan.Projects {
				if project.PackageManager != test.manager {
					t.Fatalf("%s uses %v", project.Name, project.PackageManager)
				}
				for _, dep := range project.Dependencies {
					if dep.Source == VersionSourceLockfile {
						got[filepath.Base(project.Path)+" "+dep.Name] = dep.Current
					}
				}
			}
			for key, want := range map[string]string{
				filepath.Base(scan.RootDir) + " debug": "4.4.3",
				"web ms":                               "2.0.0", "web debug2": "2.6.9", "web chalk": "4.1.2",
				"lib semver": "7.8.6", "lib debug": "3.2.7", "lib fsevents": "2.3.3",
			} {
				if got[key] != want {
					t.Errorf("%s = %q, want %q", key, got[key], want)
				}
			}

			graph := ResolvedGraph(scan.Projects)
			if gaps := Gaps(graph.Coverage); len(gaps) != 0 {
				t.Fatalf("gaps = %+v", gaps)
			}
			packages := []string{}
			for _, node := range graph.Nodes {
				packages = append(packages, node.Name+"@"+node.Version)
			}
			slices.Sort(packages)
			if packages, want := slices.Compact(packages), strings.Fields(string(installed)); !slices.Equal(packages, want) {
				t.Fatalf("packages = %v\nwant %v", packages, want)
			}
		})
	}
}

func TestBunPackagesFromOutsideTheRegistryAreReported(t *testing.T) {
	root := t.TempDir()
	writeTestFiles(t, root, map[string]string{
		"package.json": `{"name":"app","dependencies":{"xlsx":"https://example.com/xlsx-1.0.0.tgz"}}`,
		"bun.lock": `{
  "lockfileVersion": 1,
  "workspaces": { "": { "name": "app, or [so]", "dependencies": { "xlsx": "https://example.com/xlsx-1.0.0.tgz", }, }, },
  "packages": { "xlsx": ["xlsx@https://example.com/xlsx-1.0.0.tgz", { "bin": "x,}" }, "sha512-x"], },
}`,
	})
	graph := ResolvedGraph([]Project{{Name: "app", Path: root, PackageManager: Bun}})
	if len(graph.Nodes) != 0 || graph.Coverage[0].Status != "unresolved" {
		t.Fatalf("graph = %+v", graph)
	}
}

func TestScanningAMonorepoDirectlyKeepsItsWorkspacesTogether(t *testing.T) {
	root := t.TempDir()
	writeTestFiles(t, root, map[string]string{
		"package.json":          `{"name":"mono","private":true}`,
		"pnpm-workspace.yaml":   "packages:\n  - apps/*\n",
		"apps/web/package.json": `{"name":"web","dependencies":{"ms":"^2.0.0"}}`,
		"pnpm-lock.yaml":        "lockfileVersion: '9.0'\nimporters:\n  .: {}\n  apps/web:\n    dependencies:\n      ms:\n        version: 2.1.3\nsnapshots:\n  ms@2.1.3: {}\n",
	})
	scan, err := New(root).ScanContext(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if gaps := Gaps(ResolvedGraph(scan.Projects).Coverage); len(scan.Projects) != 2 || len(gaps) != 0 {
		t.Fatalf("projects = %+v, gaps = %+v", scan.Projects, gaps)
	}
}

const yarnFromElsewhere = `__metadata:
  version: 8

"app@workspace:.":
  version: 0.0.0-use.local
  resolution: "app@workspace:."
  dependencies:
    a: "patch:a@npm%3A1.0.0#./a.patch"
    c: "npm:^1.0.0"
    sdk: "git@github.com:acme/sdk.git"

"a@npm:1.0.0":
  version: 1.0.0
  resolution: "a@npm:1.0.0"

"a@patch:a@npm%3A1.0.0#./a.patch":
  version: 1.0.0
  resolution: "a@patch:a@npm%3A1.0.0#./a.patch::version=1.0.0&hash=1"
  dependencies:
    b: "npm:1.0.0"

"b@npm:1.0.0":
  version: 1.0.0
  resolution: "b@npm:1.0.0"

"c@npm:^1.0.0":
  version: 1.0.0
  resolution: "c@npm:1.0.0"
  dependencies:
    a: "npm:1.0.0"

"d@npm:^1.0.0":
  version: 1.0.0
  resolution: "d@npm:1.0.0"

"sdk@git@github.com:acme/sdk.git":
  version: 1.0.0
  resolution: "sdk@git@github.com:acme/sdk.git#commit=abc"
  dependencies:
    d: "npm:^1.0.0"
`

func TestYarnKeepsPatchesApartAndReportsGitPackages(t *testing.T) {
	root := t.TempDir()
	writeTestFiles(t, root, map[string]string{"package.json": `{"name":"app"}`, "yarn.lock": yarnFromElsewhere})
	for range 20 { // map order must not matter
		graph := ResolvedGraph([]Project{{Name: "app", Path: root, PackageManager: Yarn}})
		packages := []string{}
		for _, node := range graph.Nodes {
			packages = append(packages, node.Name+"@"+node.Version)
		}
		slices.Sort(packages)
		if want := []string{"a@1.0.0", "a@1.0.0", "b@1.0.0", "c@1.0.0", "d@1.0.0"}; !slices.Equal(packages, want) {
			t.Fatalf("packages = %v, want %v", packages, want)
		}
		if reason := graph.Coverage[0].Reason; reason != "Not from a package registry: sdk" {
			t.Fatalf("reason = %q", reason)
		}
	}
}

func TestYarn1ReportsPackagesFromGitAndDownloads(t *testing.T) {
	root := t.TempDir()
	writeTestFiles(t, root, map[string]string{
		"package.json": `{"name":"app","dependencies":{"foo":"git+https://github.com/acme/foo.git#abc","tar":"https://acme.test/tar.tgz"}}`,
		"yarn.lock": `# yarn lockfile v1


"foo@git+https://github.com/acme/foo.git#abc":
  version "1.0.0"
  resolved "https://codeload.github.com/acme/foo/tar.gz/abc"

"tar@https://acme.test/tar.tgz":
  version "2.0.0"
  resolved "https://acme.test/tar.tgz#aa"
`,
	})
	graph := ResolvedGraph([]Project{{Name: "app", Path: root, PackageManager: Yarn}})
	if len(graph.Nodes) != 0 || graph.Coverage[0].Reason != "Not from a package registry: foo, tar" {
		t.Fatalf("graph = %+v", graph)
	}
}

func TestDamagedLockfilesAreReported(t *testing.T) {
	for _, test := range []struct {
		name, file, contents string
		manager              PackageManager
	}{
		{"bun entry without a name", "bun.lock", `{"lockfileVersion":1,"workspaces":{"":{"name":"app"}},"packages":{"":["x@1.0.0"]}}`, Bun},
		{"yarn text outside an entry", "yarn.lock", "# yarn lockfile v1\n  dependencies:\n    a \"1\"\n", Yarn},
		{"npm links in a circle", "package-lock.json", `{"lockfileVersion":3,"packages":{"":{"dependencies":{"a":"1"}},"node_modules/a":{"resolved":"node_modules/b","link":true},"node_modules/b":{"resolved":"node_modules/a","link":true}}}`, NPM},
	} {
		root := t.TempDir()
		writeTestFiles(t, root, map[string]string{"package.json": `{"name":"app"}`, test.file: test.contents})
		graph := ResolvedGraph([]Project{{Name: "app", Path: root, PackageManager: test.manager}})
		if len(graph.Nodes) != 0 || graph.Coverage[0].Status != "unresolved" {
			t.Errorf("%s: graph = %+v", test.name, graph)
		}
	}
}

func TestAFolderIsTheOwnersCodeAndAnArchiveIsNot(t *testing.T) {
	root := t.TempDir()
	writeTestFiles(t, root, map[string]string{
		"package.json": `{"name":"app"}`,
		"pnpm-lock.yaml": `lockfileVersion: '9.0'
importers:
  .:
    dependencies:
      '@acme/ui':
        version: file:../ui(react@19.0.0)
      packed:
        version: file:../packed-1.0.0.tgz
snapshots:
  '@acme/ui@file:../ui(react@19.0.0)':
    dependencies:
      ms: 2.1.3
  packed@file:../packed-1.0.0.tgz: {}
  ms@2.1.3: {}
`,
	})
	graph := ResolvedGraph([]Project{{Name: "app", Path: root, PackageManager: PNPM}})
	if len(graph.Nodes) != 1 || graph.Nodes[0].Name != "ms" || graph.Coverage[0].Reason != "Not from a package registry: packed" {
		t.Fatalf("graph = %+v", graph)
	}
}
