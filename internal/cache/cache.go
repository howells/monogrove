// Package cache stores npm registry lookups between Monogrove runs.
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

// Entry is the cacheable subset of npm package metadata.
type Entry struct {
	Name          string         `json:"name"`
	LatestVersion string         `json:"latestVersion"`
	Versions      []string       `json:"versions,omitempty"`
	MajorTips     map[int]string `json:"majorTips,omitempty"` // Major → latest stable patch
	FetchedAt     time.Time      `json:"fetchedAt"`
}

// Store is a small JSON-backed TTL cache.
type Store struct {
	path    string
	ttl     time.Duration
	mu      sync.Mutex
	loaded  bool
	entries map[string]Entry
}

// New creates a cache store at path. Entries older than ttl are ignored.
func New(path string, ttl time.Duration) *Store {
	return &Store{
		path:    path,
		ttl:     ttl,
		entries: make(map[string]Entry),
	}
}

// NewDefault creates Monogrove's default registry cache.
func NewDefault(ttl time.Duration) (*Store, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return nil, fmt.Errorf("finding user cache dir: %w", err)
	}
	return New(filepath.Join(dir, "monogrove", "registry-cache.json"), ttl), nil
}

// Get returns a fresh cache entry.
func (s *Store) Get(name string) (Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.loadLocked(); err != nil {
		return Entry{}, false
	}

	entry, ok := s.entries[name]
	if !ok || time.Since(entry.FetchedAt) > s.ttl {
		return Entry{}, false
	}
	return entry, true
}

// Set stores or replaces an entry.
func (s *Store) Set(entry Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.loadLocked(); err != nil {
		return err
	}
	s.entries[entry.Name] = entry
	return s.saveLocked()
}

// SetMany stores entries and writes the cache file once.
func (s *Store) SetMany(entries []Entry) error {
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

func (s *Store) loadLocked() error {
	if s.loaded {
		return nil
	}
	s.loaded = true

	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("reading cache: %w", err)
	}
	if len(data) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, &s.entries); err != nil {
		return fmt.Errorf("parsing cache: %w", err)
	}
	return nil
}

func (s *Store) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("creating cache dir: %w", err)
	}
	data, err := json.MarshalIndent(s.entries, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding cache: %w", err)
	}
	if err := AtomicMerge(s.path, data); err != nil {
		return fmt.Errorf("writing cache: %w", err)
	}
	return nil
}

// GetAny returns an entry even when it has expired, for use after a failed refresh.
func (s *Store) GetAny(name string) (Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loaded = false
	if err := s.loadLocked(); err != nil {
		return Entry{}, false
	}
	e, ok := s.entries[name]
	return e, ok
}

func (s *Store) Reload() { s.mu.Lock(); s.loaded = false; s.mu.Unlock() }
