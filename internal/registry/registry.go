// Package registry fetches package metadata from the npm registry, or from the
// registry a project uses instead. It asks for the abbreviated format, which
// leaves out READMEs and other fields Monogrove doesn't need.
package registry

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"

	"github.com/howells/monogrove/internal/cache"
	"github.com/howells/monogrove/internal/updater"
)

const (
	defaultConcurrency = 4
	defaultCacheTTL    = 24 * time.Hour
	maxResponseBytes   = 64 << 20
)

var (
	// ErrAdvisoryInvalidPackage means the package name failed Monogrove's
	// command-argument validation and is therefore not safe to query.
	ErrAdvisoryInvalidPackage = errors.New("the package name is not valid for advisory lookup")

	// ErrAdvisoryAuthenticatedRegistry means a credential applies to the
	// package's registry. The package name is treated as private even when the
	// registry host is npm, because that credential may grant private access.
	ErrAdvisoryAuthenticatedRegistry = errors.New("you are signed in to the package registry, so the name may be private")

	// ErrAdvisoryCustomRegistry means a package resolves outside the public,
	// unauthenticated npm registry trust boundary.
	ErrAdvisoryCustomRegistry = errors.New("the package registry is not the public npm registry")
)

// PackageInfo holds the version information we got back from npm.
type PackageInfo struct {
	Name          string         // Package name
	LatestVersion string         // The "latest" dist-tag version
	Versions      []string       `json:"versions,omitempty"`
	MajorTips     map[int]string // Major version → latest stable patch (e.g. {4: "4.9.5", 5: "5.6.3"})
	FetchedAt     time.Time      // When we fetched this info
}

// Client looks up packages in the npm registry, a limited number at a time.
type Client struct {
	permissionMu    sync.RWMutex
	permissions     map[string]bool
	permissionError error
	httpClient      *http.Client      // The HTTP client to use for requests
	baseURL         string            // npm registry URL
	rootDir         string            // the scanned folder, empty when no settings are read
	settingsMu      sync.RWMutex      // for the next two, which UseProjects replaces
	npmConfig       npmConfig         // the settings of the user and of the scanned folder
	sources         map[string]source // package name → where its projects get it
	cache           *cache.Store[cache.Package]
	releases        *cache.Store[Release]
	concurrency     int
	githubMu        sync.Mutex
	githubResumes   time.Time // when GitHub takes requests again after refusing one
}

// FetchManyResult separates successful package lookups from per-package errors.
type FetchManyResult struct {
	Packages map[string]*PackageInfo
	Errors   map[string]error
}

// CacheKey scopes registry metadata to the registry URL that produced it. A
// password in the URL stays out of the key, which is written to disk.
func CacheKey(registryURL string, packageName string) string {
	if parsed, err := url.Parse(registryURL); err == nil && parsed.User != nil {
		parsed.User = nil
		registryURL = parsed.String()
	}
	return strings.TrimRight(registryURL, "/") + "\n" + packageName
}

// Option customizes a Client. Tests use these to avoid real network/cache IO.
type Option func(*Client)

// WithHTTPClient replaces the HTTP client.
func WithHTTPClient(httpClient *http.Client) Option {
	return func(c *Client) {
		c.httpClient = httpClient
	}
}

// WithBaseURL replaces the npm registry base URL.
func WithBaseURL(baseURL string) Option {
	return func(c *Client) {
		c.baseURL = baseURL
	}
}

// WithNPMConfigFromRoot uses the package-manager settings of the user and of the
// scanned folder. UseProjects adds those of each project.
func WithNPMConfigFromRoot(rootDir string) Option {
	return func(c *Client) {
		c.rootDir = rootDir
		// The scanner's project paths are absolute, with no symlinks in them.
		if absolute, err := filepath.Abs(rootDir); err == nil {
			c.rootDir = absolute
		}
		if resolved, err := filepath.EvalSymlinks(c.rootDir); err == nil {
			c.rootDir = resolved
		}
		c.npmConfig = loadNPMConfig(c.rootDir)
	}
}

// WithCache replaces the cache store.
func WithCache(store *cache.Store[cache.Package]) Option {
	return func(c *Client) {
		c.cache = store
	}
}

// WithoutCache disables all caching.
func WithoutCache() Option {
	return func(c *Client) {
		c.cache = nil
		c.releases = nil
	}
}

