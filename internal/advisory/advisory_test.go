package advisory

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestVersionRangeContains exercises the (introduced, fixed) interval logic
// that decides whether a project's installed version is vulnerable. These
// edge cases are easy to get subtly wrong, so the tests pin them down.
func TestVersionRangeContains(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		ranges  []VersionRange
		version string
		want    bool
	}{
		{
			name:    "in basic range",
			ranges:  []VersionRange{{Introduced: "1.0.0", Fixed: "2.0.0"}},
			version: "1.5.0",
			want:    true,
		},
		{
			name:    "below introduced",
			ranges:  []VersionRange{{Introduced: "1.0.0", Fixed: "2.0.0"}},
			version: "0.9.0",
			want:    false,
		},
		{
			name:    "exactly at fixed (excluded)",
			ranges:  []VersionRange{{Introduced: "1.0.0", Fixed: "2.0.0"}},
			version: "2.0.0",
			want:    false,
		},
		{
			name:    "exactly at introduced (included)",
			ranges:  []VersionRange{{Introduced: "1.0.0", Fixed: "2.0.0"}},
			version: "1.0.0",
			want:    true,
		},
		{
			name:    "introduced=0 means from start",
			ranges:  []VersionRange{{Introduced: "0", Fixed: "1.2.3"}},
			version: "1.0.0",
			want:    true,
		},
		{
			name:    "open-ended (no fixed)",
			ranges:  []VersionRange{{Introduced: "1.0.0"}},
			version: "9999.0.0",
			want:    true,
		},
		{
			name:    "version with caret prefix is normalized",
			ranges:  []VersionRange{{Introduced: "1.0.0", Fixed: "2.0.0"}},
			version: "^1.5.0",
			want:    true,
		},
		{
			name:    "non-semver version is safely false (workspace ref)",
			ranges:  []VersionRange{{Introduced: "1.0.0", Fixed: "2.0.0"}},
			version: "workspace:*",
			want:    false,
		},
		{
			name:    "empty version is safely false",
			ranges:  []VersionRange{{Introduced: "1.0.0", Fixed: "2.0.0"}},
			version: "",
			want:    false,
		},
		{
			name: "second range matches",
			ranges: []VersionRange{
				{Introduced: "1.0.0", Fixed: "1.2.0"},
				{Introduced: "2.0.0", Fixed: "2.5.0"},
			},
			version: "2.3.0",
			want:    true,
		},
		{
			name:    "last_affected includes upper bound",
			ranges:  []VersionRange{{Introduced: "1.0.0", LastAffected: "1.5.0"}},
			version: "1.5.0",
			want:    true,
		},
		{
			name:    "last_affected excludes later versions",
			ranges:  []VersionRange{{Introduced: "1.0.0", LastAffected: "1.5.0"}},
			version: "1.5.1",
			want:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			adv := Advisory{AffectedRanges: tt.ranges}
			if got := adv.Affects(tt.version); got != tt.want {
				t.Fatalf("Affects(%q) = %v, want %v", tt.version, got, tt.want)
			}
		})
	}
}

func TestExtractAffectedHandlesLastAffected(t *testing.T) {
	t.Parallel()

	affected := []osvAffected{{
		Package: osvPackage{Ecosystem: "npm", Name: "next"},
		Ranges: []osvRange{{
			Type: "ECOSYSTEM",
			Events: []osvEvent{
				{Introduced: "13.0.0"},
				{LastAffected: "13.4.19"},
			},
		}},
	}}

	ranges, _, fixed := extractAffected(affected, "next")
	if len(fixed) != 0 {
		t.Fatalf("fixed = %v, want none", fixed)
	}
	if len(ranges) != 1 {
		t.Fatalf("expected 1 range, got %d", len(ranges))
	}
	if ranges[0].Introduced != "13.0.0" || ranges[0].LastAffected != "13.4.19" {
		t.Fatalf("range = %+v, want introduced 13.0.0 and last_affected 13.4.19", ranges[0])
	}
}

