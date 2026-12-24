package updater

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
)

// PnpmInstall is the workspace-root install that applies a catalog edit across
// every consuming package.
func PnpmInstall() Command {
	return Command{Name: "pnpm", Args: []string{"install"}}
}

// RunCatalogUpdate applies a catalog version bump: it surgically edits the
// entry in catalogFile, then runs `pnpm install` at installDir (the workspace
// root) so the lockfile and every consumer pick up the new version. The file
// is only rewritten when the edit succeeds, so a lookup failure leaves it
// untouched. The original file mode is preserved.
func RunCatalogUpdate(ctx context.Context, installDir, catalogFile, catalogName, pkg, newValue string) *UpdateResult {
	return runCatalogUpdateValidated(ctx, installDir, catalogFile, catalogName, pkg, newValue, nil)
}

// RunCatalogUpdateValidated revalidates the catalog and install paths before
// each mutation boundary. The validator is intentionally supplied by the
// desktop service because it owns the canonical workspace root.
func RunCatalogUpdateValidated(ctx context.Context, installDir, catalogFile, catalogName, pkg, newValue string, validate func() error) *UpdateResult {
	return runCatalogUpdateValidated(ctx, installDir, catalogFile, catalogName, pkg, newValue, validate)
}

func runCatalogUpdateValidated(ctx context.Context, installDir, catalogFile, catalogName, pkg, newValue string, validate func() error) *UpdateResult {
	if err := ctx.Err(); err != nil {
		return &UpdateResult{Error: err.Error()}
	}
	if validate != nil {
		if err := validate(); err != nil {
			return &UpdateResult{Error: err.Error()}
		}
	}
	file, err := os.OpenFile(catalogFile, os.O_RDWR, 0)
	if err != nil {
		return &UpdateResult{Error: fmt.Sprintf("opening %s: %v", catalogFile, err)}
	}
	defer file.Close()
	if err := validateOpenCatalogFile(catalogFile, file); err != nil {
		return &UpdateResult{Error: err.Error()}
	}
	content, err := io.ReadAll(file)
	if err != nil {
		return &UpdateResult{Error: fmt.Sprintf("reading %s: %v", catalogFile, err)}
	}
	edited, err := SetCatalogVersion(content, catalogName, pkg, newValue)
	if err != nil {
		return &UpdateResult{Error: err.Error()}
	}
	if err := ctx.Err(); err != nil {
		return &UpdateResult{Error: err.Error()}
	}
	if validate != nil {
		if err := validate(); err != nil {
			return &UpdateResult{Error: err.Error()}
		}
	}
	// Re-check that the still-open descriptor is the regular file now named
	// by catalogFile. The write then happens through that descriptor, so a
	// later pathname or symlink swap cannot redirect the mutation.
	if err := validateOpenCatalogFile(catalogFile, file); err != nil {
		return &UpdateResult{Error: err.Error()}
	}
	if err := file.Truncate(0); err != nil {
		return &UpdateResult{Error: fmt.Sprintf("truncating %s: %v", catalogFile, err)}
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return &UpdateResult{Error: fmt.Sprintf("seeking %s: %v", catalogFile, err)}
	}
	if _, err := file.Write(edited); err != nil {
		return &UpdateResult{Error: fmt.Sprintf("writing %s: %v", catalogFile, err)}
	}
	if err := file.Sync(); err != nil {
		return &UpdateResult{Error: fmt.Sprintf("syncing %s: %v", catalogFile, err)}
	}
	result := runUpdateValidated(ctx, installDir, PnpmInstall(), validate)
	result.MutationApplied = true
	if !result.Success {
		result.OutcomeUnknown = true
	}
	return result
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
// catalog replaced by newValue. catalogName is "" for the default `catalog:`
// block, or the name of an entry under `catalogs:`.
//
// The edit is line-surgical rather than a YAML round-trip: it preserves
// indentation, the key's quote style, the value's quote style, any inline
// comment, and the rest of the file (comments, key ordering, other blocks).
// newValue is the bare replacement version/range (e.g. "^19.2.7"); it inherits
// whatever quoting the original value used. It errors if the catalog or the
// package entry cannot be found, so a caller never silently no-ops.
func SetCatalogVersion(content []byte, catalogName, pkg, newValue string) ([]byte, error) {
	// Preserve the file's original trailing-newline state.
	lines := strings.Split(string(content), "\n")
	wantDefault := catalogName == ""

	inDefault := false  // inside the top-level `catalog:` block
	inCatalogs := false // inside the top-level `catalogs:` block
	inNamed := false    // inside the requested named catalog under `catalogs:`
	namedIndent := -1

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		if indentWidth(line) == 0 {
			// A new top-level key ends any block we were tracking.
			inDefault = wantDefault && topLevelKeyIs(line, "catalog")
			inCatalogs = !wantDefault && topLevelKeyIs(line, "catalogs")
			inNamed = false
			namedIndent = -1
			continue
		}

		e, ok := parseEntry(line)
		if !ok {
			continue
		}

		if wantDefault {
			if inDefault && e.hasValue && e.key == pkg {
				lines[i] = e.withValue(newValue)
				return []byte(strings.Join(lines, "\n")), nil
			}
			continue
		}

		if !inCatalogs {
			continue
		}
		if !e.hasValue {
			// A nested mapping header under `catalogs:` — a named catalog.
			inNamed = e.key == catalogName
			namedIndent = e.indentWidth()
			continue
		}
		if inNamed && e.indentWidth() > namedIndent && e.key == pkg {
			lines[i] = e.withValue(newValue)
			return []byte(strings.Join(lines, "\n")), nil
		}
	}

	return nil, fmt.Errorf("catalog entry %q not found in %s", pkg, catalogLabel(catalogName))
}

