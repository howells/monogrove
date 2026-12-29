package scanner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// parseLockfile reads a project's lockfile into one of two layouts: npm's,
// keyed by node_modules path, or pnpm's, keyed by name@version. Bun nests
// packages the way npm does, and Yarn resolves ranges the way pnpm does.
func parseLockfile(root string, manager PackageManager, contents []byte, readFile func(string) ([]byte, error)) (*graphLock, error) {
	switch manager {
	case PNPM:
		var lock struct {
			graphLock    `yaml:",inline"`
			pnpmLockfile `yaml:",inline"`
		}
		if err := yaml.Unmarshal(pnpmMainDocument(contents), &lock); err != nil {
			return nil, err
		}
		lock.graphLock.Importers = lock.pnpmLockfile.importers(lock.LockfileVersion)
		if lock.Snapshots == nil && pnpm9(lock.LockfileVersion) {
			lock.Snapshots = map[string]graphPackage{}
		}
		return &lock.graphLock, nil
	case Bun:
		return parseBunLockfile(contents)
	case Yarn:
		return parseYarnLockfile(root, contents, readFile)
	default:
		lock := &graphLock{}
		return lock, json.Unmarshal(contents, lock)
	}
}

// layout is the package manager whose lockfile layout parseLockfile produces.
func (pm PackageManager) layout() PackageManager {
	switch pm {
	case Bun:
		return NPM
	case Yarn:
		return PNPM
	default:
		return pm
	}
}

func parseBunLockfile(contents []byte) (*graphLock, error) {
	var bun struct {
		LockfileVersion *int                         `json:"lockfileVersion"`
		Workspaces      map[string]graphPackage      `json:"workspaces"`
		Packages        map[string][]json.RawMessage `json:"packages"`
	}
	if err := json.Unmarshal(jsonWithoutTrailingCommas(contents), &bun); err != nil {
		return nil, err
	}
	if bun.LockfileVersion == nil {
		return nil, fmt.Errorf("lockfile version missing")
	}
	if *bun.LockfileVersion > 2 {
		return nil, fmt.Errorf("bun.lock version %d is newer than Monogrove can read", *bun.LockfileVersion)
	}
	lock := &graphLock{LockfileVersion: 3, Packages: map[string]graphPackage{}}
	workspaces := map[string]string{}
	for dir, workspace := range bun.Workspaces {
		lock.Packages[dir] = workspace
		if dir != "" {
			workspaces[workspace.Name] = dir
		}
	}
	for key, fields := range bun.Packages {
		if key == "" || len(fields) == 0 {
			return nil, fmt.Errorf("bun.lock entry %q is empty", key)
		}
		var spec string
		if err := json.Unmarshal(fields[0], &spec); err != nil {
			return nil, fmt.Errorf("bun.lock entry %q: %w", key, err)
		}
		name, source := splitPackageSpec(spec)
		if dir, ok := strings.CutPrefix(source, "workspace:"); ok {
			lock.Packages[bunPackagePath(key, workspaces)] = graphPackage{Link: true, Resolved: dir}
			continue
		}
		var entry graphPackage
		if len(fields) > 1 {
			// The tarball's address, when it isn't on npm.
			_ = json.Unmarshal(fields[1], &entry.Resolved)
		}
		for _, field := range fields[1:] {
			if bytes.HasPrefix(bytes.TrimSpace(field), []byte("{")) {
				if err := json.Unmarshal(field, &entry); err != nil {
					return nil, fmt.Errorf("bun.lock entry %q: %w", key, err)
				}
				break
			}
		}
		entry.Name = name
		// A tarball, Git or folder source names no published version to check.
		if !strings.ContainsAny(source, ":/") {
			entry.Version = source
		} else if entry.Resolved == "" {
			entry.Resolved = source
		}
		lock.Packages[bunPackagePath(key, workspaces)] = entry
	}
	return lock, nil
}

