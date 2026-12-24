package scanner

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
)

const (
	largeFixturePNPMMembers      = 413
	largeFixtureNPMMembers       = 412
	largeFixtureDependencies     = 16
	largeFixtureUniquePackages   = 2500
	largeFixtureExpectedProjects = 2 + largeFixturePNPMMembers + largeFixtureNPMMembers
	largeFixtureExpectedUsages   = largeFixtureExpectedProjects * largeFixtureDependencies
)

type largeFixtureTB interface {
	Helper()
	TempDir() string
	Fatalf(format string, args ...any)
}

type largeWorkspaceFixture struct {
	root                   string
	projects               int
	dependencyUsages       int
	uniquePackages         int
	dependenciesPerProject int
	sharedLockfileBytes    []int
}

func newLargeWorkspaceFixture(tb largeFixtureTB) largeWorkspaceFixture {
	tb.Helper()
	root := tb.TempDir()
	nextProject := 0

	pnpmRoot := filepath.Join(root, "large-pnpm")
	writeLargeMonorepoManifests(tb, pnpmRoot, "pnpm", largeFixturePNPMMembers, &nextProject)
	pnpmLockfileBytes := writeLargePNPMLockfile(tb, pnpmRoot, largeFixturePNPMMembers, 0)

	npmRoot := filepath.Join(root, "large-npm")
	npmRootProject := nextProject
	writeLargeMonorepoManifests(tb, npmRoot, "npm", largeFixtureNPMMembers, &nextProject)
	npmLockfileBytes := writeLargeNPMLockfile(tb, npmRoot, largeFixtureNPMMembers, npmRootProject)

	if nextProject != largeFixtureExpectedProjects {
		tb.Fatalf("fixture generated %d projects, want %d", nextProject, largeFixtureExpectedProjects)
	}
	return largeWorkspaceFixture{
		root:                   root,
		projects:               largeFixtureExpectedProjects,
		dependencyUsages:       largeFixtureExpectedUsages,
		uniquePackages:         largeFixtureUniquePackages,
		dependenciesPerProject: largeFixtureDependencies,
		sharedLockfileBytes:    []int{pnpmLockfileBytes, npmLockfileBytes},
	}
}

func writeLargeMonorepoManifests(tb largeFixtureTB, root, manager string, members int, nextProject *int) {
	tb.Helper()
	if err := os.MkdirAll(filepath.Join(root, "packages"), 0o755); err != nil {
		tb.Fatalf("create %s fixture root: %v", manager, err)
	}

	rootManifest := largeManifestJSON(*nextProject, manager, true)
	writeLargeFixtureFile(tb, filepath.Join(root, "package.json"), rootManifest)
	(*nextProject)++

	if manager == "pnpm" {
		writeLargeFixtureFile(tb, filepath.Join(root, "pnpm-workspace.yaml"), []byte("packages:\n  - packages/*\n"))
	}
	for member := range members {
		dir := filepath.Join(root, "packages", fmt.Sprintf("p%04d", member))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			tb.Fatalf("create %s workspace %d: %v", manager, member, err)
		}
		writeLargeFixtureFile(tb, filepath.Join(dir, "package.json"), largeManifestJSON(*nextProject, manager, false))
		(*nextProject)++
	}
}

func largeManifestJSON(project int, manager string, root bool) []byte {
	var manifest bytes.Buffer
	fmt.Fprintf(&manifest, `{"name":"fixture-%04d","packageManager":"%s@10.0.0",`, project, manager)
	if root {
		manifest.WriteString(`"workspaces":["packages/*"],`)
	}
	manifest.WriteString(`"dependencies":{`)
	for dependency := range largeFixtureDependencies {
		if dependency > 0 {
			manifest.WriteByte(',')
		}
		fmt.Fprintf(&manifest, `"%s":"^1.0.0"`, largePackageName(project, dependency))
	}
	manifest.WriteString("}}\n")
	return manifest.Bytes()
}

func writeLargePNPMLockfile(tb largeFixtureTB, root string, members, rootProject int) int {
	tb.Helper()
	var lock bytes.Buffer
	lock.Grow((members + 1) * largeFixtureDependencies * 80)
	lock.WriteString("lockfileVersion: '9.0'\nimporters:\n")
	writePNPMImporter(&lock, ".", rootProject)
	for member := range members {
		writePNPMImporter(&lock, fmt.Sprintf("packages/p%04d", member), rootProject+member+1)
	}
	writeLargeFixtureFile(tb, filepath.Join(root, "pnpm-lock.yaml"), lock.Bytes())
	return lock.Len()
}

func writePNPMImporter(lock *bytes.Buffer, importer string, project int) {
	fmt.Fprintf(lock, "  %s:\n    dependencies:\n", importer)
	for dependency := range largeFixtureDependencies {
		fmt.Fprintf(lock, "      %s:\n        specifier: ^1.0.0\n        version: 1.0.0\n",
			largePackageName(project, dependency))
	}
}

func writeLargeNPMLockfile(tb largeFixtureTB, root string, members, rootProject int) int {
	tb.Helper()
	var lock bytes.Buffer
	lock.Grow((members + 1) * largeFixtureDependencies * 80)
	lock.WriteString(`{"name":"large-npm","lockfileVersion":3,"packages":{`)
	lock.WriteString(`"":{"version":"1.0.0"}`)
	for dependency := range largeFixtureDependencies {
		fmt.Fprintf(&lock, `,"node_modules/%s":{"version":"1.0.0","integrity":"sha512-deterministic-fixture-payload"}`,
			largePackageName(rootProject, dependency))
	}
	for member := range members {
		project := rootProject + member + 1
		importer := fmt.Sprintf("packages/p%04d", member)
		fmt.Fprintf(&lock, `,"%s":{"version":"1.0.0"}`, importer)
		for dependency := range largeFixtureDependencies {
			fmt.Fprintf(&lock, `,"%s/node_modules/%s":{"version":"1.0.0","integrity":"sha512-deterministic-fixture-payload"}`,
				importer, largePackageName(project, dependency))
		}
	}
	lock.WriteString("}}\n")
	writeLargeFixtureFile(tb, filepath.Join(root, "package-lock.json"), lock.Bytes())
	return lock.Len()
}

func largePackageName(project, dependency int) string {
	return fmt.Sprintf("pkg-%04d", (project*largeFixtureDependencies+dependency)%largeFixtureUniquePackages)
}

func writeLargeFixtureFile(tb largeFixtureTB, path string, data []byte) {
	tb.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		tb.Fatalf("write fixture file %s: %v", path, err)
	}
}
