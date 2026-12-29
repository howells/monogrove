package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/howells/monogrove/internal/cache"
	"github.com/howells/monogrove/internal/scanner"
	"github.com/howells/monogrove/internal/updater"
	"golang.org/x/mod/semver"
)

type Release struct {
	Title            string        `json:"title,omitempty"`
	ReviewCandidate  bool          `json:"reviewCandidate"`
	Projects         []string      `json:"projects,omitempty"`
	DeferredProjects []string      `json:"deferredProjects,omitempty"`
	Package          string        `json:"package"`
	Version          string        `json:"version"`
	Source           string        `json:"source,omitempty"`
	PublishedAt      string        `json:"publishedAt,omitempty"`
	Excerpt          string        `json:"excerpt,omitempty"`
	Qualifier        string        `json:"qualifier"`
	Check            scanner.Check `json:"check"`
	FetchedAt        time.Time     `json:"fetchedAt"`
}

// ReleaseEvidence follows the repository declared by the package publisher.
// No registry token or package-manager configuration reaches GitHub.
func (c *Client) ReleaseEvidence(ctx context.Context, name, version string) Release {
	now := time.Now().UTC()
	r := Release{Package: name, Version: version, Qualifier: "Publisher release notes; performance claims are not verified for your project.", Check: scanner.Check{Status: "unavailable", LastAttempt: now}}
	if err := c.AdvisoryLookupSkipReason(name); err != nil {
		r.Check.Status = "skipped"
		r.Check.Reason = "Skipped to keep private package names private"
		return r
	}
	key := c.permissionKey(name) + "@" + version
	if c.releases != nil && !cache.Forced(ctx) {
		if known, ok := c.releases.Get(key); ok {
			return known
		}
	}
	fail := func(reason string) Release {
		if c.releases != nil {
			if old, ok := c.releases.GetAny(key); ok && old.Excerpt != "" {
				r = old
				r.Check.Stale = true
			}
		}
		r.Check.Status = "unavailable"
		r.Check.LastAttempt = now
		r.Check.Reason = reason
		return r
	}
	// Most packages publish no notes. Remembering that saves GitHub's few hourly
	// requests for the ones that do.
	none := func(reason string) Release {
		r.Check.Reason = reason
		r.FetchedAt = now
		c.keepRelease(key, r)
		return r
	}
	if c.githubPaused() {
		return fail(githubLimitReason)
	}
	if strings.ContainsAny(version, "/\\?#") {
		return fail("Invalid release version")
	}
	var meta struct {
		Repository json.RawMessage `json:"repository"`
	}
	registryURL := c.registryFor(name)
	// The package-scoped permission covers public names; metadata stays on its configured registry.
	if err := c.getReleaseJSON(ctx, registryURL+"/"+url.PathEscape(name)+"/"+url.PathEscape(version), registryURL, &meta); err != nil {
		return fail(err.Error())
	}
	var repo struct {
		URL       string `json:"url"`
		Directory string `json:"directory"`
	}
	if json.Unmarshal(meta.Repository, &repo) != nil {
		json.Unmarshal(meta.Repository, &repo.URL)
	}
	raw := strings.TrimSuffix(strings.TrimPrefix(repo.URL, "git+"), ".git")
	raw = strings.Replace(raw, "git://github.com/", "https://github.com/", 1)
	raw = strings.Replace(raw, "git@github.com:", "https://github.com/", 1)
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host != "github.com" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return none("Package does not list a GitHub repository")
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return none("Package repository URL is not a GitHub repository")
	}
	// Only the newest 100 releases are read. Each further page would use another
	// of the few requests GitHub allows in an hour.
	var releases []struct {
		Title      string `json:"name"`
		Tag        string `json:"tag_name"`
		URL        string `json:"html_url"`
		Date       string `json:"published_at"`
		Body       string `json:"body"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := c.getReleaseJSON(ctx, "https://api.github.com/repos/"+url.PathEscape(parts[0])+"/"+url.PathEscape(parts[1])+"/releases?per_page=100", "", &releases); errors.Is(err, errNoRelease) {
		return none("The package's GitHub repository was not found")
	} else if err != nil {
		return fail(err.Error())
	}
	for _, release := range releases {
		if release.Draft || release.Prerelease {
			continue
		}
		if release.Tag != version && release.Tag != "v"+version && release.Tag != name+"@"+version {
			continue
		}
		// A repository-wide tag is not evidence for an arbitrary package in a monorepo.
		packageBase := name[strings.LastIndex(name, "/")+1:]
		if repo.Directory != "" && release.Tag != name+"@"+version && parts[1] != packageBase && parts[1] != packageBase+".js" {
			continue
		}
		if strings.TrimSpace(release.Body) == "" {
			continue
		}
		source, err := url.Parse(release.URL)
		if err != nil || source.Scheme != "https" || source.Host != "github.com" || source.User != nil {
			continue
		}
		r.Title = release.Title
		r.Source = release.URL
		r.PublishedAt = release.Date
		// Preserve a contiguous excerpt so conditions are not rewritten as promises.
		excerpt := []rune(release.Body)
		if len(excerpt) > 6000 {
			excerpt = append(excerpt[:6000], []rune("\n[Excerpt truncated; read full release notes.]")...)
		}
		r.Excerpt = string(excerpt)
		r.FetchedAt = now
		r.Check = scanner.Check{Status: "checked", LastAttempt: now, LastSuccess: &now}
		c.keepRelease(key, r)
		return r
	}
	return none("No GitHub release notes found for this version")
}

// Fetched is when the notes were looked up, for the cache.
func (r Release) Fetched() time.Time { return r.FetchedAt }

func (c *Client) keepRelease(key string, r Release) {
	if c.releases != nil {
		// The notes were read, so not being able to keep them is no failure.
		_ = c.releases.Set(map[string]Release{key: r})
	}
}

var errNoRelease = errors.New("release source returned HTTP 404")

const githubLimitReason = "GitHub's hourly request limit was reached. Rescan later for more release notes"

func (c *Client) githubPaused() bool {
	c.githubMu.Lock()
	defer c.githubMu.Unlock()
	return time.Now().Before(c.githubResumes)
}

// pauseGitHub waits as long as GitHub asks. Carrying on through a refusal slows
// every scan and can get the Mac blocked.
func (c *Client) pauseGitHub(header http.Header) {
	resumes := time.Now().Add(time.Hour)
	if seconds, err := strconv.Atoi(header.Get("Retry-After")); err == nil {
		resumes = time.Now().Add(time.Duration(seconds) * time.Second)
	} else if reset, err := strconv.ParseInt(header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
		resumes = time.Unix(reset, 0)
	}
	c.githubMu.Lock()
	defer c.githubMu.Unlock()
	c.githubResumes = resumes
}

func (c *Client) getReleaseJSON(ctx context.Context, endpoint, registryURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return fmt.Errorf("invalid release source")
	}
	req.Header.Set("Accept", "application/json")
	if registryURL != "" {
		if err := c.authorize(req, registryURL); err != nil {
			return err
		}
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("release source unavailable")
	}
	defer resp.Body.Close()
	if req.URL.Host == "api.github.com" && (resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests) {
		c.pauseGitHub(resp.Header)
		return errors.New(githubLimitReason)
	}
	if resp.StatusCode == http.StatusNotFound {
		return errNoRelease
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("release source returned HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

// DependencyConstraints reads published metadata from the configured registry.
func (c *Client) DependencyConstraints(ctx context.Context, name, version string) (map[string]string, error) {
	if err := updater.ValidatePackageName(name); err != nil {
		return nil, err
	}
	if !semver.IsValid("v" + version) {
		return nil, fmt.Errorf("invalid installed parent version")
	}
	var meta struct {
		Dependencies map[string]string `json:"dependencies"`
		Optional     map[string]string `json:"optionalDependencies"`
	}
	source := c.sourceOf(name)
	if source.err != nil {
		return nil, source.err
	}
	registryURL := source.registry
	if err := c.getReleaseJSON(ctx, registryURL+"/"+url.PathEscape(name)+"/"+url.PathEscape(version), registryURL, &meta); err != nil {
		return nil, err
	}
	if meta.Dependencies == nil {
		meta.Dependencies = map[string]string{}
	}
	for k, v := range meta.Optional {
		meta.Dependencies[k] = v
	}
	return meta.Dependencies, nil
}