// bunPackagePath turns "web/@scope/a/b" into the node_modules path npm uses. A
// leading workspace name stands for that workspace's directory.
func bunPackagePath(key string, workspaces map[string]string) string {
	names := []string{}
	for rest := key; rest != ""; {
		name, after, _ := strings.Cut(rest, "/")
		if strings.HasPrefix(name, "@") {
			var base string
			base, after, _ = strings.Cut(after, "/")
			name += "/" + base
		}
		names = append(names, name)
		rest = after
	}
	dir := ""
	if workspace, ok := workspaces[names[0]]; ok && len(names) > 1 {
		dir, names = workspace, names[1:]
	}
	for _, name := range names {
		dir = path.Join(dir, "node_modules", name)
	}
	return dir
}

// jsonWithoutTrailingCommas makes bun.lock, which is JSON plus trailing commas,
// readable by encoding/json.
func jsonWithoutTrailingCommas(contents []byte) []byte {
	out := make([]byte, 0, len(contents))
	quoted, comma := false, -1
	for i := 0; i < len(contents); i++ {
		c := contents[i]
		switch {
		case quoted:
			if c == '\\' && i+1 < len(contents) {
				out = append(out, c)
				i++
				c = contents[i]
			} else if c == '"' {
				quoted = false
			}
		case c == '"':
			quoted, comma = true, -1
		case c == ',':
			comma = len(out)
		case c == '}' || c == ']':
			if comma >= 0 {
				out[comma] = ' '
			}
			comma = -1
		case c != ' ' && c != '\t' && c != '\n' && c != '\r':
			comma = -1
		}
		out = append(out, c)
	}
	return out
}

type yarnEntry struct {
	Version              string            `yaml:"version"`
	Resolution           string            `yaml:"resolution"` // since Yarn 2
	Resolved             string            `yaml:"-"`          // Yarn 1
	Dependencies         map[string]string `yaml:"dependencies"`
	OptionalDependencies map[string]string `yaml:"optionalDependencies"`
	PeerDependencies     map[string]string `yaml:"peerDependencies"`
	// Yarn 2 and later list optional dependencies with the rest and mark them here.
	DependenciesMeta map[string]struct {
		Optional bool `yaml:"optional"`
	} `yaml:"dependenciesMeta"`
}

// archive returns the address Yarn 2 and later record for a package whose
// registry doesn't use npm's usual ones.
func (e yarnEntry) archive() string {
	_, bindings, _ := strings.Cut(e.Resolution, "::")
	values, err := url.ParseQuery(bindings)
	if err != nil {
		return ""
	}
	return values.Get("__archiveUrl")
}

// key identifies what an entry installed, in the form pnpmIdentity reads:
// name@version from a registry, and name@address from anywhere else.
func (e yarnEntry) key(name, wanted string) string {
	if e.Resolution != "" {
		_, source := splitPackageSpec(e.Resolution)
		if !publishedSpec(source) {
			return e.Resolution
		}
		if strings.HasPrefix(source, "patch:") {
			// The original can be installed too, with other dependencies.
			return name + "@" + e.Version + "(" + source + ")"
		}
		return name + "@" + e.Version
	}
	if !publishedSpec(wanted) {
		return name + "@" + wanted
	}
	_, published := registryOf(name, e.Resolved)
	// Some registries serve files from addresses unlike npm's.
	if !published && !strings.HasPrefix(e.Resolved, "https://") && !strings.HasPrefix(e.Resolved, "http://") {
		return name + "@" + e.Resolved
	}
	return name + "@" + e.Version
}

// yarnLock finds the entry a requested range resolved to.
type yarnLock struct {
	byRequest  map[string]string          // name@range → name@version
	byName     map[string]map[string]bool // name → every name@version it resolved to
	workspaces map[string]string          // workspace package name → directory
	links      map[string]string          // name@range → workspace directory
	manifests  map[string]yarnEntry       // workspace directory → dependencies
}

