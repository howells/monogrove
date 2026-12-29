package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/howells/monogrove/internal/config"
)

var errConfigUsage = errors.New("usage: monogrove config get-root|set-root <path>|path|show")

// runConfig reads or saves the projects folder. The settings are a JSON file
// that can also be edited by hand, which is why `path` exists.
func runConfig(w io.Writer, args []string) error {
	wanted := 1
	if len(args) > 0 && args[0] == "set-root" {
		wanted = 2
	}
	if len(args) != wanted {
		return errConfigUsage
	}
	switch args[0] {
	case "get-root":
		cfg, err := config.Load()
		if err != nil || cfg == nil {
			return err
		}
		fmt.Fprintln(w, cfg.RootPath)
		return nil
	case "set-root":
		expanded, err := expandHome(args[1])
		if err != nil {
			return err
		}
		root, err := filepath.Abs(expanded)
		if err != nil {
			return err
		}
		info, err := os.Stat(root)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s is not a folder", root)
		}
		if err := config.Save(&config.Config{RootPath: root}); err != nil {
			return err
		}
		fmt.Fprintf(w, "Saved root: %s\n", root)
		return nil
	case "path":
		path, err := config.Path()
		if err != nil {
			return err
		}
		fmt.Fprintln(w, path)
		return nil
	case "show":
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		if cfg == nil {
			fmt.Fprintln(w, "{}")
			return nil
		}
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(cfg)
	}
	return errConfigUsage
}
