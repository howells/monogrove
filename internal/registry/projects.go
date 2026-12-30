package registry

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/howells/monogrove/internal/scanner"
	"gopkg.in/yaml.v3"
)

// source is where the scanned projects get a package from.
type source struct {
	registry string
	signedIn bool
	err      error // why the registry isn't known
}

func (s source) public() bool { return s.registry == scanner.PublicRegistry && !s.signedIn }

// sourceOf returns where a package comes from, given the registry its lockfile
// names, if any. A lockfile can name the server a private registry keeps its
// files on, so the registry in the settings comes before any but npm's.
//
// A package installed from npm can be looked up there even if the settings can't
// be read: npm has already been asked for it.
func (cfg npmConfig) sourceOf(name, locked, fallback string) source {
	registry := cfg.registryFor(name, fallback)
	switch {
	case locked == scanner.PublicRegistry, locked != "" && registry == scanner.PublicRegistry:
		registry = locked
	case cfg.unreadable != nil:
		return source{signedIn: true, err: cfg.unreadable}
	}
	return source{registry: registry, signedIn: cfg.signedInFor(name, registry)}
}

// UseProjects works out where the projects get each of their packages, replacing
// what an earlier call found.
//
// Projects can disagree about a name. One of them having installed it from npm
// without signing in shows that it is public. Settings alone don't: a project
// that was never installed may just be missing them. So any sign that the name
// is private comes before those. Among those signs, a registry it was installed
// from comes first: it already knows the name, so it can be asked for versions.
func (c *Client) UseProjects(projects []scanner.Project, nodes []scanner.ResolvedNode) {
	type claim struct {
		source
		installed bool
	}
	trust := func(c claim) int {
		switch {
		case c.installed && c.public():
			return 0
		case c.installed && c.err == nil:
			return 1
		case !c.public():
			return 2
		default:
			return 3
		}
	}
	best := map[string]claim{}
	add := func(name string, found claim) {
		known, ok := best[name]
		if !ok || cmp.Or(cmp.Compare(trust(found), trust(known)), cmp.Compare(found.registry, known.registry)) < 0 {
			best[name] = found
		}
	}

	c.loadPermissions()
	shared := c.settings()
	if c.rootDir != "" {
		shared = loadNPMConfig(c.rootDir) // someone may have signed in since
	}
	configs := map[string]npmConfig{}
	for _, project := range projects {
		configs[project.Path] = c.projectConfig(shared, project)
	}
	type use struct{ project, name string }
	installed := map[use]bool{}
	for _, node := range nodes {
		installed[use{node.ProjectPath, node.Name}] = true
		add(node.Name, claim{configs[node.ProjectPath].sourceOf(node.Name, node.Registry, scanner.PublicRegistry), true})
	}
	for _, project := range projects {
		for _, dep := range project.Dependencies {
			name := dep.RegistryPackageName()
			switch {
			case dep.Unpublished || installed[use{project.Path, name}]:
			case dep.Doubt != "":
				add(name, claim{source{signedIn: true, err: errors.New(dep.Doubt)}, false})
			default:
				add(name, claim{configs[project.Path].sourceOf(name, "", scanner.PublicRegistry), false})
			}
		}
	}

	sources := make(map[string]source, len(best))
	for name, claim := range best {
		sources[name] = claim.source
	}
	c.settingsMu.Lock()
	defer c.settingsMu.Unlock()
	c.npmConfig, c.sources = shared, sources
}

// HasProjects reports whether UseProjects has been called.
func (c *Client) HasProjects() bool {
	c.settingsMu.RLock()
	defer c.settingsMu.RUnlock()
	return c.sources != nil
}

// sourceOf returns where a package comes from: what the projects say, or the
// user's own settings for a package none of them has.
func (c *Client) sourceOf(packageName string) source {
	c.settingsMu.RLock()
	settings := c.npmConfig
	found, ok := c.sources[packageName]
	c.settingsMu.RUnlock()
	if !ok {
		return settings.sourceOf(packageName, "", c.baseURL)
	}
	if found.registry == scanner.PublicRegistry {
		found.registry = c.baseURL
	}
	return found
}

func (c *Client) registryFor(packageName string) string { return c.sourceOf(packageName).registry }