func parseYarnLockfile(root string, contents []byte, readFile func(string) ([]byte, error)) (*graphLock, error) {
	entries, modern, err := readYarnEntries(contents)
	if err != nil {
		return nil, err
	}
	yarn := yarnLock{map[string]string{}, map[string]map[string]bool{}, map[string]string{}, map[string]string{}, map[string]yarnEntry{}}
	resolved := map[string]yarnEntry{}
	for requests, entry := range entries {
		requested := strings.Split(requests, ", ")
		if _, dir, ok := strings.Cut(entry.Resolution, "@workspace:"); ok {
			for _, request := range requested {
				yarn.links[request] = dir
			}
			yarn.manifests[dir] = entry
			continue
		}
		name, wanted := splitPackageSpec(requested[0])
		if modern {
			name, _ = splitPackageSpec(entry.Resolution)
		} else {
			// With "resolutions", a plain request can share an alias's entry.
			for _, request := range requested {
				_, spec := splitPackageSpec(request)
				if alias, _, ok := parseNpmAlias(spec); ok {
					name = alias
				}
			}
		}
		if name == "" || entry.Version == "" {
			return nil, fmt.Errorf("yarn.lock entry %q has no version", requests)
		}
		key := entry.key(name, wanted)
		resolved[key] = entry
		for _, request := range requested {
			yarn.byRequest[request] = key
			requestedName, _ := splitPackageSpec(request)
			if yarn.byName[requestedName] == nil {
				yarn.byName[requestedName] = map[string]bool{}
			}
			yarn.byName[requestedName][key] = true
		}
	}
	if !modern {
		if err := yarn.readManifests(root, readFile); err != nil {
			return nil, err
		}
	}

	lock := &graphLock{LockfileVersion: "9", Snapshots: map[string]graphPackage{}, Importers: map[string]pnpmImporter{}}
	for dir, manifest := range yarn.manifests {
		importer := pnpmImporter{Dependencies: map[string]pnpmLockDependency{}}
		for name, wanted := range manifest.PeerDependencies {
			// Only peers that something installed count.
			if version := yarn.resolve(dir, name, wanted); version != "" {
				importer.Dependencies[name] = pnpmLockDependency{Version: version}
			}
		}
		for name, wanted := range manifest.Dependencies {
			importer.Dependencies[name] = pnpmLockDependency{Version: yarn.resolve(dir, name, wanted)}
		}
		lock.Importers[dir] = importer
	}
	for key, entry := range resolved {
		snapshot := graphPackage{Dependencies: map[string]string{}, OptionalDependencies: map[string]string{}}
		if modern {
			snapshot.Resolved = entry.archive()
		} else {
			snapshot.Resolved = entry.Resolved
		}
		for name, wanted := range entry.Dependencies {
			if entry.DependenciesMeta[name].Optional {
				snapshot.OptionalDependencies[name] = yarn.resolve("", name, wanted)
				continue
			}
			snapshot.Dependencies[name] = yarn.resolve("", name, wanted)
		}
		for name, wanted := range entry.OptionalDependencies {
			snapshot.OptionalDependencies[name] = yarn.resolve("", name, wanted)
		}
		lock.Snapshots[key] = snapshot
	}
	return lock, nil
}

// resolve returns name@version, a link to a workspace, or nothing when the
// lockfile does not say which version a range resolved to.
func (y yarnLock) resolve(from, name, wanted string) string {
	link := func(dir string) string {
		relative, err := filepath.Rel(filepath.FromSlash(from), filepath.FromSlash(dir))
		if err != nil {
			return ""
		}
		return "link:" + filepath.ToSlash(relative)
	}
	for _, request := range []string{name + "@" + wanted, name + "@npm:" + wanted} {
		if key, ok := y.byRequest[request]; ok {
			return key
		}
		if dir, ok := y.links[request]; ok {
			return link(dir)
		}
	}
	if dir, ok := y.workspaces[name]; ok {
		return link(dir)
	}
	// "resolutions" in package.json replaces the range that was asked for. Every
	// installed package has an entry, so a name with one entry can only be that.
	if len(y.byName[name]) == 1 {
		for key := range y.byName[name] {
			return key
		}
	}
	return ""
}

