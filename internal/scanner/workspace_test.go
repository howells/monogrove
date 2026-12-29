package scanner

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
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

func TestEachPackageManagerFindsItsWorkspaceItsOwnWay(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTestFiles(t, root, map[string]string{
		"package.json":                     `{"workspaces":["packages/*","!packages/demo"]}`,
		"pnpm-workspace.yaml":              "packages: [other/*]\n",
		"packages/web/package.json":        `{}`,
		"packages/demo/package.json":       `{}`,
		"packages/own/package.json":        `{}`,
		"packages/own/pnpm-workspace.yaml": "packages: [libs/*]\n",
		"packages/own/libs/a/package.json": `{}`,
	})
	for _, tc := range []struct {
		manager   PackageManager
		dir, want string
	}{
		{NPM, ".", "."},
		{NPM, "packages/web", "."},
		{NPM, "packages/demo", "packages/demo"},
		{NPM, "packages/own", "."},
		{PNPM, "packages/web", "."},
		{PNPM, "packages/demo", "."},
		{PNPM, "packages/own", "packages/own"},
		{PNPM, "packages/own/libs/a", "packages/own"},
	} {
		got, err := NewWorkspaces().RootOf(t.Context(), filepath.Join(root, tc.dir), tc.manager)
		if err != nil || got != filepath.Join(root, tc.want) {
			t.Errorf("%s in %s works on %s, %v, want %s", tc.manager, tc.dir, got, err, tc.want)
		}
	}
	members, err := NewWorkspaces().Members(t.Context(), root, PNPM)
	if err != nil || len(members) != 0 {
		t.Errorf("pnpm's members = %v, %v, want those in its own file", members, err)
	}
}

