package scanner

import (
	"os"
	"path/filepath"
	"testing"
)

// scanPnpm scans one project with a pnpm lockfile and follows what it installed.
func scanPnpm(t *testing.T, manifest, lockfile string) (map[string]Dependency, DependencyGraph) {
	t.Helper()
	root := t.TempDir()
	writeTestFiles(t, root, map[string]string{"package.json": manifest, "pnpm-lock.yaml": lockfile})
	scan, err := New(root).Scan()
	if err != nil {
		t.Fatal(err)
	}
	dependencies := map[string]Dependency{}
	for _, dep := range scan.Projects[0].Dependencies {
		dependencies[dep.Name] = dep
	}
	return dependencies, ResolvedGraph(scan.Projects)
}

func TestOlderPnpmLockfilesOutsideAWorkspace(t *testing.T) {
	manifest := `{"dependencies":{"router":"^6.0.0","alias":"npm:lodash@^4.0.0"}}`
	for version, lockfile := range map[string]string{
		"6": `lockfileVersion: '6.0'
dependencies:
  router:
    specifier: ^6.0.0
    version: 6.3.0(react@18.2.0)
  alias:
    specifier: npm:lodash@^4.0.0
    version: /lodash@4.17.21
packages:
  /router@6.3.0(react@18.2.0):
    resolution: {integrity: sha512-a}
  /lodash@4.17.21:
    resolution: {integrity: sha512-b}
`,
		"5": `lockfileVersion: 5.4
specifiers:
  router: ^6.0.0
  alias: npm:lodash@^4.0.0
dependencies:
  router: 6.3.0_react@18.2.0
  alias: /lodash/4.17.21
packages:
  /router/6.3.0_react@18.2.0:
    resolution: {integrity: sha512-a}
  /lodash/4.17.21:
    resolution: {integrity: sha512-b}
`,
	} {
		t.Run(version, func(t *testing.T) {
			dependencies, graph := scanPnpm(t, manifest, lockfile)
			for name, want := range map[string]string{"router": "6.3.0", "alias": "4.17.21"} {
				if dep := dependencies[name]; dep.Current != want || dep.Source != VersionSourceLockfile {
					t.Errorf("%s = %s from the %s, want %s", name, dep.Current, dep.Source, want)
				}
			}
			if len(graph.Nodes) != 2 || graph.Coverage[0].Status != "checked" {
				t.Errorf("graph = %+v", graph)
			}
		})
	}
}

func TestPnpmRecordsWhereAPackageCameFrom(t *testing.T) {
	for tarball, want := range map[string]string{
		"https://npm.acme.test/@acme/ui/-/ui-1.0.0.tgz": "https://npm.acme.test",
		"https://files.acme.test/9f3a/ui.tgz":           "https://files.acme.test",
	} {
		_, graph := scanPnpm(t, `{"dependencies":{"@acme/ui":"^1.0.0"}}`, `---
lockfileVersion: '9.0'
importers:
  .:
    dependencies:
      '@acme/ui':
        specifier: ^1.0.0
        version: 1.0.0(react@19.0.0)
packages:
  '@acme/ui@1.0.0':
    resolution: {integrity: sha512-a, tarball: `+tarball+`}
snapshots:
  '@acme/ui@1.0.0(react@19.0.0)': {}
`)
		if len(graph.Nodes) != 1 || graph.Nodes[0].Registry != want {
			t.Errorf("%s: graph = %+v, want one package from %s", tarball, graph, want)
		}
	}
}

func TestAnUnreadableFolderIsNotAnEmptyOne(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read every folder")
	}
	root := filepath.Join(t.TempDir(), "closed")
	if err := os.Mkdir(root, 0); err != nil {
		t.Fatal(err)
	}
	if result, err := New(root).Scan(); err == nil {
		t.Errorf("scanned it and found %+v", result.Projects)
	}
}

func TestAPackageInTwoSectionsIsListedOnce(t *testing.T) {
	root := t.TempDir()
	writeTestFiles(t, root, map[string]string{
		"package.json": `{"devDependencies":{"b":"2.0.0","a":"1.0.0"},"dependencies":{"b":"1.0.0"},"peerDependencies":{"a":"*"}}`,
	})
	result, err := New(root).Scan()
	if err != nil {
		t.Fatal(err)
	}
	deps := result.Projects[0].Dependencies
	if len(deps) != 2 || deps[0].Name != "a" || deps[0].Kind != Dev || deps[1].Name != "b" || deps[1].Kind != Production {
		t.Errorf("dependencies = %+v, want a (dev), then b (production)", deps)
	}
}

