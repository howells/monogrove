package updater

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetCatalogVersionDefaultBare(t *testing.T) {
	in := `packages:
  - "apps/*"
catalog:
  react: ^19.2.5
  date-fns: 4.4.0
`
	want := `packages:
  - "apps/*"
catalog:
  react: ^19.2.7
  date-fns: 4.4.0
`
	got, err := SetCatalogVersion([]byte(in), "", "react", "^19.2.7")
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if string(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestSetCatalogVersionPreservesQuotesAndComments(t *testing.T) {
	in := `catalog:
  "@howells/envy": "^0.3.7" # pinned intentionally
  'react': '^19.2.7'
onlyBuiltDependencies:
  esbuild: true
`
	// Quoted key + quoted value + trailing comment must all survive.
	got, err := SetCatalogVersion([]byte(in), "", "@howells/envy", "^0.4.0")
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	want := `catalog:
  "@howells/envy": "^0.4.0" # pinned intentionally
  'react': '^19.2.7'
onlyBuiltDependencies:
  esbuild: true
`
	if string(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}

	// A boolean value under a look-alike block must not be mistaken for a match.
	if _, err := SetCatalogVersion([]byte(in), "", "esbuild", "false"); err == nil {
		t.Fatal("expected esbuild (under onlyBuiltDependencies) to be unfindable in the catalog")
	}
}

func TestSetCatalogVersionSingleQuoteValue(t *testing.T) {
	in := "catalog:\n  'react': '^19.2.7'\n"
	got, err := SetCatalogVersion([]byte(in), "", "react", "^19.3.0")
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	want := "catalog:\n  'react': '^19.3.0'\n"
	if string(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestSetCatalogVersionNamed(t *testing.T) {
	in := `catalog:
  react: ^19.2.5
catalogs:
  legacy:
    react: ^18.3.1
    lodash: ^4.17.0
  edge:
    react: ^19.0.0
`
	// Update lodash only in the "legacy" catalog; the default and "edge"
	// react entries, and legacy's react, must be untouched.
	got, err := SetCatalogVersion([]byte(in), "legacy", "lodash", "^4.17.21")
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	want := `catalog:
  react: ^19.2.5
catalogs:
  legacy:
    react: ^18.3.1
    lodash: ^4.17.21
  edge:
    react: ^19.0.0
`
	if string(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestSetCatalogVersionNamedDoesNotLeakToDefault(t *testing.T) {
	in := `catalog:
  react: ^19.2.5
catalogs:
  legacy:
    react: ^18.3.1
`
	// Asking to bump react in "legacy" must edit the legacy entry, not the
	// default-catalog react that appears first in the file.
	got, err := SetCatalogVersion([]byte(in), "legacy", "react", "^18.3.2")
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	want := `catalog:
  react: ^19.2.5
catalogs:
  legacy:
    react: ^18.3.2
`
	if string(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestSetCatalogVersionErrors(t *testing.T) {
	in := "catalog:\n  react: ^19.2.5\n"
	if _, err := SetCatalogVersion([]byte(in), "", "vue", "^3.0.0"); err == nil {
		t.Fatal("expected error for a package missing from the catalog")
	}
	if _, err := SetCatalogVersion([]byte(in), "missing", "react", "^19.2.7"); err == nil {
		t.Fatal("expected error for a missing named catalog")
	}
}

func TestWriteCatalogVersionRejectsSymlinkSwapBeforeWrite(t *testing.T) {
	dir := t.TempDir()
	catalogFile := filepath.Join(dir, "pnpm-workspace.yaml")
	outside := filepath.Join(t.TempDir(), "outside.yaml")
	original := []byte("catalog:\n  react: ^18.0.0\n")
	if err := os.WriteFile(catalogFile, original, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("catalog:\n  react: ^17.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	validations := 0
	validate := func() error {
		validations++
		if validations == 2 {
			if err := os.Remove(catalogFile); err != nil {
				return err
			}
			if err := os.Symlink(outside, catalogFile); err != nil {
				return err
			}
		}
		info, err := os.Lstat(catalogFile)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("catalog path became a symlink")
		}
		return nil
	}

	if _, err := WriteCatalogVersion(context.Background(), catalogFile, "", "react", "^19.0.0", validate); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("error = %v, want symlink rejection", err)
	}
	got, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "^19.0.0") {
		t.Fatal("catalog update followed swapped symlink outside the workspace")
	}
}

func TestValidateOpenCatalogFileRejectsPathSwapAfterOpen(t *testing.T) {
	dir := t.TempDir()
	catalogFile := filepath.Join(dir, "pnpm-workspace.yaml")
	movedFile := filepath.Join(dir, "original.yaml")
	outside := filepath.Join(t.TempDir(), "outside.yaml")
	if err := os.WriteFile(catalogFile, []byte("catalog:\n  react: ^18.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("catalog:\n  react: ^17.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(catalogFile, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	if err := os.Rename(catalogFile, movedFile); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, catalogFile); err != nil {
		t.Fatal(err)
	}

	err = validateOpenCatalogFile(catalogFile, file)
	if err == nil {
		t.Fatal("open catalog descriptor was accepted after its path became a symlink")
	}
	if !strings.Contains(err.Error(), "non-symlinked") && !strings.Contains(err.Error(), "changed") {
		t.Fatalf("error = %q, want path-swap rejection", err)
	}
}

func TestValidateOpenCatalogFileRejectsHardLinkAlias(t *testing.T) {
	dir := t.TempDir()
	catalogFile := filepath.Join(dir, "pnpm-workspace.yaml")
	alias := filepath.Join(t.TempDir(), "outside-alias.yaml")
	if err := os.WriteFile(catalogFile, []byte("catalog:\n  react: ^18.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(catalogFile, alias); err != nil {
		t.Skipf("hard links are unavailable on this filesystem: %v", err)
	}
	file, err := os.OpenFile(catalogFile, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	err = validateOpenCatalogFile(catalogFile, file)
	if err == nil {
		t.Fatal("hard-linked catalog was accepted")
	}
	if !strings.Contains(err.Error(), "multiple hard links") {
		t.Fatalf("error = %q, want hard-link rejection", err)
	}
}

func TestSetCatalogVersionReplacesTheWholeVersion(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"compound range", "catalog:\n  lib: ^1.0.0 <2.0.0 # note\n", "catalog:\n  lib: ^2.0.0 # note\n"},
		{"Windows line endings", "catalog:\r\n  lib: ^1.0.0\r\n", "catalog:\r\n  lib: ^2.0.0\r\n"},
		{"one-line catalog", "catalog: {other: 1.0.0, lib: ^1.0.0}\n", "catalog: {other: 1.0.0, lib: ^2.0.0}\n"},
		{"default under catalogs", "catalogs:\n  default:\n    lib: ^1.0.0\n", "catalogs:\n  default:\n    lib: ^2.0.0\n"},
		{"npm alias", "catalog:\n  lib: npm:@acme/lib@^1.0.0\n", "catalog:\n  lib: npm:@acme/lib@^2.0.0\n"},
		{"npm alias without a version", "catalog:\n  lib: npm:@acme/lib\n", "catalog:\n  lib: npm:@acme/lib@^2.0.0\n"},
		{"empty catalog before the default", "catalog: {}\ncatalogs:\n  default:\n    lib: ^1.0.0\n", "catalog: {}\ncatalogs:\n  default:\n    lib: ^2.0.0\n"},
		{"accents before the version", "catalog: {café: 1.0.0, lib: ^1.0.0}\n", "catalog: {café: 1.0.0, lib: ^2.0.0}\n"},
		{"no final newline", "catalog:\n  lib: '1.0.0'", "catalog:\n  lib: '^2.0.0'"},
	} {
		got, err := SetCatalogVersion([]byte(tc.in), "", "lib", "^2.0.0")
		if err != nil || string(got) != tc.want {
			t.Errorf("%s: got %q, %v", tc.name, got, err)
		}
	}
	for name, in := range map[string]string{
		"several lines": "catalog:\n  lib: >-\n    ^1.0.0\n",
		"YAML alias":    "x: &v ^1.0.0\ncatalog:\n  lib: *v\n",
		"YAML anchor":   "catalog:\n  lib: &v ^1.0.0\n  other: *v\n",
		"YAML merge":    "x: &base\n  lib: ^1.0.0\ncatalog:\n  <<: *base\ncatalogs:\n  old:\n    <<: *base\n",
	} {
		if got, err := SetCatalogVersion([]byte(in), "", "lib", "^2.0.0"); err == nil {
			t.Errorf("%s: wrote %q, want an error", name, got)
		}
	}
	if got, err := SetCatalogVersion([]byte("catalog:\n  lib: 1.0.0\n"), "", "lib", "> 2.0.0"); err == nil {
		t.Errorf("wrote a version YAML reads differently: %q", got)
	}
}

func TestAnEntrySharedBetweenCatalogsIsChangedByHand(t *testing.T) {
	content := []byte("catalog: &common\n  lib: ^1.0.0\ncatalogs:\n  old: *common\n")
	if edited, err := SetCatalogVersion(content, "", "lib", "^2.0.0"); err == nil {
		t.Errorf("edited both catalogs: %s", edited)
	}
}

func TestACatalogThatCannotBeWrittenIsLeftAsItWas(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pnpm-workspace.yaml")
	const content = "catalog:\n  lib: ^1.0.0\n"
	if err := os.WriteFile(path, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
	write := func() error {
		_, err := WriteCatalogVersion(context.Background(), path, "", "lib", "^2.0.0", func() error { return nil })
		return err
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	err := write()
	os.Chmod(dir, 0o700)
	if got, _ := os.ReadFile(path); err == nil || string(got) != content {
		t.Errorf("error = %v, catalog = %q", err, got)
	}
	if err := write(); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	files, _ := os.ReadDir(dir)
	if info.Mode().Perm() != 0o640 || len(files) != 1 {
		t.Errorf("mode = %o, files = %v", info.Mode().Perm(), files)
	}
}
