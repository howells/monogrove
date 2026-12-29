package cache

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestStoreKeepsEntriesBetweenRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "registry-cache.json")
	now := time.Now()
	if err := New[Package](path, time.Hour).Set(map[string]Package{
		"next":  {LatestVersion: "16.0.0", FetchedAt: now},
		"react": {LatestVersion: "19.0.0", FetchedAt: now},
	}); err != nil {
		t.Fatal(err)
	}
	reopened := New[Package](path, time.Hour)
	for name, want := range map[string]string{"next": "16.0.0", "react": "19.0.0"} {
		if got, ok := reopened.Get(name); !ok || got.LatestVersion != want {
			t.Errorf("%s = %+v, %v, want %s", name, got, ok, want)
		}
	}
}

func TestOutOfDateEntriesAreOnlyReturnedWhenAskedFor(t *testing.T) {
	store := New[Package](filepath.Join(t.TempDir(), "registry-cache.json"), time.Hour)
	if err := store.Set(map[string]Package{"react": {LatestVersion: "19.0.0", FetchedAt: time.Now().Add(-2 * time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.Get("react"); ok {
		t.Error("Get returned an entry that is out of date")
	}
	if _, ok := store.GetAny("react"); !ok {
		t.Error("GetAny did not return it")
	}
}

func TestADamagedCacheIsReplaced(t *testing.T) {
	for name, contents := range map[string]string{"cut short": `{"react":`, "empty": "", "null": "null"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "registry-cache.json")
			if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
			store := New[Package](path, time.Hour)
			if _, ok := store.Get("react"); ok {
				t.Fatal("found an entry in a damaged cache")
			}
			if err := store.Set(map[string]Package{"react": {LatestVersion: "19.0.0", FetchedAt: time.Now()}}); err != nil {
				t.Fatal(err)
			}
			if _, ok := store.Get("react"); !ok {
				t.Fatal("the cache did not recover")
			}
		})
	}
}

func TestWritersKeepEachOthersEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "registry-cache.json")
	var writers sync.WaitGroup
	for i := range 16 {
		writers.Go(func() {
			entry := map[string]Package{fmt.Sprint(i): {LatestVersion: "1.0.0", FetchedAt: time.Now()}}
			if err := New[Package](path, time.Hour).Set(entry); err != nil {
				t.Error(err)
			}
		})
	}
	writers.Wait()
	store := New[Package](path, time.Hour)
	for i := range 16 {
		if _, ok := store.Get(fmt.Sprint(i)); !ok {
			t.Errorf("entry %d was lost", i)
		}
	}
}

func TestAnOlderLookupDoesNotReplaceANewerOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "registry-cache.json")
	store := New[Package](path, time.Hour)
	for version, fetched := range map[string]time.Time{"2.0.0": time.Now(), "1.0.0": time.Now().Add(-time.Minute)} {
		if err := store.Set(map[string]Package{"react": {LatestVersion: version, FetchedAt: fetched}}); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := store.Get("react"); got.LatestVersion != "2.0.0" {
		t.Errorf("kept %s, want the newer 2.0.0", got.LatestVersion)
	}
}

func TestOldEntriesAreRemoved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "registry-cache.json")
	month := time.Now().Add(-31 * 24 * time.Hour)
	if err := New[Package](path, time.Hour).Set(map[string]Package{"old": {FetchedAt: month}}); err != nil {
		t.Fatal(err)
	}
	store := New[Package](path, time.Hour)
	if err := store.Set(map[string]Package{"new": {FetchedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.GetAny("old"); ok {
		t.Error("an entry from last month is still in the file")
	}
}