// New creates a registry client with the default limits and cache.
func New(opts ...Option) *Client {
	c := &Client{
		httpClient: &http.Client{
			Timeout:   10 * time.Second,
			Transport: newTransport(),
		},
		baseURL:     "https://registry.npmjs.org",
		npmConfig:   newNPMConfig(),
		concurrency: defaultConcurrency,
	}
	if store, err := cache.Open[cache.Package]("registry-cache.json", defaultCacheTTL); err == nil {
		c.cache = store
	}
	if store, err := cache.Open[Release]("release-cache.json", defaultCacheTTL); err == nil {
		c.releases = store
	}
	for _, opt := range opts {
		opt(c)
	}
	httpClient := *c.httpClient
	httpClient.CheckRedirect = c.checkRedirect
	c.httpClient = &httpClient
	c.loadPermissions()
	return c
}

// npmAbbreviatedResponse is the part of the registry's abbreviated metadata
// that Monogrove reads.
//
// Example response for https://registry.npmjs.org/next (abbreviated):
//
//	{
//	  "name": "next",
//	  "dist-tags": {
//	    "latest": "15.2.4",
//	    "canary": "15.3.0-canary.1",
//	    "rc": "15.2.0-rc.1"
//	  },
//	  ...
//	}
type npmAbbreviatedResponse struct {
	Name     string                     `json:"name"`
	DistTags map[string]string          `json:"dist-tags"`
	Versions map[string]json.RawMessage `json:"versions"`
}

// computeMajorTips walks every published version, skips prereleases, and
// returns the highest patch in each major series.
//
// Example: given versions [4.5.4, 4.9.5, 5.0.0, 5.6.3, 6.0.0-beta.1, 6.0.3]
// returns {4: "4.9.5", 5: "5.6.3", 6: "6.0.3"} (the beta is skipped).
func computeMajorTips(versions map[string]json.RawMessage) map[int]string {
	tips := make(map[int]string)
	for v := range versions {
		if !semver.IsValid("v"+v) || semver.Prerelease("v"+v) != "" {
			continue
		}
		// First dotted component is the major version.
		dotIdx := strings.IndexByte(v, '.')
		if dotIdx <= 0 {
			continue
		}
		major, err := strconv.Atoi(v[:dotIdx])
		if err != nil {
			continue
		}
		existing, ok := tips[major]
		// semver.Compare needs the "v" prefix.
		if !ok || semver.Compare("v"+v, "v"+existing) > 0 {
			tips[major] = v
		}
	}
	return tips
}

// FetchLatest looks up one package's latest version.
func (c *Client) FetchLatest(ctx context.Context, packageName string) (*PackageInfo, error) {
	result, err := c.FetchMany(ctx, []string{packageName}, nil)
	if err != nil {
		return nil, err
	}
	return result.Packages[packageName], result.Errors[packageName]
}

func (c *Client) cached(ctx context.Context, packageName string) (*PackageInfo, bool) {
	if c.cache == nil || cache.Forced(ctx) {
		return nil, false
	}
	entry, ok := c.cache.Get(CacheKey(c.registryFor(packageName), packageName))
	return packageInfo(packageName, entry), ok
}

func packageInfo(name string, entry cache.Package) *PackageInfo {
	return &PackageInfo{
		Name:          name,
		LatestVersion: entry.LatestVersion,
		MajorTips:     entry.MajorTips,
		Versions:      entry.Versions,
		FetchedAt:     entry.FetchedAt,
	}
}