func catalogLabel(catalogName string) string {
	if catalogName == "" {
		return "the default catalog"
	}
	return fmt.Sprintf("catalog %q", catalogName)
}

func indentWidth(line string) int {
	return len(line) - len(strings.TrimLeft(line, " "))
}

// topLevelKeyIs reports whether a column-0 line is the mapping key `key:`
// (ignoring a trailing comment), e.g. topLevelKeyIs("catalog:", "catalog").
func topLevelKeyIs(line, key string) bool {
	e, ok := parseEntry(line)
	return ok && !e.hasValue && e.key == key
}

// entry is a parsed "key: value" mapping line broken into pieces that can be
// reassembled losslessly.
type entry struct {
	indent   string // leading spaces
	keyRaw   string // key exactly as written, including any quotes
	key      string // unquoted key, for matching
	sep      string // the ":" and the spaces up to the value
	valueRaw string // value token exactly as written, including any quotes ("" if none)
	trailing string // whitespace + inline comment after the value (or after sep)
	hasValue bool
}

func (e entry) indentWidth() int { return len(e.indent) }

// withValue rebuilds the line with a new bare value, inheriting the original
// value's quote style so the file's formatting is preserved.
func (e entry) withValue(newValue string) string {
	quoted := newValue
	if len(e.valueRaw) >= 2 {
		switch e.valueRaw[0] {
		case '"':
			quoted = `"` + newValue + `"`
		case '\'':
			quoted = "'" + newValue + "'"
		}
	}
	return e.indent + e.keyRaw + e.sep + quoted + e.trailing
}

// parseEntry splits a YAML mapping line into its pieces. It handles quoted or
// bare keys and quoted or bare scalar values, and treats a key with no value
// (a nested mapping header) as hasValue=false. Returns ok=false for lines that
// are not "key:" / "key: value" mappings (e.g. sequence items).
func parseEntry(line string) (entry, bool) {
	var e entry
	i := indentWidth(line)
	e.indent = line[:i]
	rest := line[i:]
	if rest == "" || strings.HasPrefix(rest, "-") {
		return e, false
	}

	// Key: quoted or bare up to the ":".
	if rest[0] == '"' || rest[0] == '\'' {
		q := rest[0]
		j := 1
		for j < len(rest) && rest[j] != q {
			j++
		}
		if j >= len(rest) {
			return e, false // unterminated quote
		}
		e.keyRaw = rest[:j+1]
		e.key = rest[1:j]
		rest = rest[j+1:]
	} else {
		j := strings.IndexByte(rest, ':')
		if j < 0 {
			return e, false
		}
		e.keyRaw = rest[:j]
		e.key = rest[:j]
		rest = rest[j:]
	}

	if rest == "" || rest[0] != ':' {
		return e, false
	}
	rest = rest[1:] // consume ":"

	// Spaces between ":" and the value belong with the separator.
	k := 0
	for k < len(rest) && (rest[k] == ' ' || rest[k] == '\t') {
		k++
	}
	e.sep = ":" + rest[:k]
	rest = rest[k:]

	// No value (or only a comment) => a nested mapping header.
	if rest == "" || strings.HasPrefix(rest, "#") {
		e.trailing = rest
		e.hasValue = false
		return e, true
	}

	// Value token: quoted or bare (up to whitespace).
	if rest[0] == '"' || rest[0] == '\'' {
		q := rest[0]
		j := 1
		for j < len(rest) && rest[j] != q {
			j++
		}
		if j < len(rest) {
			j++ // include closing quote
		}
		e.valueRaw = rest[:j]
		e.trailing = rest[j:]
	} else {
		j := 0
		for j < len(rest) && rest[j] != ' ' && rest[j] != '\t' {
			j++
		}
		e.valueRaw = rest[:j]
		e.trailing = rest[j:]
	}
	e.hasValue = e.valueRaw != ""
	return e, true
}
