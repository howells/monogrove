// Package advisory queries OSV.dev for known security vulnerabilities affecting
// npm packages. It is built like internal/registry: a Client that fetches
// packages concurrently and caches them in a JSON file.
//
// OSV.dev is free, needs no token (the GitHub Advisory API does) and combines
// GHSA, NVD and other sources. Its /v1/querybatch endpoint only returns IDs, so
// getting affected ranges and severity takes one /v1/query per package.
package advisory

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"

	"github.com/howells/monogrove/internal/cache"
)

const (
	defaultBaseURL     = "https://api.osv.dev"
	defaultConcurrency = 20
	defaultTimeout     = 15 * time.Second
	defaultCacheTTL    = time.Hour
)

// Severity uses GHSA's four levels. OSV states severity in more than one way
// (database_specific.severity, CVSS scores), and all of them are converted to
// these.
type Severity string

const (
	SeverityUnknown  Severity = ""
	SeverityLow      Severity = "LOW"
	SeverityModerate Severity = "MODERATE"
	SeverityHigh     Severity = "HIGH"
	SeverityCritical Severity = "CRITICAL"
)

// Rank gives a numeric ordering for comparison. Higher = worse.
func (s Severity) Rank() int {
	switch s {
	case SeverityCritical:
		return 4
	case SeverityHigh:
		return 3
	case SeverityModerate:
		return 2
	case SeverityLow:
		return 1
	}
	return 0
}

// Advisory is one published vulnerability for a single package.
type Advisory struct {
	ID               string         `json:"id"`                         // GHSA-..., CVE-... or MAL-...
	Summary          string         `json:"summary"`                    // one-line description
	Severity         Severity       `json:"severity"`                   // normalized severity
	URL              string         `json:"url,omitempty"`              // primary reference (GHSA URL preferred)
	AffectedRanges   []VersionRange `json:"affectedRanges"`             // versions that are vulnerable
	AffectedVersions []string       `json:"affectedVersions,omitempty"` // named one by one, as malware reports do
	FixedIn          []string       `json:"fixedIn,omitempty"`
}

// VersionRange describes one (introduced, fixed) interval in semver order.
// "Introduced == 0" means "from the very first version". An empty Fixed means
// "still affected in all later versions" (open-ended upper bound).
type VersionRange struct {
	Introduced   string `json:"introduced,omitempty"`
	Fixed        string `json:"fixed,omitempty"`
	LastAffected string `json:"lastAffected,omitempty"`
}

// Affects reports whether the advisory names the given version or has it in one
// of its vulnerable ranges. Empty and unparseable versions return false: we'd
// rather miss a CVE than flag a workspace reference.
func (a *Advisory) Affects(version string) bool {
	if version == "" {
		return false
	}
	for _, r := range a.AffectedRanges {
		if r.contains(version) {
			return true
		}
	}
	installed := normalizeSemver(version)
	return installed != "" && slices.ContainsFunc(a.AffectedVersions, func(affected string) bool {
		return normalizeSemver(affected) == installed
	})
}

func (r VersionRange) contains(version string) bool {
	v := normalizeSemver(version)
	if v == "" {
		return false
	}
	// "introduced" of "0" or empty means no lower bound.
	if r.Introduced != "" && r.Introduced != "0" {
		intro := normalizeSemver(r.Introduced)
		if intro == "" {
			return false
		}
		if semver.Compare(v, intro) < 0 {
			return false
		}
	}
	// An empty Fixed has no upper bound: vulnerable from the introduced point
	// on, or up to a separate last_affected event.
	if r.Fixed != "" {
		fix := normalizeSemver(r.Fixed)
		if fix == "" {
			return false
		}
		if semver.Compare(v, fix) >= 0 {
			return false
		}
	}
	if r.LastAffected != "" {
		last := normalizeSemver(r.LastAffected)
		if last == "" {
			return false
		}
		if semver.Compare(v, last) > 0 {
			return false
		}
	}
	return true
}

