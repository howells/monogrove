package registry

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/howells/monogrove/internal/scanner"
)

// npmConfig is the part of the package managers' settings that says where
// packages come from and which registries someone has signed in to.
type npmConfig struct {
	defaultRegistry string
	scopeRegistries map[string]string

	// credentials maps a registry to the Authorization header for it.
	credentials map[string]string

	// signedIn has every registry or @scope with a credential of any kind, even
	// one Monogrove can't use. A name from one of those may be private. The
	// empty key means the credential could apply anywhere.
	signedIn map[string]bool

	// unreadable is set when a settings file couldn't be read. It may name a
	// private registry, so packages that depend on it are looked up nowhere.
	unreadable error
}

func newNPMConfig() npmConfig {
	return npmConfig{
		scopeRegistries: map[string]string{},
		credentials:     map[string]string{},
		signedIn:        map[string]bool{},
	}
}

func (cfg npmConfig) clone() npmConfig {
	cfg.scopeRegistries = maps.Clone(cfg.scopeRegistries)
	cfg.credentials = maps.Clone(cfg.credentials)
	cfg.signedIn = maps.Clone(cfg.signedIn)
	return cfg
}

// loadNPMConfig reads the user's own .npmrc, then the one in the scanned folder.
//
// Files in the scanned folder may choose registries, but only the user's file
// supplies credentials and environment variables. Otherwise a repository
// someone has just cloned could send NPM_TOKEN to its own server. A registry
// address with a password in it is the project's own secret, and is used.
func loadNPMConfig(rootDir string) npmConfig {
	cfg := newNPMConfig()
	if home, err := os.UserHomeDir(); err == nil {
		cfg.readNPMRC(filepath.Join(home, ".npmrc"), true)
	}
	if rootDir != "" {
		cfg.readNPMRC(filepath.Join(rootDir, ".npmrc"), false)
	}
	return cfg
}

// readSettings returns a settings file, or nothing when there isn't one. A link
// to a missing file is a file that can't be read.
func (cfg *npmConfig) readSettings(path string) []byte {
	contents, err := os.ReadFile(path)
	if err == nil {
		return contents
	}
	if _, missing := os.Lstat(path); !errors.Is(missing, fs.ErrNotExist) {
		cfg.cannotRead(err)
	}
	return nil
}

// cannotRead records a settings file that may hold a registry or a credential.
func (cfg *npmConfig) cannotRead(err error) {
	cfg.unreadable = fmt.Errorf("the package registry is unknown, because its settings could not be read: %w", err)
	cfg.signedIn[""] = true
}

// signIn records that there is a credential for a registry. Yarn's address for
// npm is another name for the same packages.
func (cfg *npmConfig) signIn(registry string) {
	key := registryKey(registry)
	if key == "registry.yarnpkg.com" {
		key = registryKey(scanner.PublicRegistry)
	}
	cfg.signedIn[key] = true
}

// npm's names for the settings that sign in to a registry. pnpm adds the last.
var credentialSettings = []string{"_authToken", "_auth", "_password", "username", "certfile", "keyfile", "tokenHelper"}

func (cfg *npmConfig) readNPMRC(path string, trusted bool) {
	for line := range strings.Lines(string(cfg.readSettings(path))) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.Trim(strings.TrimSpace(key), `"'`)
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		if trusted {
			value = expandNPMRCValue(value)
		}

		// A setting for one registry or scope is written before the last colon.
		owner, setting := "", key
		if colon := strings.LastIndex(key, ":"); colon >= 0 {
			owner, setting = key[:colon], key[colon+1:]
		}
		switch {
		case setting == "registry" && owner == "":
			cfg.setRegistry("", value)
		case setting == "registry" && strings.HasPrefix(owner, "@"):
			cfg.setScope(path, owner, value, false)
		case slices.Contains(credentialSettings, setting) && (owner == "" || strings.HasPrefix(owner, "//")):
			cfg.signIn(owner)
			registry := registryKey(owner)
			if !trusted || registry == "" || value == "" || strings.Contains(value, "${") {
				continue
			}
			switch setting {
			case "_authToken":
				cfg.credentials[registry] = "Bearer " + value
			case "_auth":
				cfg.credentials[registry] = "Basic " + value
			}
		}
	}
}

