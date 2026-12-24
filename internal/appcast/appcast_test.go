package appcast

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestCheckSendsInstallSourceQueryParams confirms anonymous telemetry rides
// on the appcast fetch when an install source is configured. The Vercel
// access logs aggregate these into install-method breakdowns.
func TestCheckSendsInstallSourceQueryParams(t *testing.T) {
	t.Parallel()

	var capturedSource, capturedVersion string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedSource = r.URL.Query().Get("source")
		capturedVersion = r.URL.Query().Get("v")
		fmt.Fprint(w, sampleFeed)
	}))
	defer server.Close()

	c := New(server.URL).WithInstallSource("brew")
	if _, err := c.Check(context.Background(), "0.1.0", "14.6.0"); err != nil {
		t.Fatalf("Check returned error: %v", err)
	}

	if capturedSource != "brew" {
		t.Errorf("expected source=brew, got %q", capturedSource)
	}
	if capturedVersion != "0.1.0" {
		t.Errorf("expected v=0.1.0, got %q", capturedVersion)
	}
}

// TestCheckOmitsTelemetryWhenSourceUnset confirms the bare URL is fetched
// when no install source is configured — i.e. tests + library users get no
// surprise query params.
func TestCheckOmitsTelemetryWhenSourceUnset(t *testing.T) {
	t.Parallel()

	var capturedQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedQuery = r.URL.RawQuery
		fmt.Fprint(w, sampleFeed)
	}))
	defer server.Close()

	c := New(server.URL)
	if _, err := c.Check(context.Background(), "0.1.0", "14.6.0"); err != nil {
		t.Fatalf("Check returned error: %v", err)
	}

	if capturedQuery != "" {
		t.Errorf("expected no query params, got %q", capturedQuery)
	}
}

const sampleFeed = `<?xml version="1.0" encoding="utf-8"?>
<rss version="2.0" xmlns:sparkle="http://www.andymatuschak.org/xml-namespaces/sparkle">
   <channel>
      <title>Monogrove Changelog</title>
      <item>
         <title>Version 0.1.1</title>
         <pubDate>Mon, 28 Apr 2026 12:00:00 +0000</pubDate>
         <sparkle:shortVersionString>0.1.1</sparkle:shortVersionString>
         <sparkle:minimumSystemVersion>10.15.0</sparkle:minimumSystemVersion>
         <enclosure
            url="https://monogrove.com/releases/Monogrove-0.1.1.dmg"
            length="12345678"
            type="application/octet-stream" />
         <description><![CDATA[<p>Bug fixes</p>]]></description>
      </item>
      <item>
         <title>Version 0.2.0</title>
         <pubDate>Tue, 29 Apr 2026 12:00:00 +0000</pubDate>
         <sparkle:shortVersionString>0.2.0</sparkle:shortVersionString>
         <sparkle:minimumSystemVersion>10.15.0</sparkle:minimumSystemVersion>
         <enclosure
            url="https://monogrove.com/releases/Monogrove-0.2.0.dmg"
            length="13000000"
            type="application/octet-stream" />
         <description><![CDATA[<p>New features</p>]]></description>
      </item>
   </channel>
</rss>`

// TestCheckPicksHighestNewerVersion confirms we return the newest item, not
// just the first match — feeds are typically newest-first but shouldn't
// rely on order.
func TestCheckPicksHighestNewerVersion(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, sampleFeed)
	}))
	defer server.Close()

	c := New(server.URL)
	info, err := c.Check(context.Background(), "0.1.0", "14.6.0")
	if err != nil {
		t.Fatalf("Check returned error: %v", err)
	}
	if info == nil {
		t.Fatalf("expected an UpdateInfo")
	}
	if info.Version != "0.2.0" {
		t.Fatalf("Version = %q, want 0.2.0 (latest entry)", info.Version)
	}
}

// TestCheckSkipsCurrentOrOlder confirms no false positives when the running
// app is already on the latest published version.
func TestCheckSkipsCurrentOrOlder(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, sampleFeed)
	}))
	defer server.Close()

	c := New(server.URL)
	info, err := c.Check(context.Background(), "0.2.0", "14.6.0")
	if err != nil {
		t.Fatalf("Check returned error: %v", err)
	}
	if info != nil {
		t.Fatalf("expected nil UpdateInfo when up-to-date, got version %q", info.Version)
	}
}

// TestCheckRespectsMinimumOSVersion confirms a newer release that requires
// a macOS we're not on doesn't get offered — would be a frustrating "update
// available" notification with no way to actually install it.
func TestCheckRespectsMinimumOSVersion(t *testing.T) {
	t.Parallel()

	feed := `<?xml version="1.0" encoding="utf-8"?>
<rss version="2.0" xmlns:sparkle="http://www.andymatuschak.org/xml-namespaces/sparkle">
   <channel>
      <item>
         <sparkle:shortVersionString>1.0.0</sparkle:shortVersionString>
         <sparkle:minimumSystemVersion>15.0.0</sparkle:minimumSystemVersion>
         <enclosure url="https://example.com/foo.dmg" length="1" type="application/octet-stream" />
      </item>
   </channel>
</rss>`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, feed)
	}))
	defer server.Close()

	c := New(server.URL)
	info, err := c.Check(context.Background(), "0.1.0", "14.6.0") // stuck on macOS 14
	if err != nil {
		t.Fatalf("Check returned error: %v", err)
	}
	if info != nil {
		t.Fatalf("expected nil — macOS 14 shouldn't see a 15.0+ release as available")
	}
}

