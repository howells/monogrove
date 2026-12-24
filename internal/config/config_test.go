package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestLoadMissingReturnsNil checks that a missing file returns nil without an
// error. Callers treat that as first-run setup.
func TestLoadMissingReturnsNil(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg, err := Load()
	if err != nil {
		t.Fatalf("expected nil error for missing file, got %v", err)
	}
	if cfg != nil {
		t.Fatalf("expected nil cfg for missing file, got %+v", cfg)
	}
}

// TestSaveThenLoadRoundtrip checks the on-disk format. If you change the JSON
// shape on purpose, update this test and bump SchemaVersion.
func TestSaveThenLoadRoundtrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)

	want := &Config{RootPath: "/Users/test/Sites"}
	if err := Save(want); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got == nil {
		t.Fatal("Load returned nil after Save")
	}
	if got.RootPath != want.RootPath {
		t.Errorf("RootPath: got %q, want %q", got.RootPath, want.RootPath)
	}
	if got.Version != SchemaVersion {
		t.Errorf("Version: got %d, want %d", got.Version, SchemaVersion)
	}
}

// TestSaveCreatesParentDirectories covers a new machine, which has no
// ~/.config/monogrove yet.
func TestSaveCreatesParentDirectories(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "deeply", "nested"))

	if err := Save(&Config{RootPath: "/x"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	p, _ := Path()
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("expected file at %s: %v", p, err)
	}
}

// TestPathRespectsXDG checks that XDG_CONFIG_HOME is used when it is set.
func TestPathRespectsXDG(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/tmp/xdg-test")
	p, err := Path()
	if err != nil {
		t.Fatalf("Path: %v", err)
	}
	want := "/tmp/xdg-test/monogrove/config.json"
	if p != want {
		t.Errorf("got %q, want %q", p, want)
	}
}

// TestPathFallsBackToHomeConfig checks that ~/.config, the XDG default, is
// used when XDG_CONFIG_HOME is unset.
func TestPathFallsBackToHomeConfig(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	p, err := Path()
	if err != nil {
		t.Fatalf("Path: %v", err)
	}
	home, _ := os.UserHomeDir()
	want := filepath.Join(home, ".config", "monogrove", "config.json")
	if p != want {
		t.Errorf("got %q, want %q", p, want)
	}
}

// TestLoadInvalidJSONReturnsError checks that a corrupt file isn't treated as
// missing. If it were, the next save would overwrite the user's settings.
func TestLoadInvalidJSONReturnsError(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	p, _ := Path()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil {
		t.Fatal("expected parse error, got nil")
	}
}

// TestSaveStampsSchemaVersion checks that Save sets the version when the
// caller leaves it out.
func TestSaveStampsSchemaVersion(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := Save(&Config{RootPath: "/x"}); err != nil {
		t.Fatal(err)
	}
	p, _ := Path()
	data, _ := os.ReadFile(p)
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if v, _ := raw["version"].(float64); int(v) != SchemaVersion {
		t.Errorf("version field: got %v, want %d", raw["version"], SchemaVersion)
	}
}

// TestSuggestRootsFiltersToExisting checks that only folders that exist are
// suggested.
func TestSuggestRootsFiltersToExisting(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	// Create only "Sites", so the others should be left out.
	if err := os.Mkdir(filepath.Join(home, "Sites"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(home, "Projects"), 0o755); err != nil {
		t.Fatal(err)
	}

	got := SuggestRoots()
	want := []string{
		filepath.Join(home, "Sites"),
		filepath.Join(home, "Projects"),
	}
	if len(got) != len(want) {
		t.Fatalf("got %d suggestions (%v), want %d (%v)", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d]: got %q, want %q", i, got[i], want[i])
		}
	}
}
