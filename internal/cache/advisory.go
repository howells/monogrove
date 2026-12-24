package cache

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// AdvisoryEntry is one cached advisory record. The Advisories field is opaque
// JSON bytes — the advisory package serializes its own typed data into it
// before calling Set, and deserializes after Get. This keeps the cache layer
// free of any vulnerability domain types and avoids cyclic imports.
type AdvisoryEntry struct {
	Name       string          `json:"name"`
	Advisories json.RawMessage `json:"advisories"`
	FetchedAt  time.Time       `json:"fetchedAt"`
}

// AdvisoryStore is a small JSON-backed TTL cache for vulnerability data,
// kept in a separate file from the registry cache.
type AdvisoryStore struct {
	path    string
	ttl     time.Duration
	mu      sync.Mutex
	loaded  bool
	entries map[string]AdvisoryEntry
}

// NewAdvisory creates a cache store at path. Entries older than ttl are
// considered expired and treated as cache misses.
func NewAdvisory(path string, ttl time.Duration) *AdvisoryStore {
	return &AdvisoryStore{
		path:    path,
		ttl:     ttl,
		entries: make(map[string]AdvisoryEntry),
	}
}

// NewDefaultAdvisory creates the default Monogrove advisory cache at
// $XDG_CACHE_HOME/monogrove/advisory-cache.json.
func NewDefaultAdvisory(ttl time.Duration) (*AdvisoryStore, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return nil, fmt.Errorf("finding user cache dir: %w", err)
	}
	return NewAdvisory(filepath.Join(dir, "monogrove", "advisory-cache.json"), ttl), nil
}

// Get returns a cache entry if fresh.
func (s *AdvisoryStore) Get(name string) (AdvisoryEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.loadLocked(); err != nil {
		return AdvisoryEntry{}, false
	}
	entry, ok := s.entries[name]
	if !ok || time.Since(entry.FetchedAt) > s.ttl {
		return AdvisoryEntry{}, false
	}
	return entry, true
}

// Set stores or replaces an entry.
func (s *AdvisoryStore) Set(entry AdvisoryEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.loadLocked(); err != nil {
		return err
	}
	s.entries[entry.Name] = entry
	return s.saveLocked()
}

// SetMany stores entries and writes the cache file once.
func (s *AdvisoryStore) SetMany(entries []AdvisoryEntry) error {
	if len(entries) == 0 {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.loadLocked(); err != nil {
		return err
	}
	for _, entry := range entries {
		s.entries[entry.Name] = entry
	}
	return s.saveLocked()
}

func (s *AdvisoryStore) loadLocked() error {
	if s.loaded {
		return nil
	}
	s.loaded = true

	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("reading advisory cache: %w", err)
	}
	if len(data) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, &s.entries); err != nil {
		return fmt.Errorf("parsing advisory cache: %w", err)
	}
	return nil
}

func (s *AdvisoryStore) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("creating advisory cache dir: %w", err)
	}
	data, err := json.MarshalIndent(s.entries, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding advisory cache: %w", err)
	}
	if err := AtomicMerge(s.path, data); err != nil {
		return fmt.Errorf("writing advisory cache: %w", err)
	}
	return nil
}

// GetAny retains last successful evidence when a refresh fails.
func (s *AdvisoryStore) GetAny(name string) (AdvisoryEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loaded = false
	if err := s.loadLocked(); err != nil {
		return AdvisoryEntry{}, false
	}
	e, ok := s.entries[name]
	return e, ok
}

func (s *AdvisoryStore) Reload() { s.mu.Lock(); s.loaded = false; s.mu.Unlock() }