func TestCheckSkipsUntrustedDownloadURL(t *testing.T) {
	t.Parallel()

	feed := `<?xml version="1.0" encoding="utf-8"?>
<rss version="2.0" xmlns:sparkle="http://www.andymatuschak.org/xml-namespaces/sparkle">
   <channel>
      <item>
         <sparkle:shortVersionString>0.2.0</sparkle:shortVersionString>
         <sparkle:minimumSystemVersion>10.15.0</sparkle:minimumSystemVersion>
         <enclosure url="https://evil.example/Monogrove-0.2.0.dmg" length="1" type="application/octet-stream" />
      </item>
      <item>
         <sparkle:shortVersionString>0.1.1</sparkle:shortVersionString>
         <sparkle:minimumSystemVersion>10.15.0</sparkle:minimumSystemVersion>
         <enclosure url="https://monogrove.com/releases/Monogrove-0.1.1.dmg" length="1" type="application/octet-stream" />
      </item>
   </channel>
</rss>`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, feed)
	}))
	defer server.Close()

	c := New(server.URL)
	info, err := c.Check(context.Background(), "0.1.0", "14.6.0")
	if err != nil {
		t.Fatalf("Check returned error: %v", err)
	}
	if info == nil {
		t.Fatal("expected trusted fallback update")
	}
	if info.Version != "0.1.1" {
		t.Fatalf("Version = %q, want trusted 0.1.1", info.Version)
	}
}

func TestDownloadURLPolicyRejectsCredentialsQueriesAndFragments(t *testing.T) {
	t.Parallel()
	valid := "https://monogrove.com/releases/Monogrove-0.3.0.dmg"
	if !validDownloadURL(valid) {
		t.Fatalf("trusted release URL was rejected: %s", valid)
	}
	for _, raw := range []string{
		"http://monogrove.com/releases/Monogrove-0.3.0.dmg",
		"https://user:secret@monogrove.com/releases/Monogrove-0.3.0.dmg",
		"https://monogrove.com/releases/Monogrove-0.3.0.dmg?redirect=evil",
		"https://monogrove.com/releases/Monogrove-0.3.0.dmg#fragment",
		"https://evil.example/releases/Monogrove-0.3.0.dmg",
		"https://monogrove.com/releases/Monogrove-0.3.0.zip",
	} {
		if validDownloadURL(raw) {
			t.Errorf("untrusted download URL was accepted: %s", raw)
		}
	}
}

func TestEnclosureRequiresPositiveLengthAndExpectedContentType(t *testing.T) {
	t.Parallel()
	base := appcastEnclosure{
		URL:    "https://monogrove.com/releases/Monogrove-0.3.0.dmg",
		Length: 123,
		Type:   "application/octet-stream",
	}
	if !validEnclosure(base) {
		t.Fatal("valid release enclosure was rejected")
	}
	zeroLength := base
	zeroLength.Length = 0
	if validEnclosure(zeroLength) {
		t.Fatal("zero-length enclosure was accepted")
	}
	wrongType := base
	wrongType.Type = "text/html"
	if validEnclosure(wrongType) {
		t.Fatal("wrong-content-type enclosure was accepted")
	}
}

func TestFetchAllowsSameOriginHTTPSRedirect(t *testing.T) {
	t.Parallel()

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/feed", http.StatusFound)
			return
		}
		fmt.Fprint(w, sampleFeed)
	}))
	defer server.Close()

	client := New(server.URL + "/redirect")
	client.httpClient.Transport = server.Client().Transport
	info, err := client.Check(context.Background(), "0.1.0", "14.6.0")
	if err != nil {
		t.Fatalf("Check returned error: %v", err)
	}
	if info == nil || info.Version != "0.2.0" {
		t.Fatalf("info = %+v, want 0.2.0 update", info)
	}
}

func TestFetchRejectsRedirectToDifferentOrigin(t *testing.T) {
	t.Parallel()

	destination := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, sampleFeed)
	}))
	defer destination.Close()
	source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusFound)
	}))
	defer source.Close()

	client := New(source.URL)
	client.httpClient.Transport = source.Client().Transport
	if _, err := client.Check(context.Background(), "0.1.0", "14.6.0"); err == nil {
		t.Fatal("Check succeeded after a cross-origin redirect")
	}
}

func TestFetchRejectsHTTPSDowngradeRedirect(t *testing.T) {
	t.Parallel()

	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, sampleFeed)
	}))
	defer destination.Close()
	source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusFound)
	}))
	defer source.Close()

	client := New(source.URL)
	client.httpClient.Transport = source.Client().Transport
	if _, err := client.Check(context.Background(), "0.1.0", "14.6.0"); err == nil {
		t.Fatal("Check succeeded after an HTTPS-to-HTTP redirect")
	}
}

func TestFetchRejectsExcessiveSameOriginRedirects(t *testing.T) {
	t.Parallel()

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var redirect int
		_, _ = fmt.Sscanf(r.URL.Path, "/redirect/%d", &redirect)
		if redirect < maxAppcastRedirects {
			http.Redirect(w, r, fmt.Sprintf("/redirect/%d", redirect+1), http.StatusFound)
			return
		}
		fmt.Fprint(w, sampleFeed)
	}))
	defer server.Close()

	client := New(server.URL + "/redirect/0")
	client.httpClient.Transport = server.Client().Transport
	if _, err := client.Check(context.Background(), "0.1.0", "14.6.0"); err == nil {
		t.Fatal("Check succeeded after too many same-origin redirects")
	}
}

func TestFetchRejectsOversizedResponseBody(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, strings.Repeat("x", maxAppcastBodyBytes+1))
	}))
	defer server.Close()

	if _, err := New(server.URL).Check(context.Background(), "0.1.0", "14.6.0"); err == nil {
		t.Fatal("Check succeeded for an oversized appcast")
	}
}
