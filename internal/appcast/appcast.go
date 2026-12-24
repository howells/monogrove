// Package appcast checks for new versions of Monogrove via a Sparkle-format
// appcast.xml feed. It parses the standard Sparkle namespaces so the feed
// stays compatible if we ever switch to Sparkle.framework proper.
//
// The flow:
//
//  1. App fetches https://monogrove.com/appcast.xml on launch (and periodically).
//  2. We pick the newest <item> whose minimumSystemVersion <= current macOS
//     and whose version > current app version.
//  3. If found, surface UpdateInfo to the UI layer. The UI shows a banner;
//     clicking "Update" opens the DMG, the user drags to Applications.
//
// We deliberately keep the *download and install* logic out of this package —
// the UI layer drives that, since it needs to coordinate with the native app
// (showing progress, confirmations) and quitting the app.
package appcast

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

// UpdateInfo describes a newer version available via the appcast feed.
type UpdateInfo struct {
	Version           string    `json:"version"`          // e.g. "0.1.1"
	ReleaseNotesHTML  string    `json:"releaseNotesHtml"` // CDATA contents from <description>
	DownloadURL       string    `json:"downloadUrl"`      // .dmg URL
	DownloadSizeBytes int64     `json:"downloadSizeBytes"`
	PublishedAt       time.Time `json:"publishedAt"`
	MinimumOSVersion  string    `json:"minimumOsVersion,omitempty"`
}

// Client fetches and parses an appcast feed.
type Client struct {
	httpClient    *http.Client
	feedURL       string
	installSource string
}

const (
	maxAppcastBodyBytes = 4 << 20
	maxAppcastRedirects = 10
)

// New creates a Client targeting the given feed URL.
func New(feedURL string) *Client {
	return &Client{
		httpClient: &http.Client{
			Timeout:       15 * time.Second,
			CheckRedirect: sameOriginHTTPSRedirects(feedURL),
		},
		feedURL: feedURL,
	}
}

func sameOriginHTTPSRedirects(feedURL string) func(*http.Request, []*http.Request) error {
	approved, approvedErr := url.Parse(feedURL)
	return func(request *http.Request, via []*http.Request) error {
		if len(via) >= maxAppcastRedirects {
			return errors.New("appcast exceeded the redirect limit")
		}
		if approvedErr != nil ||
			!strings.EqualFold(request.URL.Scheme, "https") ||
			!strings.EqualFold(approved.Scheme, "https") ||
			!strings.EqualFold(request.URL.Host, approved.Host) {
			return errors.New("appcast redirect left the approved HTTPS origin")
		}
		return nil
	}
}

// WithInstallSource records how the running app was installed (e.g. "brew",
// "dmg", "dev"). When set, Check() appends `?source=<value>&v=<version>` to
// the feed URL so server access logs can be aggregated into install-method
// breakdowns. Empty value (the default) sends no extra params.
//
// The intent is anonymous, aggregate-only telemetry: no IPs are stored, no
// per-install identifiers exist. The same param appears on every fetch from
// every user with the same install method, so individual installs aren't
// identifiable in the feed traffic.
func (c *Client) WithInstallSource(source string) *Client {
	c.installSource = source
	return c
}