func TestYarnResolutionsCanReplaceAPackage(t *testing.T) {
	root := t.TempDir()
	writeTestFiles(t, root, map[string]string{
		"package.json": `{"dependencies":{"is-number":"^2.0.0"},"resolutions":{"is-number":"npm:is-odd@2.0.0"}}`,
		"yarn.lock": `# yarn lockfile v1


is-number@^2.0.0, "is-number@npm:is-odd@2.0.0":
  version "2.0.0"
  resolved "https://registry.yarnpkg.com/is-odd/-/is-odd-2.0.0.tgz#abc"
`,
	})
	scan, err := New(root).Scan()
	if err != nil {
		t.Fatal(err)
	}
	if dep := scan.Projects[0].Dependencies[0]; dep.Source == VersionSourceLockfile {
		t.Errorf("is-number = %+v, but is-odd is installed", dep)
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

func TestExpandWorkspaceMatchesWhatPackageManagersDo(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"packages/ui", "packages/.docs", "packages/_old", "packages/{draft}", "packages/draft", "packages/}", "node_modules/ui"} {
		if err := os.MkdirAll(filepath.Join(root, folder), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, folder, "package.json"), []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("..", filepath.Join(root, "packages", "ui", "up")); err != nil {
		t.Fatal(err)
	}
	const refused = "refused"
	for pattern, want := range map[string]string{
		"packages/*":                      "_old draft ui {draft} }",
		"packages/.*":                     ".docs",
		"packages/UI":                     "ui", // the disk finds it
		"packages/{draft,ui}":             "draft ui",
		"{packages/ui,/packages/draft,}":  "draft ui",
		"packages/{{ui,x},.docs}":         ".docs ui",
		"**/ui":                           "ui",
		"packages/**/up/draft":            "draft",
		"**/node_modules/*":               "",
		"packages/* !packages/{draft,ui}": "_old {draft} }",
		// Package managers disagree about these.
		"!packages/ui packages/*": refused,
		"packages/U*":             refused,
		"packages/[^_]*":          refused,
		"packages/{draft}":        refused,
		"packages/[}]":            refused,
		"packages/**/.docs":       refused,
		`packages/\{draft\}`:      refused,
		"packages/[[:alpha:]]":    refused,
	} {
		if pattern == "packages/UI" && !sameFolder(filepath.Join(root, "packages/UI"), filepath.Join(root, "packages/ui")) {
			want = refused // the disk tells them apart
		}
		members, _, unlisted, err := expandWorkspace(t.Context(), root, root, workspaceList{NPM, strings.Fields(pattern)})
		if err != nil {
			t.Fatal(err)
		}
		var folders []string
		for _, member := range members {
			name, _ := filepath.Rel(filepath.Join(root, "packages"), filepath.Dir(member))
			folders = append(folders, name)
		}
		slices.Sort(folders)
		got := strings.Join(folders, " ")
		if unlisted != "" {
			got = refused
		}
		if got != want {
			t.Errorf("%s matched %q, not %q", pattern, got, want)
		}
	}
}

func TestPnpmLeavesOutWhatAnExclusionMatchesWhereverItIs(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTestFiles(t, root, map[string]string{
		"pnpm-workspace.yaml":       "packages: ['!packages/old', 'packages/*']\n",
		"packages/ui/package.json":  `{}`,
		"packages/old/package.json": `{}`,
	})
	members, err := NewWorkspaces().Members(t.Context(), root, PNPM)
	if want := []string{filepath.Join(root, "packages/ui/package.json")}; err != nil || !slices.Equal(members, want) {
		t.Errorf("%v %v", members, err)
	}
}

// Checked against what each one installs: npm 12.2, pnpm 10.33, Bun 1.4, Yarn 1.22 and Yarn 4.9.
func TestExclusionsWorkTheWayThePackageManagerInstalls(t *testing.T) {
	const yarn1, yarn4 = "# yarn lockfile v1\n", "__metadata:\n  version: 8\n"
	for _, test := range []struct {
		patterns string
		manager  PackageManager
		yarnLock string
		want     string
	}{
		{"packages/* !packages/demo", NPM, "", "app"},
		{"packages/* !packages/demo", PNPM, "", "app"},
		{"packages/* !packages/demo", Bun, "", "app"},
		{"packages/* !packages/demo", Yarn, yarn4, "app"},
		{"packages/* !packages/demo", Yarn, yarn1, "refused"},
		{"packages/* !packages/demo", Yarn, "", "refused"},
		{"packages/* !packages/other", Yarn, yarn1, "app demo"},
		{"packages/* !packages/demo/**", NPM, "", "app"},
		{"packages/* !packages/demo/**", PNPM, "", "app"},
		{"packages/* !packages/demo/**", Yarn, yarn4, "app"},
		{"packages/* !packages/demo/**", Bun, "", "refused"},
		{"packages/* !packages/demo/", Bun, "", "refused"},
		{"packages/** !packages/demo", NPM, "", "app demo/sub"},
		{"packages/** !packages/demo", PNPM, "", "app demo/sub"},
		{"packages/** !packages/demo", Bun, "", "app demo/sub"},
		{"packages/** !packages/demo", Yarn, yarn4, "refused"},
		{"!packages/demo/** packages/*", Yarn, yarn4, "refused"},
		{"!packages/demo packages/**", Yarn, yarn4, "refused"},
		{"!packages/demo packages/*", PNPM, "", "refused"}, // Members puts pnpm's exclusions last
	} {
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		files := map[string]string{"packages/app/package.json": `{}`, "packages/demo/package.json": `{}`, "packages/demo/sub/package.json": `{}`}
		if test.yarnLock != "" {
			files["yarn.lock"] = test.yarnLock
		}
		writeTestFiles(t, root, files)
		members, _, unlisted, err := expandWorkspace(t.Context(), root, root, workspaceList{test.manager, strings.Fields(test.patterns)})
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(members)
		got := strings.NewReplacer(root+"/packages/", "", "/package.json", "").Replace(strings.Join(members, " "))
		if unlisted != "" {
			got = "refused"
		}
		if got != test.want {
			t.Errorf("%s with %v %q: %q, not %q", test.patterns, test.manager, test.yarnLock, got, test.want)
		}
	}
}