var npmrcVariable = regexp.MustCompile(`\$\{([^}]+)\}`)

// expandNPMRCValue fills in environment variables. Like npm, it leaves one that
// isn't set as it was written.
func expandNPMRCValue(value string) string {
	return npmrcVariable.ReplaceAllStringFunc(value, func(variable string) string {
		if set, ok := os.LookupEnv(variable[2 : len(variable)-1]); ok {
			return set
		}
		return variable
	})
}

// setScope records the settings of an @scope. Someone who names one means its
// packages to come from somewhere in particular, so one without a registry or a
// credential is a mistake, and not a reason to ask npm.
func (cfg *npmConfig) setScope(path, scope, registry string, signedIn bool) {
	if registry == "" && !signedIn {
		cfg.cannotRead(fmt.Errorf("%s has no registry for %s", path, scope))
		return
	}
	cfg.setRegistry(scope, registry)
	if signedIn {
		cfg.signedIn[scope] = true
	}
}

func (cfg *npmConfig) setRegistry(scope, registry string) {
	registry = strings.TrimRight(registry, "/")
	switch registryKey(registry) {
	case registryKey(scanner.PublicRegistry), "registry.yarnpkg.com":
		registry = scanner.PublicRegistry
	}
	switch {
	case registry == "":
	case scope == "":
		cfg.defaultRegistry = registry
	default:
		cfg.scopeRegistries[scope] = registry
	}
}

func (cfg npmConfig) registryFor(packageName, fallback string) string {
	if registry := cfg.scopeRegistries[scopeOf(packageName)]; registry != "" {
		return registry
	}
	if cfg.defaultRegistry != "" {
		return cfg.defaultRegistry
	}
	return strings.TrimRight(fallback, "/")
}

// signedInFor reports whether any credential could apply to a package.
func (cfg npmConfig) signedInFor(packageName, registryURL string) bool {
	if cfg.signedIn[""] || cfg.signedIn[scopeOf(packageName)] {
		return true
	}
	return slices.ContainsFunc(registryKeys(registryURL), func(key string) bool { return cfg.signedIn[key] })
}

// authorizationFor returns the Authorization header for a registry, if any.
func (cfg npmConfig) authorizationFor(registryURL string) string {
	for _, key := range registryKeys(registryURL) {
		if header := cfg.credentials[key]; header != "" {
			return header
		}
	}
	return ""
}

// scopeOf returns "@scope" for a scoped package. For any other it returns a name
// no scope can have.
func scopeOf(packageName string) string {
	scope, _, ok := strings.Cut(packageName, "/")
	if !ok {
		return "unscoped"
	}
	return scope
}

// registryKey is the form in which registries are compared: a host in lower
// case, without its scheme or default port, and a path.
func registryKey(address string) string {
	_, address, _ = strings.Cut(address, "//")
	host, path, _ := strings.Cut(address, "/")
	host = strings.TrimSuffix(strings.ToLower(host), ":443")
	return strings.TrimRight(host+"/"+path, "/")
}

// registryKeys lists the keys whose credentials apply to a registry, the closest
// first. Like npm, a credential covers every path below its own.
func registryKeys(registryURL string) []string {
	parsed, err := url.Parse(registryURL)
	if err != nil || parsed.Host == "" {
		return nil
	}
	keys := []string{}
	// "/team/../other" is not below /team.
	for key := registryKey("//" + parsed.Host + path.Clean("/"+parsed.Path)); ; {
		keys = append(keys, key)
		parent := strings.LastIndex(key, "/")
		if parent < 0 {
			return keys
		}
		key = key[:parent]
	}
}
