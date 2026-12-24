package registry

import (
	"bufio"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

type npmConfig struct {
	defaultRegistry string
	scopeRegistries map[string]string
	authTokens      map[string]string
}

func newNPMConfig() npmConfig {
	return npmConfig{
		scopeRegistries: make(map[string]string),
		authTokens:      make(map[string]string),
	}
}

func loadNPMConfig(rootDir string) npmConfig {
	cfg := newNPMConfig()
	if home, err := os.UserHomeDir(); err == nil {
		readNPMRC(filepath.Join(home, ".npmrc"), &cfg, true, true)
	}
	if rootDir == "" {
		return cfg
	}
	// Workspace files may select registries, but credentials and ambient
	// environment expansion remain user-owned through ~/.npmrc. Otherwise a
	// newly discovered repository could exfiltrate NPM_TOKEN during an
	// automatic scan.
	readNPMRC(filepath.Join(rootDir, ".npmrc"), &cfg, false, false)
	return cfg
}

func readNPMRC(
	path string,
	cfg *npmConfig,
	allowAuth bool,
	expandEnvironment bool,
) {
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if expandEnvironment {
			value = expandNPMRCValue(value)
		} else {
			value = strings.Trim(value, `"'`)
		}
		switch {
		case key == "registry":
			cfg.defaultRegistry = value
		case strings.HasPrefix(key, "@") && strings.HasSuffix(key, ":registry"):
			scope := strings.TrimSuffix(key, ":registry")
			cfg.scopeRegistries[scope] = value
		case allowAuth && strings.HasPrefix(key, "//") && strings.HasSuffix(key, ":_authToken"):
			cfg.authTokens[normalizeRegistryAuthKey(strings.TrimSuffix(key, ":_authToken"))] = value
		}
	}
}

func expandNPMRCValue(value string) string {
	value = strings.Trim(value, `"'`)
	for {
		start := strings.Index(value, "${")
		if start < 0 {
			return value
		}
		end := strings.Index(value[start+2:], "}")
		if end < 0 {
			return value
		}
		end += start + 2
		name := value[start+2 : end]
		value = value[:start] + os.Getenv(name) + value[end+1:]
	}
}

func normalizeRegistryAuthKey(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "http:")
	raw = strings.TrimPrefix(raw, "https:")
	raw = strings.TrimPrefix(raw, "//")
	raw = strings.TrimSuffix(raw, "/")
	return raw
}

func (cfg npmConfig) registryFor(packageName, fallback string) string {
	if strings.HasPrefix(packageName, "@") {
		if slash := strings.Index(packageName, "/"); slash > 0 {
			if registry := cfg.scopeRegistries[packageName[:slash]]; registry != "" {
				return strings.TrimRight(registry, "/")
			}
		}
	}
	if cfg.defaultRegistry != "" {
		return strings.TrimRight(cfg.defaultRegistry, "/")
	}
	return strings.TrimRight(fallback, "/")
}

func (cfg npmConfig) authTokenFor(registryURL string) string {
	if len(cfg.authTokens) == 0 {
		return ""
	}
	u, err := url.Parse(registryURL)
	if err != nil {
		return ""
	}
	key := normalizeRegistryAuthKey(u.Host + u.Path)
	if token := cfg.authTokens[key]; token != "" {
		return token
	}
	if token := cfg.authTokens[u.Host]; token != "" {
		return token
	}
	return ""
}