func TestYarnRecordsUnusualAddresses(t *testing.T) {
	root := t.TempDir()
	writeTestFiles(t, root, map[string]string{
		"package.json": `{"name":"app","dependencies":{"@acme/ui":"^1.0.0"}}`,
		"yarn.lock": `__metadata:
  version: 8

"@acme/ui@npm:^1.0.0":
  version: 1.0.0
  resolution: "@acme/ui@npm:1.0.0::__archiveUrl=https%3A%2F%2Fnpm.pkg.github.com%2Fdownload%2F%40acme%2Fui%2F1.0.0%2Fabc"

"app@workspace:.":
  version: 0.0.0-use.local
  resolution: "app@workspace:."
  dependencies:
    "@acme/ui": "npm:^1.0.0"
`,
	})
	graph := ResolvedGraph([]Project{{Name: "app", Path: root, PackageManager: Yarn}})
	if len(graph.Nodes) != 1 || graph.Nodes[0].Registry != "https://npm.pkg.github.com" {
		t.Errorf("graph = %+v", graph)
	}
}

func TestLockedVersionsKeepWholeAddresses(t *testing.T) {
	for _, address := range []string{"https://files.acme.test/ui-1.0.0.tgz", "file:packages/ui"} {
		if _, got := cleanLockedVersion(address); got != address {
			t.Errorf("%s became %s", address, got)
		}
	}
}

func TestAPnpmLockfileWithoutProjectsIsAGap(t *testing.T) {
	_, graph := scanPnpm(t, `{"dependencies":{"ui":"^1.0.0"}}`, `lockfileVersion: '9.0'
packages:
  ui@1.0.0: {}
snapshots:
  ui@1.0.0: {}
`)
	if len(Gaps(graph.Coverage)) != 1 {
		t.Errorf("coverage = %+v", graph.Coverage)
	}
}

func TestACatalogCanHoldAnAlias(t *testing.T) {
	root := t.TempDir()
	writeTestFiles(t, root, map[string]string{
		"package.json":        `{"dependencies":{"label":"catalog:"}}`,
		"pnpm-workspace.yaml": "catalog:\n  label: npm:widget@^1.0.0\n",
	})
	scan, err := New(root).Scan()
	if err != nil {
		t.Fatal(err)
	}
	if dep := scan.Projects[0].Dependencies[0]; dep.RegistryPackageName() != "widget" || dep.Current != "1.0.0" {
		t.Errorf("looks up %s %s, want widget 1.0.0", dep.RegistryPackageName(), dep.Current)
	}
}

// None of these lockfiles says what was installed for "ui".
func TestAnIncompletePnpmLockfileIsAGap(t *testing.T) {
	for name, lockfile := range map[string]string{
		"no importers":   "lockfileVersion: '9.0'\ndependencies:\n  ui: 1.0.0\n",
		"no snapshots":   "lockfileVersion: '9.0'\nimporters:\n  .:\n    dependencies:\n      ui: 1.0.0\npackages:\n  ui@1.0.0: {}\n",
		"empty importer": "lockfileVersion: '9.0'\nimporters:\n  .: {}\n",
	} {
		_, graph := scanPnpm(t, `{"dependencies":{"ui":"^1.0.0"}}`, lockfile)
		if len(Gaps(graph.Coverage)) != 1 || len(graph.Nodes) != 0 {
			t.Errorf("%s: graph = %+v", name, graph)
		}
	}
}

func TestTheDefaultCatalogHasTwoSpellings(t *testing.T) {
	for _, tc := range []struct{ catalog, wanted string }{
		{"catalogs:\n  default:\n    label: npm:widget@^1.0.0\n", "catalog:"},
		{"catalog:\n  label: npm:widget@^1.0.0\n", "catalog:default"},
		{"catalog: {}\ncatalogs:\n  default:\n    label: npm:widget@^1.0.0\n", "catalog:"},
	} {
		root := t.TempDir()
		writeTestFiles(t, root, map[string]string{
			"package.json":        `{"dependencies":{"label":"` + tc.wanted + `"}}`,
			"pnpm-workspace.yaml": tc.catalog,
		})
		scan, err := New(root).Scan()
		if err != nil {
			t.Fatal(err)
		}
		if dep := scan.Projects[0].Dependencies[0]; dep.RegistryPackageName() != "widget" || dep.CatalogName != "" {
			t.Errorf("%s: dependency = %+v", tc.wanted, dep)
		}
	}
}

func TestAnAliasDoesNotBorrowAnotherInstalledVersion(t *testing.T) {
	deps, _ := scanPnpm(t, `{"dependencies":{"label":"npm:widget@^1.0.0","widget":"^3.0.0"}}`, `lockfileVersion: '9.0'
importers:
  .:
    dependencies:
      widget:
        specifier: ^3.0.0
        version: 3.1.0
packages:
  widget@3.1.0: {}
snapshots:
  widget@3.1.0: {}
`)
	if label := deps["label"]; label.Source == VersionSourceLockfile || label.Current != "1.0.0" {
		t.Errorf("label = %+v", label)
	}
}
