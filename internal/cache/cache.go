// Package cache keeps what Monogrove looked up between runs, one JSON file per
// kind of lookup.
package cache

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Package is the part of a package's npm metadata that Monogrove uses.
type Package struct {
	LatestVersion string         `json:"latestVersion"`
	Versions      []string       `json:"versions,omitempty"`
	MajorTips     map[int]string `json:"majorTips,omitempty"` // Major → latest stable patch
	FetchedAt     time.Time      `json:"fetchedAt"`
}

// Fetched is when the metadata was looked up.
func (p Package) Fetched() time.Time { return p.FetchedAt }

// Advisories is what the advisory service said about one package. The advisory
// package encodes and decodes the JSON, so this one doesn't import its types.
type Advisories struct {
	Advisories json.RawMessage `json:"advisories"`
	FetchedAt  time.Time       `json:"fetchedAt"`
}

// Fetched is when the advisories were looked up.
func (a Advisories) Fetched() time.Time { return a.FetchedAt }

// Entry is anything a Store can hold.
type Entry interface{ Fetched() time.Time }

// Store is a JSON file of entries that go out of date after ttl. The app and the
// command line can use the same file at once.
type Store[E Entry] struct {
	path    string
	ttl     time.Duration
	mu      sync.Mutex
	entries map[string]E // nil until the file is read
}

// New creates a store at path.
func New[E Entry](path string, ttl time.Duration) *Store[E] {
	return &Store[E]{path: path, ttl: ttl}
}

// Open creates a store in Monogrove's folder in the user's cache directory.
func Open[E Entry](name string, ttl time.Duration) (*Store[E], error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return nil, fmt.Errorf("finding the cache folder: %w", err)
	}
	return New[E](filepath.Join(dir, "monogrove", name), ttl), nil
}

// Get returns an entry that is still in date.
func (s *Store[E]) Get(key string) (E, bool) {
	entry, ok := s.GetAny(key)
	if !ok || time.Since(entry.Fetched()) > s.ttl {
		var none E
		return none, false
	}
	return entry, true
}

// GetAny returns an entry whatever its age, for use after a failed refresh.
func (s *Store[E]) GetAny(key string) (E, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = map[string]E{}
		// A cache that can't be read is an empty one: everything in it can be
		// looked up again.
		if data, err := os.ReadFile(s.path); err == nil && (json.Unmarshal(data, &s.entries) != nil || s.entries == nil) {
			s.entries = map[string]E{}
		}
	}
	entry, ok := s.entries[key]
	return entry, ok
}

// Set stores entries, keeping what other processes have added to the file.
func (s *Store[E]) Set(entries map[string]E) error {
	if len(entries) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := merge(s.path, entries); err != nil {
		return fmt.Errorf("writing cache: %w", err)
	}
	s.entries = nil
	return nil
}

// Reload forgets what was read, to pick up entries other processes have added.
func (s *Store[E]) Reload() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = nil
}
