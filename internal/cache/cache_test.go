package cache

import (
	"path/filepath"
	"testing"
	"time"
)

func TestStorePersistsFreshEntries(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "registry-cache.json")
	store := New(path, time.Hour)

	want := Entry{Name: "next", LatestVersion: "16.0.0", FetchedAt: time.Now()}
	if err := store.Set(want); err != nil {
		t.Fatalf("Set returned error: %v", err)
	}

	reloaded := New(path, time.Hour)
	got, ok := reloaded.Get("next")
	if !ok {
		t.Fatal("Get returned ok=false")
	}
	if got.LatestVersion != want.LatestVersion {
		t.Fatalf("LatestVersion = %q, want %q", got.LatestVersion, want.LatestVersion)
	}
}

func TestStoreIgnoresExpiredEntries(t *testing.T) {
	t.Parallel()

	store := New(filepath.Join(t.TempDir(), "registry-cache.json"), time.Hour)
	if err := store.Set(Entry{Name: "react", LatestVersion: "19.0.0", FetchedAt: time.Now().Add(-2 * time.Hour)}); err != nil {
		t.Fatalf("Set returned error: %v", err)
	}

	if _, ok := store.Get("react"); ok {
		t.Fatal("Get returned ok=true for expired entry")
	}
}

func TestStoreSetManyPersistsEntries(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "registry-cache.json")
	store := New(path, time.Hour)
	now := time.Now()

	if err := store.SetMany([]Entry{
		{Name: "next", LatestVersion: "16.0.0", FetchedAt: now},
		{Name: "react", LatestVersion: "19.0.0", FetchedAt: now},
	}); err != nil {
		t.Fatalf("SetMany returned error: %v", err)
	}

	reloaded := New(path, time.Hour)
	for _, name := range []string{"next", "react"} {
		if _, ok := reloaded.Get(name); !ok {
			t.Fatalf("Get(%q) returned ok=false", name)
		}
	}
}
