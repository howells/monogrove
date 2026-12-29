package scanner

import (
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/mod/semver"
)

// publishedSpec reports whether a declared range asks a package registry for a
// package. Workspaces, folders, Git repositories and downloads do not, and the
// names people give those are nobody else's business.
func publishedSpec(spec string) bool {
	spec = strings.TrimSpace(spec)
	if patched, ok := strings.CutPrefix(spec, "patch:"); ok {
		patched, _, _ = strings.Cut(patched, "#")
		if unescaped, err := url.PathUnescape(patched); err == nil {
			patched = unescaped
		}
		_, wanted := splitPackageSpec(patched)
		return publishedSpec(wanted)
	}
	if strings.HasPrefix(spec, "npm:") || strings.HasPrefix(spec, "catalog:") {
		return true
	}
	return !strings.ContainsAny(spec, ":/")
}

// PublicRegistry is npm's own registry.
const PublicRegistry = "https://registry.npmjs.org"

// registryOf works out which registry a lockfile's tarball address belongs to.
// An address without a scheme says nothing, so it counts as published but
// unknown. Git repositories, folders and plain downloads are not published.
func registryOf(name, resolved string) (registry string, published bool) {
	scheme, _, ok := strings.Cut(resolved, "://")
	if !ok {
		return "", !strings.HasPrefix(resolved, "file:")
	}
	if scheme != "https" && scheme != "http" {
		return "", false
	}
	if strings.HasPrefix(resolved, "https://npm.pkg.github.com/download/") {
		return "https://npm.pkg.github.com", true
	}
	// Every other registry serves /name/-/name-version.tgz. GitLab also serves
	// repository downloads from /-/archive/.
	base, file, ok := strings.Cut(resolved, "/-/")
	if !ok || strings.HasPrefix(file, "archive/") {
		return "", false
	}
	// Old lockfiles have npm's addresses without encryption.
	host, _, _ := strings.Cut(strings.TrimPrefix(base, scheme+"://"), "/")
	switch strings.TrimSuffix(strings.ToLower(host), ":443") {
	case "registry.npmjs.org", "registry.yarnpkg.com":
		return PublicRegistry, true
	}
	if trimmed, ok := strings.CutSuffix(base, "/"+name); ok {
		return trimmed, true
	}
	return base, true
}

// publishedVersion returns the version a lockfile entry installed from a
// registry, or nothing when it came from somewhere else. wanted is what the
// package that needs it asked for.
func publishedVersion(layout PackageManager, key, name, wanted string, entry graphPackage) (version, registry string) {
	version = entry.Version
	if layout == PNPM {
		_, version = pnpmIdentity(key)
	}
	registry, published := registryOf(name, entry.Resolved)
	address, err := url.Parse(entry.Resolved)
	if !published && err == nil && (address.Scheme == "https" || address.Scheme == "http") {
		// Some registries serve files from addresses unlike npm's. pnpm's key has
		// a version only for those, and elsewhere a range was asked for.
		if layout == PNPM || publishedSpec(wanted) {
			registry, published = address.Scheme+"://"+address.Host, true
		}
	}
	if !published || !semver.IsValid("v"+version) {
		return "", ""
	}
	return version, registry
}

var folderAddress = regexp.MustCompile(`(?:^|@)(?:file|link|portal):([^#(]+)`)

// localFolder reports whether a lockfile address is a folder on this Mac. That
// is the person's own code, like a workspace, so there is nothing to look up.
func localFolder(address string) bool {
	folder := folderAddress.FindStringSubmatch(address)
	return folder != nil && !strings.HasSuffix(folder[1], ".tgz") && !strings.HasSuffix(folder[1], ".tar.gz")
}
