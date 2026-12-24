package registry

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/howells/monogrove/internal/scanner"
	"gopkg.in/yaml.v3"
)

// UseRegistries sets the registry for packages whose projects don't use the
// default one, replacing any set before.
func (c *Client) UseRegistries(registries map[string]string) {
	c.registriesMu.Lock()
	defer c.registriesMu.Unlock()
	c.registries = registries
}

func (c *Client) registryFor(packageName string) string {
	c.registriesMu.RLock()
	registry := c.registries[packageName]
	c.registriesMu.RUnlock()
	switch registry {
	case "":
		return c.npmConfig.registryFor(packageName, c.baseURL)
	case scanner.PublicRegistry:
		return c.baseURL
	default:
		return registry
	}
}

// PackageRegistries finds the packages that don't come from the default
// registry. The lockfile's own record is the best evidence, then the settings
// of the project that asks for the package. A name is only treated as private
// when no project gets it from anywhere public.
func PackageRegistries(projects []scanner.Project, nodes []scanner.ResolvedNode) map[string]string {
	type use struct{ project, name string }
	configs := map[string]npmConfig{}
	seen := map[string]map[string]bool{}
	located := map[use]bool{}
	add := func(name, registry string) {
		if seen[name] == nil {
			seen[name] = map[string]bool{}
		}
		seen[name][strings.TrimRight(registry, "/")] = true
	}
	for _, project := range projects {
		configs[project.Path] = projectConfig(project)
	}
	for _, node := range nodes {
		located[use{node.ProjectPath, node.Name}] = true
		registry := node.Registry
		if registry == "" {
			registry = configs[node.ProjectPath].registryFor(node.Name, "")
		}
		add(node.Name, registry)
	}
	for _, project := range projects {
		for _, dep := range project.Dependencies {
			name := dep.RegistryPackageName()
			if !dep.Unpublished && !located[use{project.Path, name}] {
				add(name, configs[project.Path].registryFor(name, ""))
			}
		}
	}
	registries := map[string]string{}
	for name, found := range seen {
		switch {
		case found[scanner.PublicRegistry]:
			registries[name] = scanner.PublicRegistry
		case found[""]: // the default
		default:
			choices := []string{}
			for registry := range found {
				choices = append(choices, registry)
			}
			registries[name] = slices.Min(choices)
		}
	}
	return registries
}

// projectConfig reads the registries a project selects, for itself or for its
// whole monorepo. Tokens in these files are ignored; see loadNPMConfig.
func projectConfig(project scanner.Project) npmConfig {
	cfg := newNPMConfig()
	dirs := []string{project.Path}
	if project.MonorepoRoot != "" && project.MonorepoRoot != project.Path {
		dirs = []string{project.MonorepoRoot, project.Path}
	}
	for _, dir := range dirs {
		readNPMRC(filepath.Join(dir, ".npmrc"), &cfg, false, false)
		switch project.PackageManager {
		case scanner.Yarn:
			readYarnConfig(dir, &cfg)
		case scanner.Bun:
			readBunConfig(dir, &cfg)
		}
	}
	return cfg
}

var yarn1Registry = regexp.MustCompile(`(?m)^"?(?:(@[^:"\s]+):)?registry"?\s+"?([^"\s]+)`)

func readYarnConfig(dir string, cfg *npmConfig) {
	if contents, err := os.ReadFile(filepath.Join(dir, ".yarnrc")); err == nil {
		for _, match := range yarn1Registry.FindAllStringSubmatch(string(contents), -1) {
			cfg.setRegistry(match[1], match[2])
		}
	}
	contents, err := os.ReadFile(filepath.Join(dir, ".yarnrc.yml"))
	if err != nil {
		return
	}
	var yarn struct {
		Registry string `yaml:"npmRegistryServer"`
		Scopes   map[string]struct {
			Registry string `yaml:"npmRegistryServer"`
		} `yaml:"npmScopes"`
	}
	if yaml.Unmarshal(contents, &yarn) != nil {
		return
	}
	cfg.setRegistry("", yarn.Registry)
	for scope, settings := range yarn.Scopes {
		cfg.setRegistry("@"+scope, settings.Registry)
	}
}

func readBunConfig(dir string, cfg *npmConfig) {
	var bun struct {
		Install struct {
			Registry any            `toml:"registry"`
			Scopes   map[string]any `toml:"scopes"`
		} `toml:"install"`
	}
	if _, err := toml.DecodeFile(filepath.Join(dir, "bunfig.toml"), &bun); err != nil {
		return
	}
	cfg.setRegistry("", bunRegistryURL(bun.Install.Registry))
	for scope, registry := range bun.Install.Scopes {
		cfg.setRegistry("@"+strings.TrimPrefix(scope, "@"), bunRegistryURL(registry))
	}
}

// bunRegistryURL reads a registry given as an address or as a table with one.
func bunRegistryURL(value any) string {
	if table, ok := value.(map[string]any); ok {
		value = table["url"]
	}
	address, _ := value.(string)
	return address
}

func (cfg *npmConfig) setRegistry(scope, registry string) {
	switch {
	case registry == "":
	case scope == "":
		cfg.defaultRegistry = registry
	default:
		cfg.scopeRegistries[scope] = registry
	}
}