// TestExtractSeverity confirms we can read severity from the various places
// OSV.dev puts it in real responses.
func TestExtractSeverity(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		v    osvVulnerability
		want Severity
	}{
		{
			name: "database_specific severity HIGH",
			v: osvVulnerability{
				DatabaseSpecific: map[string]interface{}{"severity": "HIGH"},
			},
			want: SeverityHigh,
		},
		{
			name: "database_specific severity CRITICAL",
			v: osvVulnerability{
				DatabaseSpecific: map[string]interface{}{"severity": "CRITICAL"},
			},
			want: SeverityCritical,
		},
		{
			name: "database_specific severity MODERATE",
			v: osvVulnerability{
				DatabaseSpecific: map[string]interface{}{"severity": "MODERATE"},
			},
			want: SeverityModerate,
		},
		{
			name: "MEDIUM (alt label) maps to MODERATE",
			v: osvVulnerability{
				DatabaseSpecific: map[string]interface{}{"severity": "MEDIUM"},
			},
			want: SeverityModerate,
		},
		{
			name: "per-affected severity falls back when top-level missing",
			v: osvVulnerability{
				Affected: []osvAffected{
					{DatabaseSpecific: map[string]interface{}{"severity": "HIGH"}},
				},
			},
			want: SeverityHigh,
		},
		{
			name: "CVSS numeric score 9.8 → CRITICAL",
			v: osvVulnerability{
				Severity: []osvSeverityScore{{Type: "CVSS_V3", Score: "9.8"}},
			},
			want: SeverityCritical,
		},
		{
			name: "CVSS numeric score 7.5 → HIGH",
			v: osvVulnerability{
				Severity: []osvSeverityScore{{Type: "CVSS_V3", Score: "7.5"}},
			},
			want: SeverityHigh,
		},
		{
			name: "no severity info → Unknown",
			v:    osvVulnerability{},
			want: SeverityUnknown,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := extractSeverity(tt.v); got != tt.want {
				t.Fatalf("extractSeverity = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestFetchOneParsesOSVResponse uses an httptest server returning a realistic
// OSV.dev shape to confirm the end-to-end parse + range extraction works.
func TestFetchOneParsesOSVResponse(t *testing.T) {
	t.Parallel()

	body := `{
	  "vulns": [{
	    "id": "GHSA-fjxv-7rqg-78g4",
	    "summary": "Server-Side Request Forgery in next",
	    "database_specific": {"severity": "HIGH"},
	    "affected": [{
	      "package": {"ecosystem": "npm", "name": "next"},
	      "ranges": [{
	        "type": "ECOSYSTEM",
	        "events": [
	          {"introduced": "13.4.0"},
	          {"fixed": "13.4.20-canary.13"}
	        ]
	      }]
	    }],
	    "references": [
	      {"type": "ADVISORY", "url": "https://github.com/advisories/GHSA-fjxv-7rqg-78g4"}
	    ]
	  }]
	}`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, body)
	}))
	defer server.Close()

	client := New(WithBaseURL(server.URL), WithoutCache())
	advisories, err := client.fetchOne(context.Background(), "next")
	if err != nil {
		t.Fatalf("fetchOne returned error: %v", err)
	}
	if len(advisories) != 1 {
		t.Fatalf("expected 1 advisory, got %d", len(advisories))
	}
	a := advisories[0]
	if a.ID != "GHSA-fjxv-7rqg-78g4" {
		t.Fatalf("ID = %q, want GHSA-fjxv-7rqg-78g4", a.ID)
	}
	if a.Severity != SeverityHigh {
		t.Fatalf("Severity = %v, want HIGH", a.Severity)
	}
	if a.URL != "https://github.com/advisories/GHSA-fjxv-7rqg-78g4" {
		t.Fatalf("URL = %q, want GHSA URL", a.URL)
	}
	if !a.Affects("13.4.5") {
		t.Fatalf("expected 13.4.5 to be affected")
	}
	if a.Affects("13.4.20") {
		t.Fatalf("13.4.20 (fixed version) should not be affected")
	}
	if a.Affects("13.3.0") {
		t.Fatalf("13.3.0 (before introduced) should not be affected")
	}
}

// TestFetchOneSkipsNonNpmAffected confirms that a vuln spanning multiple
// ecosystems only contributes ranges from the matching npm entry.
func TestFetchOneSkipsNonNpmAffected(t *testing.T) {
	t.Parallel()

	body := `{
	  "vulns": [{
	    "id": "GHSA-test",
	    "database_specific": {"severity": "MODERATE"},
	    "affected": [
	      {"package": {"ecosystem": "PyPI", "name": "next"}, "ranges": [
	        {"type": "ECOSYSTEM", "events": [{"introduced": "0"}, {"fixed": "1.0.0"}]}
	      ]},
	      {"package": {"ecosystem": "npm", "name": "next"}, "ranges": [
	        {"type": "ECOSYSTEM", "events": [{"introduced": "5.0.0"}, {"fixed": "5.5.0"}]}
	      ]}
	    ]
	  }]
	}`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, body)
	}))
	defer server.Close()

	client := New(WithBaseURL(server.URL), WithoutCache())
	advisories, _ := client.fetchOne(context.Background(), "next")
	if len(advisories) != 1 {
		t.Fatalf("expected 1 advisory, got %d", len(advisories))
	}
	// Should only have the npm range, so 0.5.0 (in PyPI range) shouldn't match.
	if advisories[0].Affects("0.5.0") {
		t.Fatalf("PyPI range should not have leaked into npm advisory")
	}
	if !advisories[0].Affects("5.2.0") {
		t.Fatalf("expected 5.2.0 to match npm range")
	}
}

func TestPreferredURLSkipsUnsafeReferences(t *testing.T) {
	t.Parallel()

	got := preferredURL(osvVulnerability{
		References: []osvReference{
			{Type: "ADVISORY", URL: "javascript:alert(1)"},
			{Type: "ADVISORY", URL: "http://github.com/advisories/GHSA-demo"},
			{Type: "WEB", URL: "https://example.com/details"},
		},
	})

	if got != "https://example.com/details" {
		t.Fatalf("preferredURL = %q, want safe https fallback", got)
	}
}

// keep encoding/json compiler-quiet (used in helpers above)
var _ = json.RawMessage(nil)

func TestMalwareReportsNameExactVersions(t *testing.T) {
	t.Parallel()

	response := osvQueryResponse{Vulns: []osvVulnerability{{
		ID:       "MAL-2025-46969",
		Affected: []osvAffected{{Package: osvPackage{Ecosystem: "npm", Name: "chalk"}, Versions: []string{"5.6.1"}}},
	}}}
	advisories := response.toAdvisories("chalk")
	if len(advisories) != 1 || advisories[0].Severity != SeverityCritical {
		t.Fatalf("advisories = %+v", advisories)
	}
	if !advisories[0].Affects("5.6.1") || advisories[0].Affects("5.6.2") || advisories[0].Affects("5.6.0") {
		t.Fatalf("wrong versions affected by %+v", advisories[0])
	}
}