// Check fetches the appcast and returns the newest entry available, or nil
// if no update is available. currentVersion is the running app's version
// string (e.g. "0.1.0"). currentOS is the running macOS version (e.g.
// "14.6.0") — pass empty to skip OS-floor checks.
//
// Returns nil error + nil UpdateInfo when there's no newer version, which is
// the common case. Errors are reserved for actual failures (network down,
// malformed feed, etc.).
func (c *Client) Check(ctx context.Context, currentVersion, currentOS string) (*UpdateInfo, error) {
	feed, err := c.fetch(ctx, c.feedURLWithTelemetry(currentVersion))
	if err != nil {
		return nil, err
	}

	current := normalizeVersion(currentVersion)
	if current == "" {
		return nil, fmt.Errorf("invalid current version %q", currentVersion)
	}

	var best *appcastItem
	for i := range feed.Channel.Items {
		item := &feed.Channel.Items[i]
		v := normalizeVersion(item.ShortVersion)
		if v == "" || semver.Compare(v, current) <= 0 {
			continue // not newer
		}
		// Respect and validate the minimum macOS version if specified.
		if item.MinSystemVersion != "" {
			minOS := normalizeVersion(item.MinSystemVersion)
			if minOS == "" {
				continue
			}
			if currentOS != "" {
				cur := normalizeVersion(currentOS)
				if cur == "" || semver.Compare(cur, minOS) < 0 {
					continue
				}
			}
		}
		if !validEnclosure(item.Enclosure) {
			continue
		}
		if best == nil || semver.Compare(v, normalizeVersion(best.ShortVersion)) > 0 {
			best = item
		}
	}

	if best == nil {
		return nil, nil
	}

	pubDate, _ := time.Parse(time.RFC1123Z, best.PubDate)
	if pubDate.IsZero() {
		// Sparkle-style feeds sometimes use RFC1123 (no "Z"); try that too
		pubDate, _ = time.Parse(time.RFC1123, best.PubDate)
	}

	return &UpdateInfo{
		Version:           best.ShortVersion,
		ReleaseNotesHTML:  strings.TrimSpace(best.Description),
		DownloadURL:       best.Enclosure.URL,
		DownloadSizeBytes: best.Enclosure.Length,
		PublishedAt:       pubDate,
		MinimumOSVersion:  best.MinSystemVersion,
	}, nil
}

func validDownloadURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	return strings.EqualFold(parsed.Scheme, "https") &&
		parsed.User == nil &&
		parsed.RawQuery == "" &&
		parsed.Fragment == "" &&
		(host == "monogrove.com" || host == "www.monogrove.com") &&
		strings.HasSuffix(strings.ToLower(parsed.Path), ".dmg")
}

func validEnclosure(enclosure appcastEnclosure) bool {
	return validDownloadURL(enclosure.URL) &&
		enclosure.Length > 0 &&
		enclosure.Type == "application/octet-stream"
}

// --- internal types matching Sparkle's appcast XML schema ---

type appcastFeed struct {
	XMLName xml.Name       `xml:"rss"`
	Channel appcastChannel `xml:"channel"`
}

type appcastChannel struct {
	Title string        `xml:"title"`
	Items []appcastItem `xml:"item"`
}

type appcastItem struct {
	Title            string           `xml:"title"`
	PubDate          string           `xml:"pubDate"`
	Description      string           `xml:"description"`
	ShortVersion     string           `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle shortVersionString"`
	Version          string           `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle version"`
	MinSystemVersion string           `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle minimumSystemVersion"`
	Enclosure        appcastEnclosure `xml:"enclosure"`
}

type appcastEnclosure struct {
	URL         string `xml:"url,attr"`
	Length      int64  `xml:"length,attr"`
	Type        string `xml:"type,attr"`
	EdSignature string `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle edSignature,attr"`
}

// feedURLWithTelemetry returns the feed URL with anonymous install-source
// query params appended when configured, otherwise the bare feed URL.
func (c *Client) feedURLWithTelemetry(currentVersion string) string {
	if c.installSource == "" {
		return c.feedURL
	}
	u, err := url.Parse(c.feedURL)
	if err != nil {
		return c.feedURL
	}
	q := u.Query()
	q.Set("source", c.installSource)
	if currentVersion != "" {
		q.Set("v", currentVersion)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func (c *Client) fetch(ctx context.Context, feedURL string) (*appcastFeed, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", feedURL, nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Accept", "application/xml, text/xml")
	req.Header.Set("User-Agent", "Monogrove-Updater/1.0")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching appcast: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("appcast returned status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAppcastBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading appcast: %w", err)
	}
	if len(body) > maxAppcastBodyBytes {
		return nil, fmt.Errorf("reading appcast: response exceeds %d bytes", maxAppcastBodyBytes)
	}

	var feed appcastFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		return nil, fmt.Errorf("parsing appcast XML: %w", err)
	}
	return &feed, nil
}

// normalizeVersion preps a version string for golang.org/x/mod/semver
// comparison. Adds the leading "v" if missing, returns empty for invalid input.
func normalizeVersion(v string) string {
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