// projectConfig adds to the shared settings those that apply to a project, from
// every folder above it.
func (c *Client) projectConfig(shared npmConfig, project scanner.Project) npmConfig {
	cfg := shared.clone()
	if home, err := os.UserHomeDir(); err == nil && c.rootDir != "" {
		switch project.PackageManager {
		case scanner.Yarn:
			cfg.readYarnConfig(home)
		case scanner.Bun:
			cfg.readBunConfig(filepath.Join(home, ".bunfig.toml"))
		}
	}
	for _, dir := range scanner.SettingsFolders(project.Path) {
		cfg.readNPMRC(filepath.Join(dir, ".npmrc"), false)
		switch project.PackageManager {
		case scanner.PNPM:
			cfg.readPNPMConfig(dir)
		case scanner.Yarn:
			cfg.readYarnConfig(dir)
		case scanner.Bun:
			cfg.readBunConfig(filepath.Join(dir, "bunfig.toml"))
		}
	}
	return cfg
}

func (cfg *npmConfig) readPNPMConfig(dir string) {
	var pnpm struct {
		Registries map[string]string `yaml:"registries"`
	}
	path := filepath.Join(dir, "pnpm-workspace.yaml")
	if err := yaml.Unmarshal(cfg.readSettings(path), &pnpm); err != nil {
		cfg.cannotRead(fmt.Errorf("%s: %w", path, err))
		return
	}
	for scope, registry := range pnpm.Registries {
		if scope == "default" {
			cfg.setRegistry("", registry)
		} else {
			cfg.setScope(path, scope, registry, false)
		}
	}
}

var yarn1Registry = regexp.MustCompile(`(?m)^"?(?:(@[^:"\s]+):)?registry"?\s+"?([^"\s]+)`)

type yarnRegistry struct {
	Server string `yaml:"npmRegistryServer"`
	Token  string `yaml:"npmAuthToken"`
	Ident  string `yaml:"npmAuthIdent"`
}

func (r yarnRegistry) signedIn() bool { return r.Token != "" || r.Ident != "" }

func (cfg *npmConfig) readYarnConfig(dir string) {
	for _, match := range yarn1Registry.FindAllStringSubmatch(string(cfg.readSettings(filepath.Join(dir, ".yarnrc"))), -1) {
		cfg.setRegistry(match[1], match[2])
	}
	var yarn struct {
		yarnRegistry `yaml:",inline"`
		Scopes       map[string]yarnRegistry `yaml:"npmScopes"`
		Registries   map[string]yarnRegistry `yaml:"npmRegistries"`
	}
	path := filepath.Join(dir, ".yarnrc.yml")
	if err := yaml.Unmarshal(cfg.readSettings(path), &yarn); err != nil {
		cfg.cannotRead(fmt.Errorf("%s: %w", path, err))
		return
	}
	cfg.setRegistry("", yarn.Server)
	if yarn.signedIn() {
		cfg.signIn(cfg.registryFor("", scanner.PublicRegistry))
	}
	for scope, settings := range yarn.Scopes {
		cfg.setScope(path, "@"+scope, settings.Server, settings.signedIn())
	}
	for registry, settings := range yarn.Registries {
		if settings.signedIn() {
			cfg.signIn(registry)
		}
	}
}

func (cfg *npmConfig) readBunConfig(path string) {
	var bun struct {
		Install struct {
			Registry any            `toml:"registry"`
			Scopes   map[string]any `toml:"scopes"`
		} `toml:"install"`
	}
	if _, err := toml.Decode(string(cfg.readSettings(path)), &bun); err != nil {
		cfg.cannotRead(fmt.Errorf("%s: %w", path, err))
		return
	}
	registry, signedIn := bunRegistry(bun.Install.Registry)
	cfg.setRegistry("", registry)
	if signedIn {
		cfg.signIn(cfg.registryFor("", scanner.PublicRegistry))
	}
	for name, settings := range bun.Install.Scopes {
		registry, signedIn := bunRegistry(settings)
		cfg.setScope(path, "@"+strings.TrimPrefix(name, "@"), registry, signedIn)
	}
}

// bunRegistry reads a registry given as an address, or as a table that can also
// have a token, or a username and password.
func bunRegistry(value any) (address string, signedIn bool) {
	table, ok := value.(map[string]any)
	if !ok {
		address, _ = value.(string)
		return address, false
	}
	address, _ = table["url"].(string)
	return address, table["token"] != nil || table["password"] != nil
}
