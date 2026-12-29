package updater

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// PnpmInstall is the workspace-root install that applies a catalog edit to every
// package using it.
func PnpmInstall() Command {
	return Command{Name: "pnpm", Args: []string{"install"}}
}

// WriteCatalogVersion changes one entry in catalogFile and returns the file's
// new content. The file is rewritten only when the edit succeeds, and keeps its
// mode. validate is called before each step to check that the paths are still
// the reviewed ones.
func WriteCatalogVersion(ctx context.Context, catalogFile, catalogName, pkg, newValue string, validate func() error) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validate(); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(catalogFile, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", catalogFile, err)
	}
	defer file.Close()
	if err := validateOpenCatalogFile(catalogFile, file); err != nil {
		return nil, err
	}
	content, err := io.ReadAll(file)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", catalogFile, err)
	}
	edited, err := SetCatalogVersion(content, catalogName, pkg, newValue)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validate(); err != nil {
		return nil, err
	}
	// Re-check that the still-open descriptor is the regular file now named
	// by catalogFile. The write then happens through that descriptor, so a
	// later pathname or symlink swap cannot redirect the mutation.
	if err := validateOpenCatalogFile(catalogFile, file); err != nil {
		return nil, err
	}
	if err := file.Truncate(0); err != nil {
		return nil, fmt.Errorf("truncating %s: %w", catalogFile, err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("seeking %s: %w", catalogFile, err)
	}
	if _, err := file.Write(edited); err != nil {
		return nil, fmt.Errorf("writing %s: %w", catalogFile, err)
	}
	if err := file.Sync(); err != nil {
		return nil, fmt.Errorf("syncing %s: %w", catalogFile, err)
	}
	return edited, nil
}

func validateOpenCatalogFile(path string, file *os.File) error {
	pathInfo, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspecting %s: %w", path, err)
	}
	if pathInfo.Mode()&os.ModeSymlink != 0 || !pathInfo.Mode().IsRegular() {
		return fmt.Errorf("catalog path must remain a regular non-symlinked file: %s", path)
	}
	if hasMultipleHardLinks(pathInfo) {
		return fmt.Errorf("catalog path must not have multiple hard links: %s", path)
	}
	openInfo, err := file.Stat()
	if err != nil {
		return fmt.Errorf("inspecting open catalog %s: %w", path, err)
	}
	if !openInfo.Mode().IsRegular() ||
		hasMultipleHardLinks(openInfo) ||
		!os.SameFile(pathInfo, openInfo) {
		return fmt.Errorf("catalog path changed before mutation: %s", path)
	}
	return nil
}

// SetCatalogVersion returns content with the version of pkg in the given pnpm
// catalog replaced by newValue. catalogName is "" for the default catalog.
//
// Only the version's own characters change, so indentation, quoting, comments
// and key order stay as they were. A version written in a way that can't be
// replaced like that, such as across several lines, is an error.
func SetCatalogVersion(content []byte, catalogName, pkg, newValue string) ([]byte, error) {
	node, err := catalogEntry(content, catalogName, pkg)
	if err != nil {
		return nil, err
	}
	cannotEdit := fmt.Errorf("the version of %q in %s has to be changed by hand", pkg, catalogLabel(catalogName))
	// An npm alias keeps the package it points to.
	if target, ok := strings.CutPrefix(node.Value, "npm:"); ok {
		if at := strings.LastIndex(target, "@"); at > 0 {
			target = target[:at]
		}
		newValue = "npm:" + target + "@" + newValue
	}

	lines := strings.SplitAfter(string(content), "\n")
	if node.Kind != yaml.ScalarNode || node.Line > len(lines) {
		return nil, cannotEdit
	}
	line := lines[node.Line-1]
	characters := []rune(line) // which is what Column counts
	if node.Column > len(characters) {
		return nil, cannotEdit
	}
	start := len(string(characters[:node.Column-1]))
	if node.Style&(yaml.SingleQuotedStyle|yaml.DoubleQuotedStyle) != 0 {
		start++
	}
	rest, ok := strings.CutPrefix(line[start:], node.Value)
	if !ok {
		return nil, cannotEdit
	}
	lines[node.Line-1] = line[:start] + newValue + rest
	edited := []byte(strings.Join(lines, ""))

	// Read the result back, because YAML can give characters in the new version
	// a meaning of their own.
	if node, err = catalogEntry(edited, catalogName, pkg); err != nil || node.Value != newValue {
		return nil, cannotEdit
	}
	return edited, nil
}

// catalogEntry finds the version of pkg in a pnpm-workspace.yaml, where the
// catalog itself lists it. One merged in with "<<" belongs to other catalogs too,
// so it doesn't count.
func catalogEntry(content []byte, catalogName, pkg string) (*yaml.Node, error) {
	var file yaml.Node
	if err := yaml.Unmarshal(content, &file); err != nil {
		return nil, fmt.Errorf("reading the catalog: %w", err)
	}
	named := yamlValue(yamlValue(&file, "catalogs"), cmp.Or(catalogName, "default"))
	node := yamlValue(named, pkg)
	if catalogName == "" {
		node = cmp.Or(yamlValue(yamlValue(&file, "catalog"), pkg), node)
	}
	if node == nil {
		return nil, fmt.Errorf("catalog entry %q not found in %s", pkg, catalogLabel(catalogName))
	}
	return node, nil
}

// yamlValue returns the value of a key in a mapping, or nil.
func yamlValue(node *yaml.Node, key string) *yaml.Node {
	if node != nil && node.Kind == yaml.DocumentNode {
		node = node.Content[0]
	}
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func catalogLabel(catalogName string) string {
	if catalogName == "" {
		return "the default catalog"
	}
	return fmt.Sprintf("catalog %q", catalogName)
}
