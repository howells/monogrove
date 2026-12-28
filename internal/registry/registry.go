// Package registry fetches package metadata from the npm registry, or from the
// registry a project uses instead. It asks for the abbreviated format, which
// leaves out READMEs and other fields Monogrove doesn't need.
package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"

	"github.com/howells/monogrove/internal/cache"
	"github.com/howells/monogrove/internal/config"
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
	httpClient      *http.Client // The HTTP client to use for requests
	baseURL         string       // npm registry URL
	npmConfig       npmConfig
	registriesMu    sync.RWMutex
	registries      map[string]string // package name → registry its projects use
	cache           *cache.Store
	concurrency     int
	githubMu        sync.Mutex
	githubResumes   time.Time // when GitHub takes requests again after refusing one
}

// FetchManyResult separates successful package lookups from per-package errors.
type FetchManyResult struct {
	Packages map[string]*PackageInfo
	Errors   map[string]error
}

// CacheKey scopes registry metadata to the registry URL that produced it.
func CacheKey(registryURL string, packageName string) string {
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

// WithNPMConfigFromRoot honors registry selection from the workspace root's
// .npmrc. UseRegistries adds what each project selects. Authentication and
// environment expansion are accepted only from the user's ~/.npmrc so
// repository-controlled files cannot capture ambient credentials during an
// automatic scan.
func WithNPMConfigFromRoot(rootDir string) Option {
	return func(c *Client) {
		c.npmConfig = loadNPMConfig(rootDir)
	}
}

// WithCache replaces the cache store.
func WithCache(store *cache.Store) Option {
	return func(c *Client) {
		c.cache = store
	}
}

// WithoutCache disables registry caching.
func WithoutCache() Option {
	return func(c *Client) {
		c.cache = nil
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
	if store, err := cache.NewDefault(defaultCacheTTL); err == nil {
		c.cache = store
	}
	for _, opt := range opts {
		opt(c)
	}
	prefs, err := config.LoadReviewPreferences()
	c.permissionError = err
	if err == nil {
		c.permissions = prefs.AdvisoryPermissions
	}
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
		// Skip prereleases, which semver marks with a hyphen
		// (e.g. "6.0.0-beta.1", "5.0.0-rc.2").
		if strings.Contains(v, "-") {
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
	return c.fetchLatest(ctx, packageName, true)
}

func (c *Client) fetchLatest(ctx context.Context, packageName string, writeCache bool) (*PackageInfo, error) {
	if err := updater.ValidatePackageName(packageName); err != nil {
		return nil, err
	}
	registryURL := c.registryFor(packageName)
	cacheKey := CacheKey(registryURL, packageName)
	if c.cache != nil && !cache.Forced(ctx) {
		if entry, ok := c.cache.Get(cacheKey); ok && len(entry.MajorTips) > 0 && len(entry.Versions) > 0 {
			// An entry without MajorTips or Versions came from an older cache
			// format, so it is fetched again.
			return &PackageInfo{
				Name:          packageName,
				LatestVersion: entry.LatestVersion,
				MajorTips:     entry.MajorTips,
				Versions:      entry.Versions,
				FetchedAt:     entry.FetchedAt,
			}, nil
		}
	}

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
	authToken := c.npmConfig.authTokenFor(registryURL)
	if authToken != "" {
		if !registryAllowsCredentials(registryURL) {
			return nil, fmt.Errorf(
				"refusing to send registry credentials over an insecure connection to %s",
				registryHost(registryURL),
			)
		}
		req.Header.Set("Authorization", "Bearer "+authToken)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching %s: %w", packageName, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == 404 {
		if authToken == "" && strings.HasPrefix(packageName, "@") {
			return nil, fmt.Errorf("package %s not found on %s (404); private scoped packages may need npm auth", packageName, registryHost(registryURL))
		}
		return nil, fmt.Errorf("package %s not found on %s (404)", packageName, registryHost(registryURL))
	}
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return nil, fmt.Errorf("authentication required for %s on %s (%d)", packageName, registryHost(registryURL), resp.StatusCode)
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

	info := &PackageInfo{
		Name:          packageName,
		LatestVersion: latest,
		MajorTips:     computeMajorTips(npmResp.Versions),
		Versions:      stableVersions(npmResp.Versions),
		FetchedAt:     time.Now(),
	}
	if writeCache && c.cache != nil {
		_ = c.cache.Set(cache.Entry{
			Name:          cacheKey,
			LatestVersion: info.LatestVersion,
			MajorTips:     info.MajorTips,
			Versions:      info.Versions,
			FetchedAt:     info.FetchedAt,
		})
	}
	return info, nil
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
		fresh  []cache.Entry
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
				info, err := c.fetchLatest(ctx, pkgName, false)
				mu.Lock()
				if err != nil {
					result.Errors[pkgName] = err
					if c.cache != nil {
						if old, ok := c.cache.GetAny(CacheKey(c.registryFor(pkgName), pkgName)); ok {
							result.Packages[pkgName] = &PackageInfo{Name: pkgName, LatestVersion: old.LatestVersion, MajorTips: old.MajorTips, Versions: old.Versions, FetchedAt: old.FetchedAt}
						}
					}
				} else {
					result.Packages[pkgName] = info
					fresh = append(fresh, cache.Entry{
						Name:          CacheKey(c.registryFor(pkgName), pkgName),
						LatestVersion: info.LatestVersion,
						MajorTips:     info.MajorTips,
						Versions:      info.Versions,
						FetchedAt:     info.FetchedAt,
					})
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
		_ = c.cache.SetMany(fresh)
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
	registryURL := c.registryFor(packageName)
	c.permissionMu.RLock()
	defer c.permissionMu.RUnlock()
	if err := c.permissionLoadError(); err != nil {
		return err
	}
	if c.permissions[c.permissionKey(packageName)] {
		return nil
	}

	parsed, err := url.Parse(registryURL)
	public := err == nil && isPublicNPMRegistryURL(parsed)
	// npm only allows private packages under a scope, so being signed in says
	// nothing about a name without one.
	if public && !strings.HasPrefix(packageName, "@") {
		return nil
	}
	if c.npmConfig.authTokenFor(registryURL) != "" {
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
