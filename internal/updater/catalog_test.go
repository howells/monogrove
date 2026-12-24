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

func TestRunCatalogUpdateValidatedRejectsSymlinkSwapBeforeWrite(t *testing.T) {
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

	result := runCatalogUpdateValidated(
		context.Background(), dir, catalogFile, "", "react", "^19.0.0", validate,
	)

	if result.Success {
		t.Fatal("catalog update unexpectedly succeeded after symlink swap")
	}
	if !strings.Contains(result.Error, "symlink") {
		t.Fatalf("Error = %q, want symlink rejection", result.Error)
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

func TestRunCatalogUpdateReportsAppliedEditWhenInstallFails(t *testing.T) {
	dir := t.TempDir()
	catalogFile := filepath.Join(dir, "pnpm-workspace.yaml")
	if err := os.WriteFile(catalogFile, []byte("catalog:\n  react: ^18.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())

	result := RunCatalogUpdate(context.Background(), dir, catalogFile, "", "react", "^19.0.0")

	if result.Success {
		t.Fatal("catalog update unexpectedly succeeded without pnpm")
	}
	if !result.MutationApplied {
		t.Fatal("MutationApplied = false after catalog file was written")
	}
	if !result.OutcomeUnknown {
		t.Fatal("OutcomeUnknown = false after catalog edit succeeded but install did not")
	}
}