func (c *Client) fetch(ctx context.Context, packageName string) (*PackageInfo, error) {
	if err := updater.ValidatePackageName(packageName); err != nil {
		return nil, err
	}
	source := c.sourceOf(packageName)
	if source.err != nil {
		return nil, source.err
	}
	registryURL := source.registry

	// Build the request URL. Scoped packages like @howells/lint need
	// URL encoding: @howells/lint → @howells%2flint
	encodedName := url.PathEscape(packageName)
	requestURL := fmt.Sprintf("%s/%s", registryURL, encodedName)

	req, err := http.NewRequestWithContext(ctx, "GET", requestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("creating request for %s: %w", packageName, err)
	}

	// Ask for the abbreviated metadata, which is much smaller.
	req.Header.Set("Accept", "application/vnd.npm.install-v1+json")
	if err := c.authorize(req, registryURL); err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching %s: %w", packageName, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == 404 {
		if req.Header.Get("Authorization") == "" && strings.HasPrefix(packageName, "@") {
			return nil, fmt.Errorf("package %s not found on %s (404). If it is private, sign in there first", packageName, registryHost(registryURL))
		}
		return nil, fmt.Errorf("package %s not found on %s (404)", packageName, registryHost(registryURL))
	}
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		if req.Header.Get("Authorization") == "" && req.URL.User == nil {
			return nil, fmt.Errorf("sign in to %s to check %s (%d)", registryHost(registryURL), packageName, resp.StatusCode)
		}
		return nil, fmt.Errorf("%s refused your saved sign-in for %s (%d)", registryHost(registryURL), packageName, resp.StatusCode)
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s returned status %d for %s", registryHost(registryURL), resp.StatusCode, packageName)
	}
	if resp.ContentLength > maxResponseBytes {
		return nil, fmt.Errorf(
			"%s returned oversized metadata for %s",
			registryHost(registryURL),
			packageName,
		)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading response for %s: %w", packageName, err)
	}
	if len(body) > maxResponseBytes {
		return nil, fmt.Errorf(
			"%s returned oversized metadata for %s",
			registryHost(registryURL),
			packageName,
		)
	}

	var npmResp npmAbbreviatedResponse
	if err := json.Unmarshal(body, &npmResp); err != nil {
		return nil, fmt.Errorf("parsing response for %s: %w", packageName, err)
	}

	latest, ok := npmResp.DistTags["latest"]
	if !ok {
		return nil, fmt.Errorf("no 'latest' dist-tag for %s", packageName)
	}

	return &PackageInfo{
		Name:          packageName,
		LatestVersion: latest,
		MajorTips:     computeMajorTips(npmResp.Versions),
		Versions:      stableVersions(npmResp.Versions),
		FetchedAt:     time.Now(),
	}, nil
}

// authorize adds the user's credential for a registry to a request. It refuses
// to send one, or a password in the address, where others could read it.
func (c *Client) authorize(req *http.Request, registryURL string) error {
	header := c.settings().authorizationFor(registryURL)
	if header == "" && req.URL.User == nil {
		return nil
	}
	if !registryAllowsCredentials(registryURL) {
		return fmt.Errorf(
			"refusing to send registry credentials over an insecure connection to %s",
			registryHost(registryURL),
		)
	}
	if header != "" {
		req.Header.Set("Authorization", header)
	}
	return nil
}

// settings returns the settings of the user and of the scanned folder. They are
// replaced when they change, never edited.
func (c *Client) settings() npmConfig {
	c.settingsMu.RLock()
	defer c.settingsMu.RUnlock()
	return c.npmConfig
}

// checkRedirect keeps a credential with the registry it is for. By itself Go
// would also send it to other registries on the same server, to that server's
// subdomains, and without encryption. It would name the package in Referer too.
func (c *Client) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	req.Header.Del("Referer")
	address := req.URL.String()
	if req.Header.Get("Authorization") != c.settings().authorizationFor(address) || !registryAllowsCredentials(address) {
		req.Header.Del("Authorization")
	}
	return nil
}

func registryHost(registryURL string) string {
	parsed, err := url.Parse(registryURL)
	if err != nil || parsed.Host == "" {
		return registryURL
	}
	return parsed.Host
}