// normalizeSemver makes a version comparable via golang.org/x/mod/semver.
// That package requires a leading "v" and strict semver formatting; we
// strip range prefixes and add the "v".
func normalizeSemver(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimLeft(v, "^~>=<")
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	if !semver.IsValid(v) {
		return ""
	}
	return v
}

// FetchManyResult separates successful per-package advisories from per-package
// errors so a single failure doesn't blank the whole result.
type FetchManyResult struct {
	Advisories map[string][]Advisory
	CheckedAt  map[string]time.Time
	Errors     map[string]error
}

// Option customizes a Client.
type Option func(*Client)

// WithHTTPClient overrides the HTTP client (tests use httptest.Server).
func WithHTTPClient(httpClient *http.Client) Option {
	return func(c *Client) { c.httpClient = httpClient }
}

// WithBaseURL overrides the OSV.dev base URL.
func WithBaseURL(baseURL string) Option {
	return func(c *Client) { c.baseURL = baseURL }
}

// WithCache overrides the advisory cache store.
func WithCache(store *cache.AdvisoryStore) Option {
	return func(c *Client) { c.cache = store }
}

// WithoutCache disables advisory caching entirely.
func WithoutCache() Option {
	return func(c *Client) { c.cache = nil }
}

// Client fetches advisories from OSV.dev, a limited number of packages at a
// time, with a JSON file cache keyed by package name.
type Client struct {
	httpClient  *http.Client
	baseURL     string
	cache       *cache.AdvisoryStore
	concurrency int
}

