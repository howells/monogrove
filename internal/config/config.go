// Package config persists user-configurable Monogrove settings to disk.
//
// One config file is shared by both the desktop app and the CLI/TUI so
// that "the workspace root I picked" agrees across tools. The file lives
// at the standard XDG location ($XDG_CONFIG_HOME/monogrove/config.json,
// falling back to ~/.config/monogrove/config.json), which works fine on
// macOS too — modern macOS conventions don't object to ~/.config, and the
// native app and CLI deliberately share this location.
//
// Versioning: the on-disk schema carries a `version` field. Today only
// v1 exists; future schema changes either bump the version + add a
// migration path here, or treat unknown versions as a fresh config.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// SchemaVersion is the current on-disk format version. Bump when the
// shape of Config changes incompatibly and add a migration in Load.
const SchemaVersion = 1

// Config is the user-facing settings document. Keep the JSON tags stable
// — they're a public contract once shipped.
type Config struct {
	Version  int    `json:"version"`
	RootPath string `json:"rootPath,omitempty"`
}

// Path returns the absolute path of the config file, creating no
// directories. Callers that intend to write should pass the returned
// directory through os.MkdirAll first; Save handles that for them.
func Path() (string, error) {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "monogrove", "config.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("config: cannot determine home directory: %w", err)
	}
	return filepath.Join(home, ".config", "monogrove", "config.json"), nil
}

// Load reads the config file. Returns (nil, nil) when the file does not
// exist — that's the signal to the caller that first-run setup is
// needed. Other read or parse errors propagate.
func Load() (*Config, error) {
	p, err := Path()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("config: read %s: %w", p, err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("config: parse %s: %w", p, err)
	}
	return &cfg, nil
}

// Save writes the config file, creating parent directories as needed.
// Always stamps Version so downstream readers can recognize the schema.
func Save(cfg *Config) error {
	if cfg == nil {
		return errors.New("config: cannot save nil config")
	}
	cfg.Version = SchemaVersion
	p, err := Path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return fmt.Errorf("config: mkdir %s: %w", filepath.Dir(p), err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("config: marshal: %w", err)
	}
	// Trailing newline so editors and `cat` render the file cleanly.
	if err := os.WriteFile(p, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("config: write %s: %w", p, err)
	}
	return nil
}

// SuggestRoots returns common project-root paths that actually exist on
// the user's machine. Used by both the TUI first-run picker and the
// Mac app welcome screen so the suggestion list matches across surfaces.
//
// Order matters — earlier entries are preferred conventions. We do NOT
// include $HOME by default in the suggestion list; offering "your entire
// home directory" as a one-keystroke choice has bitten too many users
// (slow scan, indexes Library, hits Spotlight). Callers that want it
// can append home themselves.
func SuggestRoots() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	candidates := []string{
		filepath.Join(home, "Sites"),
		filepath.Join(home, "Code"),
		filepath.Join(home, "Projects"),
		filepath.Join(home, "Developer"),
		filepath.Join(home, "dev"),
		filepath.Join(home, "work"),
		filepath.Join(home, "src"),
	}
	out := make([]string, 0, len(candidates))
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			out = append(out, p)
		}
	}
	return out
}