func registryAllowsCredentials(registryURL string) bool {
	parsed, err := url.Parse(registryURL)
	if err != nil {
		return false
	}
	if strings.EqualFold(parsed.Scheme, "https") {
		return true
	}
	if !strings.EqualFold(parsed.Scheme, "http") {
		return false
	}
	host := parsed.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// FetchMany looks up several packages at once. A package that fails is recorded
// in Errors, along with its last cached version in Packages if there is one.
// progressFn is called after each package with the number done and the total.
func (c *Client) FetchMany(ctx context.Context, packageNames []string, progressFn func(done, total int)) (*FetchManyResult, error) {
	if c.cache != nil {
		c.cache.Reload()
	}
	var (
		mu     sync.Mutex
		wg     sync.WaitGroup
		jobs   = make(chan string)
		fresh  = map[string]cache.Package{}
		result = &FetchManyResult{
			Packages: make(map[string]*PackageInfo),
			Errors:   make(map[string]error),
		}
		done int
	)

	total := len(packageNames)
	workerCount := c.concurrency
	if workerCount < 1 {
		workerCount = defaultConcurrency
	}
	if total < workerCount {
		workerCount = total
	}

	for range workerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for pkgName := range jobs {
				info, cached := c.cached(ctx, pkgName)
				var err error
				if !cached {
					info, err = c.fetch(ctx, pkgName)
				}
				key := CacheKey(c.registryFor(pkgName), pkgName)
				mu.Lock()
				switch {
				case err != nil:
					result.Errors[pkgName] = err
					if c.cache != nil {
						if old, ok := c.cache.GetAny(key); ok {
							result.Packages[pkgName] = packageInfo(pkgName, old)
						}
					}
				default:
					result.Packages[pkgName] = info
					if !cached {
						fresh[key] = cache.Package{
							LatestVersion: info.LatestVersion,
							MajorTips:     info.MajorTips,
							Versions:      info.Versions,
							FetchedAt:     info.FetchedAt,
						}
					}
				}
				done++
				if progressFn != nil {
					progressFn(done, total)
				}
				mu.Unlock()
			}
		}()
	}

	for _, name := range packageNames {
		select {
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			return result, ctx.Err()
		case jobs <- name:
		}
	}
	close(jobs)

	wg.Wait()
	if c.cache != nil {
		// The lookups worked, so not being able to keep them is no failure.
		_ = c.cache.Set(fresh)
	}
	return result, nil
}

// AdvisoryLookupSkipReason returns nil when a package name may be sent to a
// public advisory service such as OSV. Names from custom registries are kept
// back. So are scoped names when a token applies, because a token on
// registry.npmjs.org can grant access to private packages. A package the user
// has allowed is always sent.
func (c *Client) AdvisoryLookupSkipReason(packageName string) error {
	if err := updater.ValidatePackageName(packageName); err != nil {
		return ErrAdvisoryInvalidPackage
	}
	source := c.sourceOf(packageName)
	c.permissionMu.RLock()
	defer c.permissionMu.RUnlock()
	if err := cmp.Or(source.err, c.permissionLoadError()); err != nil {
		return err
	}
	if c.permissions[c.permissionKey(packageName)] {
		return nil
	}
	return source.privateReason(packageName)
}

// MayBePrivate reports whether a package comes from somewhere that could have
// private ones, even if the user allowed it to be looked up.
func (c *Client) MayBePrivate(packageName string) bool {
	return c.sourceOf(packageName).privateReason(packageName) != nil
}

// privateReason says why a package from this source could be private, or nil.
func (source source) privateReason(packageName string) error {
	if source.err != nil {
		return source.err
	}
	parsed, err := url.Parse(source.registry)
	public := err == nil && isPublicNPMRegistryURL(parsed)
	// npm only allows private packages under a scope, so being signed in says
	// nothing about a name without one.
	if public && !strings.HasPrefix(packageName, "@") {
		return nil
	}
	if source.signedIn {
		return ErrAdvisoryAuthenticatedRegistry
	}
	if !public {
		return ErrAdvisoryCustomRegistry
	}
	return nil
}

// isPublicNPMRegistryURL deliberately checks the whole origin, not only the
// hostname. A lookalike URL with credentials, a custom port/path, or query
// state is a different trust boundary even if URL.Hostname happens to return
// registry.npmjs.org.
func isPublicNPMRegistryURL(parsed *url.URL) bool {
	if parsed == nil || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	if parsed.Scheme != "https" || !strings.EqualFold(parsed.Hostname(), "registry.npmjs.org") {
		return false
	}
	if port := parsed.Port(); port != "" && port != "443" {
		return false
	}
	return parsed.EscapedPath() == "" || parsed.EscapedPath() == "/"
}

// AdvisoryLookupAllowed is AdvisoryLookupSkipReason as a yes or no. Diagnostics
// should use the reason, so a privacy skip is not mistaken for a failed request.
func (c *Client) AdvisoryLookupAllowed(packageName string) bool {
	return c.AdvisoryLookupSkipReason(packageName) == nil
}

func stableVersions(versions map[string]json.RawMessage) []string {
	out := []string{}
	for v := range versions {
		if semver.IsValid("v"+v) && semver.Prerelease("v"+v) == "" {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return semver.Compare("v"+out[i], "v"+out[j]) < 0 })
	return out
}
