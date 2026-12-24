package cache

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type forceKey struct{}

func Force(ctx context.Context) context.Context { return context.WithValue(ctx, forceKey{}, true) }
func Forced(ctx context.Context) bool           { v, _ := ctx.Value(forceKey{}).(bool); return v }

// AtomicMerge serializes app/CLI writes and preserves entries owned by other
// processes. Rename prevents readers from observing a partially written file.
func AtomicMerge(path string, body []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	merged := map[string]json.RawMessage{}
	if old, err := os.ReadFile(path); err == nil {
		if err = json.Unmarshal(old, &merged); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	next := map[string]json.RawMessage{}
	if err = json.Unmarshal(body, &next); err != nil {
		return err
	}
	for key, value := range next {
		var a, b struct {
			FetchedAt time.Time `json:"fetchedAt"`
		}
		json.Unmarshal(merged[key], &a)
		json.Unmarshal(value, &b)
		if !a.FetchedAt.After(b.FetchedAt) {
			merged[key] = value
		}
	}
	body, err = json.Marshal(merged)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".cache-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(body); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
