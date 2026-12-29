package updater

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// PnpmInstall is the workspace-root install that applies a catalog edit to every
// package using it.
func PnpmInstall() Command {
	return Command{Name: "pnpm", Args: []string{"install"}}
}

// WriteCatalogVersion changes one entry in catalogFile and returns the file's
// new content. The new file replaces the old one in one step, so that a full disk
// can't leave half a catalog, and keeps its mode. validate is called before each
// step to check that the paths are still the reviewed ones.
func WriteCatalogVersion(ctx context.Context, catalogFile, catalogName, pkg, newValue string, validate func() error) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validate(); err != nil {
		return nil, err
	}
	file, err := os.Open(catalogFile)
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
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("inspecting %s: %w", catalogFile, err)
	}
	replacement, err := os.CreateTemp(filepath.Dir(catalogFile), ".pnpm-workspace-*.yaml")
	if err != nil {
		return nil, fmt.Errorf("writing %s: %w", catalogFile, err)
	}
	defer os.Remove(replacement.Name()) // gone already if it replaced the catalog
	defer replacement.Close()
	_, err = replacement.Write(edited)
	if err := cmp.Or(err, replacement.Chmod(info.Mode().Perm()), replacement.Sync()); err != nil {
		return nil, fmt.Errorf("writing %s: %w", catalogFile, err)
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validate(); err != nil {
		return nil, err
	}
	if err := validateOpenCatalogFile(catalogFile, file); err != nil {
		return nil, err
	}
	if err := os.Rename(replacement.Name(), catalogFile); err != nil {
		return nil, fmt.Errorf("writing %s: %w", catalogFile, err)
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
	// a meaning of their own, and share an entry between catalogs.
	if after, err := catalogEntry(edited, catalogName, pkg); err != nil || after.Value != newValue || !onlyChange(content, edited, node.Value, newValue) {
		return nil, cannotEdit
	}
	return edited, nil
}

// onlyChange reports whether two versions of a file differ in one value.
func onlyChange(before, after []byte, from, to string) bool {
	var old, edited any
	if yaml.Unmarshal(before, &old) != nil || yaml.Unmarshal(after, &edited) != nil {
		return false
	}
	changes := 0
	var same func(a, b any) bool
	same = func(a, b any) bool {
		switch a := a.(type) {
		case map[string]any:
			b, ok := b.(map[string]any)
			if !ok || len(a) != len(b) {
				return false
			}
			for key, value := range a {
				if other, ok := b[key]; !ok || !same(value, other) {
					return false
				}
			}
			return true
		case []any:
			b, ok := b.([]any)
			return ok && slices.EqualFunc(a, b, same)
		}
		if reflect.DeepEqual(a, b) {
			return true
		}
		changes++
		return fmt.Sprint(a) == from && fmt.Sprint(b) == to
	}
	return same(old, edited) && changes == 1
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
