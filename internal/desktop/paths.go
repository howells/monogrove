package desktop

import (
	"os"
	"path/filepath"
	"strings"
)

func canonicalWorkspaceRoot(root string) (string, error) {
	if root == "" {
		return "", newServiceError(ErrorCodeUnsafePath, "projects folder is empty")
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return "", newServiceError(ErrorCodeUnsafePath, "resolve projects folder: %v", err)
	}
	canonical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", newServiceError(ErrorCodeUnsafePath, "resolve projects folder: %v", err)
	}
	info, err := os.Lstat(canonical)
	if err != nil {
		return "", newServiceError(ErrorCodeUnsafePath, "inspect projects folder: %v", err)
	}
	if !info.IsDir() {
		return "", newServiceError(ErrorCodeUnsafePath, "projects folder is not a directory")
	}
	return filepath.Clean(canonical), nil
}

func validateManifestTarget(root, projectDir string) error {
	canonicalDir, err := validateDirectoryWithinRoot(root, projectDir, "project directory")
	if err != nil {
		return err
	}
	return validateRegularFileWithinRoot(root, filepath.Join(canonicalDir, "package.json"), "project manifest")
}

func validateCatalogTarget(root, installDir, catalogFile string) error {
	if _, err := validateDirectoryWithinRoot(root, installDir, "catalog install directory"); err != nil {
		return err
	}
	return validateRegularFileWithinRoot(root, catalogFile, "catalog file")
}

func validateDirectoryWithinRoot(root, path, label string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", newServiceError(ErrorCodeUnsafePath, "%s must be absolute", label)
	}
	clean := filepath.Clean(path)
	info, err := os.Lstat(clean)
	if err != nil {
		return "", newServiceError(ErrorCodeUnsafePath, "inspect %s: %v", label, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", newServiceError(ErrorCodeUnsafePath, "%s must not be a symlink", label)
	}
	if !info.IsDir() {
		return "", newServiceError(ErrorCodeUnsafePath, "%s is not a directory", label)
	}
	canonical, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", newServiceError(ErrorCodeUnsafePath, "resolve %s: %v", label, err)
	}
	if !pathIsWithinRoot(root, canonical) {
		return "", newServiceError(ErrorCodeUnsafePath, "%s is outside the projects folder", label)
	}
	return canonical, nil
}

func validateRegularFileWithinRoot(root, path, label string) error {
	if !filepath.IsAbs(path) {
		return newServiceError(ErrorCodeUnsafePath, "%s must be absolute", label)
	}
	clean := filepath.Clean(path)
	info, err := os.Lstat(clean)
	if err != nil {
		return newServiceError(ErrorCodeUnsafePath, "inspect %s: %v", label, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return newServiceError(ErrorCodeUnsafePath, "%s must not be a symlink", label)
	}
	if !info.Mode().IsRegular() {
		return newServiceError(ErrorCodeUnsafePath, "%s is not a regular file", label)
	}
	if hasMultipleHardLinks(info) {
		return newServiceError(
			ErrorCodeUnsafePath,
			"%s must not be hard-linked outside the workspace",
			label,
		)
	}
	canonical, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return newServiceError(ErrorCodeUnsafePath, "resolve %s: %v", label, err)
	}
	if !pathIsWithinRoot(root, canonical) {
		return newServiceError(ErrorCodeUnsafePath, "%s is outside the projects folder", label)
	}
	return nil
}

func pathIsWithinRoot(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// HomePath shortens a folder inside the home folder to ~, as a shell would read it.
func HomePath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if relative, err := filepath.Rel(home, path); err == nil && filepath.IsLocal(relative) {
		return filepath.Join("~", relative)
	}
	return path
}
