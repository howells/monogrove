// Package config saves Monogrove's settings to disk.
//
// The Mac app, terminal app and command line share one file, so they agree on
// the projects folder. It lives at $XDG_CONFIG_HOME/monogrove/config.json, or
// ~/.config/monogrove/config.json when that variable isn't set.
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

// Config is the settings file. Released versions of Monogrove read these JSON
// tags, so keep them stable.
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

// Load reads the config file. It returns (nil, nil) when the file does not
// exist, which tells the caller to run first-run setup.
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

// SuggestRoots returns the common project folders that exist on this machine,
// preferred ones first. The terminal app's setup screen and the Mac app's
// welcome screen both offer them.
//
// $HOME is left out on purpose: scanning all of it is slow and takes in Library.
// Callers that want it can append it.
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