// readManifests collects what Yarn 1 leaves out of its lockfile: the workspaces
// and what each one asks for.
func (y yarnLock) readManifests(root string, readFile func(string) ([]byte, error)) error {
	manifests := []string{filepath.Join(root, "package.json")}
	if list := readWorkspacePatterns(root, readFile).of(Yarn); len(list.patterns) > 0 {
		canonicalRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			return err
		}
		workspaces, _, _, err := expandWorkspace(context.Background(), canonicalRoot, canonicalRoot, list)
		if err != nil {
			return err
		}
		root = canonicalRoot
		manifests = append([]string{filepath.Join(root, "package.json")}, workspaces...)
	}
	for _, manifest := range manifests {
		contents, err := readFile(manifest)
		if err != nil {
			return err
		}
		var pkg packageJSON
		if err := json.Unmarshal(contents, &pkg); err != nil {
			return fmt.Errorf("%s: %w", manifest, err)
		}
		relative, err := filepath.Rel(root, filepath.Dir(manifest))
		if err != nil {
			return err
		}
		dir := filepath.ToSlash(relative)
		dependencies := map[string]string{}
		for _, group := range []map[string]string{pkg.DevDependencies, pkg.Dependencies, pkg.OptionalDependencies} {
			for name, wanted := range group {
				dependencies[name] = wanted
			}
		}
		y.manifests[dir] = yarnEntry{Dependencies: dependencies, PeerDependencies: pkg.PeerDependencies}
		if pkg.Name != "" && dir != "." {
			y.workspaces[pkg.Name] = dir
		}
	}
	return nil
}

// IsModernYarnLock reports whether a yarn.lock was written by Yarn 2 or later.
func IsModernYarnLock(contents []byte) bool {
	return bytes.HasPrefix(contents, []byte("__metadata:")) || bytes.Contains(contents, []byte("\n__metadata:"))
}

// readYarnEntries reads both formats: YAML since Yarn 2, and Yarn 1's own.
func readYarnEntries(contents []byte) (entries map[string]yarnEntry, modern bool, err error) {
	if IsModernYarnLock(contents) {
		entries = map[string]yarnEntry{}
		if err := yaml.Unmarshal(contents, &entries); err != nil {
			return nil, true, err
		}
		delete(entries, "__metadata")
		return entries, true, nil
	}
	if !bytes.Contains(contents, []byte("# yarn lockfile v1")) {
		return nil, false, fmt.Errorf("yarn.lock is not in a known format")
	}
	entries = map[string]yarnEntry{}
	key, group := "", ""
	lines := bufio.NewScanner(bytes.NewReader(contents))
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		line := strings.TrimRight(lines.Text(), " \r")
		text := strings.TrimLeft(line, " ")
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		switch indent := len(line) - len(text); indent {
		case 0:
			requests := strings.Split(strings.TrimSuffix(text, ":"), ", ")
			for i := range requests {
				requests[i] = yarnUnquote(requests[i])
			}
			key, group = strings.Join(requests, ", "), ""
			entries[key] = yarnEntry{Dependencies: map[string]string{}, OptionalDependencies: map[string]string{}}
		case 2, 4:
			if indent == 2 {
				group = strings.TrimSuffix(text, ":")
			}
			name, value, ok := cutYarnField(text)
			entry, known := entries[key]
			if !known {
				return nil, false, fmt.Errorf("yarn.lock has %q outside an entry", text)
			}
			switch {
			case indent == 2 && ok && name == "version":
				entry.Version = value
				entries[key] = entry
			case indent == 2 && ok && name == "resolved":
				entry.Resolved = value
				entries[key] = entry
			case indent == 4 && ok && group == "dependencies":
				entry.Dependencies[name] = value
			case indent == 4 && ok && group == "optionalDependencies":
				entry.OptionalDependencies[name] = value
			}
		}
	}
	return entries, false, lines.Err()
}

func cutYarnField(text string) (name, value string, ok bool) {
	end := strings.Index(text, " ")
	if strings.HasPrefix(text, `"`) {
		if end = strings.Index(text[1:], `"`) + 2; end < 2 {
			return "", "", false
		}
	}
	if end < 0 || end >= len(text) {
		return "", "", false
	}
	return yarnUnquote(text[:end]), yarnUnquote(strings.TrimSpace(text[end:])), true
}

func yarnUnquote(text string) string {
	if unquoted, err := strconv.Unquote(text); err == nil {
		return unquoted
	}
	return text
}

// splitPackageSpec splits "@scope/name@range" at the @ that ends the name.
func splitPackageSpec(spec string) (name, wanted string) {
	if spec == "" {
		return "", ""
	}
	at := strings.Index(spec[1:], "@")
	if at < 0 {
		return spec, ""
	}
	return spec[:at+1], spec[at+2:]
}