// New creates a Client with the default limits and cache.
func New(opts ...Option) *Client {
	c := &Client{
		httpClient:  &http.Client{Timeout: defaultTimeout},
		baseURL:     defaultBaseURL,
		concurrency: defaultConcurrency,
	}
	if store, err := cache.NewDefaultAdvisory(defaultCacheTTL); err == nil {
		c.cache = store
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// FetchMany fetches advisories for many packages concurrently. Packages with
// no known advisories return an empty slice in the result map (rather than
// being absent), so callers can distinguish "no vulnerabilities" from "not
// queried".
func (c *Client) FetchMany(ctx context.Context, packageNames []string, progressFn func(done, total int)) (*FetchManyResult, error) {
	if c.cache != nil {
		c.cache.Reload()
	}
	var (
		mu     sync.Mutex
		wg     sync.WaitGroup
		jobs   = make(chan string)
		fresh  []cache.AdvisoryEntry
		result = &FetchManyResult{
			Advisories: make(map[string][]Advisory, len(packageNames)),
			Errors:     make(map[string]error),
			CheckedAt:  make(map[string]time.Time),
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
			for name := range jobs {
				checkedAt := time.Now().UTC()
				if c.cache != nil && !cache.Forced(ctx) {
					if e, ok := c.cache.Get(name); ok {
						checkedAt = e.FetchedAt
					}
				}
				advisories, err := c.fetchOneCached(ctx, name, false)
				mu.Lock()
				if err != nil {
					result.Errors[name] = err
					if c.cache != nil {
						if e, ok := c.cache.GetAny(name); ok {
							var previous []Advisory
							if json.Unmarshal(e.Advisories, &previous) == nil {
								result.Advisories[name] = previous
								result.CheckedAt[name] = e.FetchedAt
							}
						}
					}
				} else {
					// Always set: an empty slice means OSV knows of nothing.
					if advisories == nil {
						advisories = []Advisory{}
					}
					result.Advisories[name] = advisories
					result.CheckedAt[name] = checkedAt
					if encoded, err := json.Marshal(advisories); err == nil {
						fresh = append(fresh, cache.AdvisoryEntry{
							Name:       name,
							Advisories: encoded,
							FetchedAt:  checkedAt,
						})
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
		_ = c.cache.SetMany(fresh)
	}
	return result, nil
}

// fetchOne queries OSV.dev for a single package's advisories.
func (c *Client) fetchOne(ctx context.Context, packageName string) ([]Advisory, error) {
	return c.fetchOneCached(ctx, packageName, true)
}

func (c *Client) fetchOneCached(ctx context.Context, packageName string, writeCache bool) ([]Advisory, error) {
	if c.cache != nil && !cache.Forced(ctx) {
		if entry, ok := c.cache.Get(packageName); ok {
			var advisories []Advisory
			if len(entry.Advisories) == 0 {
				return []Advisory{}, nil
			}
			if err := json.Unmarshal(entry.Advisories, &advisories); err == nil {
				return advisories, nil
			}
			// The cached entry couldn't be parsed, so fetch it again.
		}
	}

	body, _ := json.Marshal(map[string]interface{}{
		"package": map[string]string{
			"ecosystem": "npm",
			"name":      packageName,
		},
	})
	req, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/v1/query", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("creating request for %s: %w", packageName, err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("querying OSV for %s: %w", packageName, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("OSV returned status %d for %s", resp.StatusCode, packageName)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, fmt.Errorf("reading OSV response for %s: %w", packageName, err)
	}

	var osv osvQueryResponse
	if err := json.Unmarshal(data, &osv); err != nil {
		return nil, fmt.Errorf("parsing OSV response for %s: %w", packageName, err)
	}

	advisories := osv.toAdvisories(packageName)

	if writeCache && c.cache != nil {
		if encoded, err := json.Marshal(advisories); err == nil {
			_ = c.cache.Set(cache.AdvisoryEntry{
				Name:       packageName,
				Advisories: encoded,
				FetchedAt:  time.Now(),
			})
		}
	}
	return advisories, nil
}

// The parts of OSV's response used here.

type osvQueryResponse struct {
	Vulns []osvVulnerability `json:"vulns"`
}

type osvVulnerability struct {
	Withdrawn        string                 `json:"withdrawn"`
	ID               string                 `json:"id"`
	Summary          string                 `json:"summary"`
	Affected         []osvAffected          `json:"affected"`
	References       []osvReference         `json:"references"`
	DatabaseSpecific map[string]interface{} `json:"database_specific"`
	Severity         []osvSeverityScore     `json:"severity"`
}

type osvAffected struct {
	Package          osvPackage             `json:"package"`
	Ranges           []osvRange             `json:"ranges"`
	Versions         []string               `json:"versions"`
	DatabaseSpecific map[string]interface{} `json:"database_specific"`
}

type osvPackage struct {
	Ecosystem string `json:"ecosystem"`
	Name      string `json:"name"`
}

type osvRange struct {
	Type   string     `json:"type"`
	Events []osvEvent `json:"events"`
}

type osvEvent struct {
	Introduced   string `json:"introduced,omitempty"`
	Fixed        string `json:"fixed,omitempty"`
	LastAffected string `json:"last_affected,omitempty"`
}

type osvReference struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}

type osvSeverityScore struct {
	Type  string `json:"type"`
	Score string `json:"score"`
}

// toAdvisories converts OSV's response to our internal Advisory slice,
// keeping only entries that match the queried package and say which versions
// they affect.
func (r *osvQueryResponse) toAdvisories(packageName string) []Advisory {
	if len(r.Vulns) == 0 {
		return []Advisory{}
	}
	out := make([]Advisory, 0, len(r.Vulns))
	for _, v := range r.Vulns {
		if v.Withdrawn != "" {
			continue
		}
		ranges, versions, fixed := extractAffected(v.Affected, packageName)
		if len(ranges) == 0 && len(versions) == 0 {
			continue
		}
		out = append(out, Advisory{
			ID:               v.ID,
			Summary:          firstNonEmpty(v.Summary, v.ID),
			Severity:         extractSeverity(v),
			URL:              preferredURL(v),
			AffectedRanges:   ranges,
			AffectedVersions: versions,
			FixedIn:          fixed,
		})
	}
	return out
}

func extractAffected(affected []osvAffected, packageName string) (ranges []VersionRange, versions, fixed []string) {
	for _, aff := range affected {
		// Some entries cover several packages (e.g. lodash variants). Keep the
		// one that was queried.
		if aff.Package.Ecosystem != "npm" {
			continue
		}
		if aff.Package.Name != "" && !strings.EqualFold(aff.Package.Name, packageName) {
			continue
		}
		versions = append(versions, aff.Versions...)
		for _, rng := range aff.Ranges {
			if rng.Type != "SEMVER" && rng.Type != "ECOSYSTEM" {
				continue
			}
			// Walk events: each (introduced, fixed) pair becomes one VersionRange.
			var current VersionRange
			open := false
			for _, e := range rng.Events {
				if e.Introduced != "" {
					if open {
						ranges = append(ranges, current)
					}
					current = VersionRange{Introduced: e.Introduced}
					open = true
				}
				if e.Fixed != "" {
					current.Fixed = e.Fixed
					ranges = append(ranges, current)
					fixed = append(fixed, strings.TrimPrefix(e.Fixed, "v"))
					open = false
				}
				if e.LastAffected != "" {
					if !open {
						current = VersionRange{}
					}
					current.LastAffected = e.LastAffected
					ranges = append(ranges, current)
					open = false
				}
			}
			if open {
				ranges = append(ranges, current)
			}
		}
	}
	return ranges, versions, fixed
}

func extractSeverity(v osvVulnerability) Severity {
	// Malware reports carry no severity. Nothing is worse than running one.
	if strings.HasPrefix(v.ID, "MAL-") {
		return SeverityCritical
	}
	// 1) database_specific.severity, the most reliable for GHSA-derived advisories
	if v.DatabaseSpecific != nil {
		if raw, ok := v.DatabaseSpecific["severity"]; ok {
			if s, ok := raw.(string); ok {
				switch strings.ToUpper(s) {
				case "CRITICAL":
					return SeverityCritical
				case "HIGH":
					return SeverityHigh
				case "MODERATE", "MEDIUM":
					return SeverityModerate
				case "LOW":
					return SeverityLow
				}
			}
		}
	}
	// 2) Some affected entries put severity on the per-affected database_specific
	for _, aff := range v.Affected {
		if raw, ok := aff.DatabaseSpecific["severity"]; ok {
			if s, ok := raw.(string); ok {
				switch strings.ToUpper(s) {
				case "CRITICAL":
					return SeverityCritical
				case "HIGH":
					return SeverityHigh
				case "MODERATE", "MEDIUM":
					return SeverityModerate
				case "LOW":
					return SeverityLow
				}
			}
		}
	}
	// 3) Fall back to the CVSS score
	for _, s := range v.Severity {
		if strings.HasPrefix(s.Type, "CVSS_V3") {
			return cvssBucket(s.Score)
		}
	}
	return SeverityUnknown
}

// cvssBucket converts a numeric CVSS score such as "9.8" to a severity. Some
// entries only have a vector ("CVSS:3.1/AV:N/AC:L/..."). Scoring one needs the
// full CVSS formula, so those return Unknown.
func cvssBucket(scoreOrVector string) Severity {
	score := strings.TrimSpace(scoreOrVector)
	if strings.HasPrefix(score, "CVSS:") {
		return SeverityUnknown
	}
	var f float64
	if _, err := fmt.Sscanf(score, "%f", &f); err != nil {
		return SeverityUnknown
	}
	switch {
	case f >= 9.0:
		return SeverityCritical
	case f >= 7.0:
		return SeverityHigh
	case f >= 4.0:
		return SeverityModerate
	case f > 0:
		return SeverityLow
	}
	return SeverityUnknown
}

func preferredURL(v osvVulnerability) string {
	// Prefer GHSA advisory URLs if present
	for _, ref := range v.References {
		if isSafeReferenceURL(ref.URL) && strings.Contains(ref.URL, "github.com/advisories/") {
			return ref.URL
		}
	}
	// Otherwise the first ADVISORY-typed URL
	for _, ref := range v.References {
		if ref.Type == "ADVISORY" && isSafeReferenceURL(ref.URL) {
			return ref.URL
		}
	}
	for _, ref := range v.References {
		if isSafeReferenceURL(ref.URL) {
			return ref.URL
		}
	}
	return ""
}

func isSafeReferenceURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return parsed.Scheme == "https" && parsed.Hostname() != "" && parsed.User == nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
