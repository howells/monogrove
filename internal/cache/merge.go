package cache

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type forceKey struct{}

// Force makes lookups made with the context ignore what is cached.
func Force(ctx context.Context) context.Context { return context.WithValue(ctx, forceKey{}, true) }

// Forced reports whether the context came from Force.
func Forced(ctx context.Context) bool { v, _ := ctx.Value(forceKey{}).(bool); return v }

// keepFor is how long an entry stays in the file, so that packages nobody uses
// any more don't pile up. It is far longer than any entry is in date for.
const keepFor = 30 * 24 * time.Hour

// merge adds entries to the file at path. A lock stops two processes losing each
// other's entries, and the rename stops a reader seeing half a file.
func merge[E Entry](path string, entries map[string]E) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close() // also releases the lock
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}

	merged := map[string]E{}
	if old, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(old, &merged) != nil || merged == nil {
			merged = map[string]E{} // damaged, so start again
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	maps.DeleteFunc(merged, func(_ string, entry E) bool { return time.Since(entry.Fetched()) > keepFor })
	for key, entry := range entries {
		if old, ok := merged[key]; !ok || !old.Fetched().After(entry.Fetched()) {
			merged[key] = entry
		}
	}
	contents, err := json.Marshal(merged)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".cache-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(contents); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
