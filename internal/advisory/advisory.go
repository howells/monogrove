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
	"cmp"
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

	gocvss30 "github.com/pandatix/go-cvss/30"
	gocvss31 "github.com/pandatix/go-cvss/31"
	gocvss40 "github.com/pandatix/go-cvss/40"
	"golang.org/x/mod/semver"

	"github.com/howells/monogrove/internal/cache"
)

const (
	defaultBaseURL     = "https://api.osv.dev"
	defaultConcurrency = 20
	defaultTimeout     = 15 * time.Second
	defaultCacheTTL    = time.Hour
	maxResponseBytes   = 32 << 20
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
		return semver.Compare(normalizeSemver(affected), installed) == 0
	})
}

// Affecting returns the advisories that affect a version, worst first and each
// one once.
func Affecting(advisories []Advisory, version string) []Advisory {
	affecting := []Advisory{}
	for _, a := range advisories {
		if a.Affects(version) {
			affecting = append(affecting, a)
		}
	}
	slices.SortStableFunc(affecting, func(a, b Advisory) int { return cmp.Compare(b.Severity.Rank(), a.Severity.Rank()) })
	seen := map[string]bool{}
	return slices.DeleteFunc(affecting, func(a Advisory) bool {
		repeated := seen[a.ID]
		seen[a.ID] = true
		return repeated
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

// WithBaseURL overrides the OSV.dev base URL.
func WithBaseURL(baseURL string) Option {
	return func(c *Client) { c.baseURL = baseURL }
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
	cache       *cache.Store[cache.Advisories]
	concurrency int
}

// New creates a Client with the default limits and cache.
func New(opts ...Option) *Client {
	c := &Client{
		httpClient:  &http.Client{Timeout: defaultTimeout},
		baseURL:     defaultBaseURL,
		concurrency: defaultConcurrency,
	}
	if store, err := cache.Open[cache.Advisories]("advisory-cache.json", defaultCacheTTL); err == nil {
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
		fresh  = map[string]cache.Advisories{}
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
				advisories, checkedAt, cached := c.cached(ctx, name)
				var err error
				if !cached {
					checkedAt = time.Now().UTC()
					advisories, err = c.fetchOne(ctx, name)
				}
				mu.Lock()
				if err != nil {
					result.Errors[name] = err
					// What was known before is better than nothing.
					if previous, at, ok := c.known(name); ok {
						result.Advisories[name] = previous
						result.CheckedAt[name] = at
					}
				} else {
					result.Advisories[name] = advisories
					result.CheckedAt[name] = checkedAt
				}
				if err == nil && !cached {
					if encoded, err := json.Marshal(advisories); err == nil {
						fresh[name] = cache.Advisories{Advisories: encoded, FetchedAt: checkedAt}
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

// cached returns a package's advisories when they were looked up recently.
func (c *Client) cached(ctx context.Context, name string) ([]Advisory, time.Time, bool) {
	advisories, checkedAt, ok := c.known(name)
	if !ok || cache.Forced(ctx) {
		return nil, time.Time{}, false
	}
	_, inDate := c.cache.Get(name)
	return advisories, checkedAt, inDate
}

// known returns the last advisories found for a package, however old.
func (c *Client) known(name string) ([]Advisory, time.Time, bool) {
	if c.cache == nil {
		return nil, time.Time{}, false
	}
	entry, ok := c.cache.GetAny(name)
	advisories := []Advisory{}
	if !ok || json.Unmarshal(entry.Advisories, &advisories) != nil {
		return nil, time.Time{}, false
	}
	return advisories, entry.FetchedAt, true
}

// fetchOne asks OSV.dev for a package's advisories, a page at a time.
func (c *Client) fetchOne(ctx context.Context, packageName string) ([]Advisory, error) {
	advisories := []Advisory{}
	query := osvQuery{Package: osvPackage{Ecosystem: "npm", Name: packageName}}
	seen := map[string]bool{}
	for {
		page, err := c.query(ctx, query)
		if err != nil {
			return nil, err
		}
		advisories = append(advisories, page.toAdvisories(packageName)...)
		if page.NextPageToken == "" {
			return advisories, nil
		}
		if seen[page.NextPageToken] {
			return nil, fmt.Errorf("OSV repeated a page for %s", packageName)
		}
		seen[page.NextPageToken] = true
		query.PageToken = page.NextPageToken
	}
}

func (c *Client) query(ctx context.Context, query osvQuery) (*osvQueryResponse, error) {
	name := query.Package.Name
	body, err := json.Marshal(query)
	if err != nil {
		return nil, fmt.Errorf("creating request for %s: %w", name, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/query", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("creating request for %s: %w", name, err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("querying OSV for %s: %w", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("OSV returned status %d for %s", resp.StatusCode, name)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading OSV response for %s: %w", name, err)
	}
	if len(data) > maxResponseBytes {
		return nil, fmt.Errorf("OSV returned an oversized response for %s", name)
	}
	var page *osvQueryResponse
	if err := json.Unmarshal(data, &page); err != nil {
		return nil, fmt.Errorf("parsing OSV response for %s: %w", name, err)
	}
	if page == nil {
		return nil, fmt.Errorf("OSV returned an empty response for %s", name)
	}
	return page, nil
}

// The parts of OSV's response used here.

type osvQuery struct {
	Package   osvPackage `json:"package"`
	PageToken string     `json:"page_token,omitempty"`
}

type osvQueryResponse struct {
	Vulns         []osvVulnerability `json:"vulns"`
	NextPageToken string             `json:"next_page_token"`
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
	Severity         []osvSeverityScore     `json:"severity"`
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
	Limit        string `json:"limit,omitempty"`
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
// they affect. Versions with different ratings become separate advisories.
func (r *osvQueryResponse) toAdvisories(packageName string) []Advisory {
	out := make([]Advisory, 0, len(r.Vulns))
	for _, v := range r.Vulns {
		if v.Withdrawn != "" {
			continue
		}
		byRating := map[Severity][]osvAffected{}
		for _, affected := range v.Affected {
			// Some advisories cover several packages (e.g. lodash variants).
			name := affected.Package.Name
			if affected.Package.Ecosystem != "npm" || name != "" && !strings.EqualFold(name, packageName) {
				continue
			}
			rating := v.severityOf(affected)
			byRating[rating] = append(byRating[rating], affected)
		}
		for _, rating := range []Severity{SeverityCritical, SeverityHigh, SeverityModerate, SeverityLow, SeverityUnknown} {
			ranges, versions, fixed := extractAffected(byRating[rating])
			if len(ranges) == 0 && len(versions) == 0 {
				continue
			}
			out = append(out, Advisory{
				ID:               v.ID,
				Summary:          cmp.Or(v.Summary, v.ID),
				Severity:         rating,
				URL:              preferredURL(v),
				AffectedRanges:   ranges,
				AffectedVersions: versions,
				FixedIn:          fixed,
			})
		}
	}
	return out
}

func extractAffected(affected []osvAffected) (ranges []VersionRange, versions, fixed []string) {
	for _, aff := range affected {
		versions = append(versions, aff.Versions...)
		for _, rng := range aff.Ranges {
			if rng.Type != "SEMVER" && rng.Type != "ECOSYSTEM" {
				continue
			}
			found, fixes := affectedRanges(rng.Events)
			ranges = append(ranges, found...)
			fixed = append(fixed, fixes...)
		}
	}
	return ranges, versions, fixed
}

// affectedRanges turns a list of events into the ranges between them. OSV
// doesn't promise any order, so they are sorted by version first.
func affectedRanges(events []osvEvent) (ranges []VersionRange, fixed []string) {
	at := func(e osvEvent) string {
		if e.Introduced == "0" {
			return "" // before every version, prereleases of 0.0.0 included
		}
		return normalizeSemver(cmp.Or(e.Introduced, e.Fixed, e.LastAffected, e.Limit))
	}
	events = slices.DeleteFunc(slices.Clone(events), func(e osvEvent) bool { return e.Limit == "*" })
	slices.SortStableFunc(events, func(a, b osvEvent) int {
		if order := semver.Compare(at(a), at(b)); order != 0 {
			return order
		}
		// One range can end where the next begins, but a range can't end before
		// it has begun.
		return cmp.Compare(eventOrder(a), eventOrder(b))
	})
	var open *VersionRange
	for _, e := range events {
		if normalizeSemver(e.Fixed) != "" {
			fixed = append(fixed, strings.TrimPrefix(e.Fixed, "v"))
		}
		switch {
		case e.Introduced != "" && open == nil:
			open = &VersionRange{Introduced: e.Introduced}
		case e.Introduced == "" && open != nil:
			// A limit ends a range without being a fix.
			open.Fixed, open.LastAffected = cmp.Or(e.Fixed, e.Limit), e.LastAffected
			ranges = append(ranges, *open)
			open = nil
		}
	}
	if open != nil {
		ranges = append(ranges, *open)
	}
	return ranges, fixed
}

func eventOrder(e osvEvent) int {
	switch {
	case e.Fixed != "" || e.Limit != "":
		return 0
	case e.Introduced != "":
		return 1
	default:
		return 2 // the last affected version is still affected
	}
}

// severityOf rates an advisory for one of the entries in its Affected.
func (v osvVulnerability) severityOf(affected osvAffected) Severity {
	// Malware reports carry no severity. Nothing is worse than running one.
	if strings.HasPrefix(v.ID, "MAL-") {
		return SeverityCritical
	}
	// The entry's own rating says more than the whole advisory's.
	if rating := statedSeverity(affected.DatabaseSpecific, affected.Severity); rating != SeverityUnknown {
		return rating
	}
	return statedSeverity(v.DatabaseSpecific, v.Severity)
}

// statedSeverity prefers the database's rating to one worked out from scores.
func statedSeverity(database map[string]any, scores []osvSeverityScore) Severity {
	if rating := ratingOf(database["severity"]); rating != SeverityUnknown {
		return rating
	}
	worst := SeverityUnknown
	for _, score := range scores {
		if rating := cvssRating(score.Score); rating.Rank() > worst.Rank() {
			worst = rating
		}
	}
	return worst
}

func ratingOf(value any) Severity {
	text, _ := value.(string)
	switch rating := Severity(strings.ToUpper(text)); rating {
	case SeverityLow, SeverityModerate, SeverityHigh, SeverityCritical:
		return rating
	case "MEDIUM": // CVSS's word for it
		return SeverityModerate
	}
	return SeverityUnknown
}

// cvssRating works out the rating of a CVSS vector, such as "CVSS:3.1/AV:N/...".
func cvssRating(vector string) Severity {
	var score float64
	switch {
	case strings.HasPrefix(vector, "CVSS:4.0/"):
		cvss, err := gocvss40.ParseVector(vector)
		if err != nil {
			return SeverityUnknown
		}
		score = cvss.Score()
	case strings.HasPrefix(vector, "CVSS:3.1/"):
		cvss, err := gocvss31.ParseVector(vector)
		if err != nil {
			return SeverityUnknown
		}
		score = cvss.BaseScore()
	case strings.HasPrefix(vector, "CVSS:3.0/"):
		cvss, err := gocvss30.ParseVector(vector)
		if err != nil {
			return SeverityUnknown
		}
		score = cvss.BaseScore()
	}
	switch {
	case score >= 9:
		return SeverityCritical
	case score >= 7:
		return SeverityHigh
	case score >= 4:
		return SeverityModerate
	case score > 0:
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
