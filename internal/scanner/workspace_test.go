package scanner

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestWorkspacePatternsMatchWhatPackageManagersMatch(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"mono/package.json": `{"workspaces":["{apps,tools}/*","./packages/**/*","!packages/old"]}`,
	}
	for _, folder := range []string{"apps/web", "tools/cli", "packages/ui", "packages/deep/down/icons", "packages/old", "packages/.hidden", "packages/ui/node_modules/dep", "docs"} {
		files["mono/"+folder+"/package.json"] = `{}`
	}
	writeTestFiles(t, root, files)
	scan, err := New(root).Scan()
	if err != nil {
		t.Fatal(err)
	}
	var members, standalone []string
	for _, project := range scan.Projects {
		folder, _ := filepath.Rel(filepath.Join(scan.RootDir, "mono"), project.Path)
		if project.MonorepoRoot == "" {
			standalone = append(standalone, folder)
		} else {
			members = append(members, folder)
		}
	}
	if want := []string{".", "apps/web", "packages/deep/down/icons", "packages/ui", "tools/cli"}; !slices.Equal(members, want) {
		t.Errorf("members = %v, want %v", members, want)
	}
	// An excluded package is on its own, with its own lockfile.
	if !slices.Equal(standalone, []string{"packages/old"}) {
		t.Errorf("standalone = %v", standalone)
	}
}

func TestTheNearestWorkspaceOwnsAPackage(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTestFiles(t, root, map[string]string{
		"package.json":                     `{"workspaces":["packages/*","!packages/demo"]}`,
		"packages/web/package.json":        `{}`,
		"packages/demo/package.json":       `{}`,
		"packages/own/package.json":        `{}`,
		"packages/own/pnpm-workspace.yaml": "packages: [libs/*]\n",
		"packages/own/libs/a/package.json": `{}`,
	})
	for dir, want := range map[string]string{
		".": ".", "packages/web": ".", "packages/demo": "packages/demo", "packages/own": "packages/own", "packages/own/libs/a": "packages/own",
	} {
		got, err := NewWorkspaces().RootOf(t.Context(), filepath.Join(root, dir))
		if err != nil || got != filepath.Join(root, want) {
			t.Errorf("%s belongs to %s, %v, want %s", dir, got, err, want)
		}
	}
}

func TestAnOverriddenPackageIsNotTheOneAskedFor(t *testing.T) {
	npm := t.TempDir()
	writeTestFiles(t, npm, map[string]string{
		"package.json":      `{"dependencies":{"react":"^19.0.0","view":"npm:react@^19.0.0"}}`,
		"package-lock.json": `{"lockfileVersion":3,"packages":{"":{},"node_modules/react":{"name":"preact","version":"19.0.1"},"node_modules/view":{"name":"react","version":"19.0.2"}}}`,
	})
	scan, err := New(npm).Scan()
	if err != nil {
		t.Fatal(err)
	}
	pnpm, _ := scanPnpm(t, `{"dependencies":{"react":"^19.0.0"}}`, `lockfileVersion: '9.0'
importers:
  .:
    dependencies:
      react:
        specifier: npm:preact@^19.0.1
        version: preact@19.0.1
snapshots:
  preact@19.0.1: {}
`)
	for _, react := range []Dependency{scan.Projects[0].Dependencies[0], pnpm["react"]} {
		if react.Name != "react" || react.Source == VersionSourceLockfile {
			t.Errorf("react = %+v, but preact is installed", react)
		}
	}
	if view := scan.Projects[0].Dependencies[1]; view.Current != "19.0.2" || view.Source != VersionSourceLockfile {
		t.Errorf("view = %+v", view)
	}
}
