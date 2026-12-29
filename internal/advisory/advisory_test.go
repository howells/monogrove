package advisory

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// TestVersionRangeContains covers the edges of the (introduced, fixed) interval
// that decides whether an installed version is vulnerable.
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

	ranges, _, fixed := extractAffected(affected)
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
func TestSeverityOf(t *testing.T) {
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
			name: "CVSS 3.1 vector",
			v: osvVulnerability{
				Severity: []osvSeverityScore{{Type: "CVSS_V3", Score: "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"}},
			},
			want: SeverityCritical,
		},
		{
			name: "CVSS 3.0 vector",
			v: osvVulnerability{
				Severity: []osvSeverityScore{{Type: "CVSS_V3", Score: "CVSS:3.0/AV:N/AC:L/PR:N/UI:N/S:U/C:N/I:N/A:H"}},
			},
			want: SeverityHigh,
		},
		{
			name: "the worst of several CVSS vectors",
			v: osvVulnerability{
				Severity: []osvSeverityScore{
					{Type: "CVSS_V3", Score: "CVSS:3.1/AV:N/AC:H/PR:N/UI:R/S:U/C:L/I:N/A:N"},
					{Type: "CVSS_V4", Score: "CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:H/VI:H/VA:H/SC:N/SI:N/SA:N"},
				},
			},
			want: SeverityCritical,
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
			affected := osvAffected{}
			if len(tt.v.Affected) > 0 {
				affected = tt.v.Affected[0]
			}
			if got := tt.v.severityOf(affected); got != tt.want {
				t.Fatalf("severityOf = %v, want %v", got, tt.want)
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

func TestFetchOneReadsEveryPage(t *testing.T) {
	advisory := func(id string) string {
		return `{"id":"` + id + `","database_specific":{"severity":"HIGH"},"affected":[{"package":{"ecosystem":"npm","name":"next"},"ranges":[{"type":"SEMVER","events":[{"introduced":"0"}]}]}]}`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var query osvQuery
		if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
			t.Error(err)
		}
		if query.PageToken == "" {
			fmt.Fprint(w, `{"vulns":[`+advisory("GHSA-1")+`],"next_page_token":"second"}`)
			return
		}
		fmt.Fprint(w, `{"vulns":[`+advisory("GHSA-2")+`]}`)
	}))
	defer server.Close()

	advisories, err := New(WithBaseURL(server.URL), WithoutCache()).fetchOne(context.Background(), "next")
	if err != nil {
		t.Fatal(err)
	}
	if len(advisories) != 2 || advisories[1].ID != "GHSA-2" {
		t.Fatalf("advisories = %+v, want both pages", advisories)
	}
}

func TestAffectedRangesDoNotDependOnTheOrderOfEvents(t *testing.T) {
	ranges, fixed := affectedRanges([]osvEvent{
		{Introduced: "1.0.0"}, {Introduced: "2.0.0"}, {Fixed: "2.3.0"}, {Fixed: "1.2.0"},
	})
	want := []VersionRange{{Introduced: "1.0.0", Fixed: "1.2.0"}, {Introduced: "2.0.0", Fixed: "2.3.0"}}
	if !slices.Equal(ranges, want) || !slices.Equal(fixed, []string{"1.2.0", "2.3.0"}) {
		t.Fatalf("ranges = %+v, fixed = %v", ranges, fixed)
	}
}

func TestASecondFixDoesNotReopenARange(t *testing.T) {
	ranges, _ := affectedRanges([]osvEvent{{Introduced: "1.0.0"}, {Fixed: "1.2.0"}, {Fixed: "1.5.0"}})
	advisory := Advisory{AffectedRanges: ranges}
	if !advisory.Affects("1.1.0") || advisory.Affects("1.3.0") {
		t.Fatalf("ranges = %+v, want only 1.0.0 up to 1.2.0", ranges)
	}
}

func TestBuildMetadataDoesNotHideAnAffectedVersion(t *testing.T) {
	advisory := Advisory{AffectedVersions: []string{"5.6.1"}}
	if !advisory.Affects("5.6.1+build.1") {
		t.Fatal("5.6.1+build.1 is 5.6.1")
	}
}

func TestARatingIsForTheQueriedPackage(t *testing.T) {
	for name, affected := range map[string]string{
		"score of its own":    `{"package":{"ecosystem":"npm","name":"widget"},"versions":["1.0.0"],"severity":[{"type":"CVSS_V3","score":"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"}]}`,
		"other package first": `{"package":{"ecosystem":"npm","name":"other"},"database_specific":{"severity":"LOW"}},{"package":{"ecosystem":"npm","name":"widget"},"versions":["1.0.0"],"database_specific":{"severity":"CRITICAL"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			var response osvQueryResponse
			if err := json.Unmarshal([]byte(`{"vulns":[{"id":"GHSA-1","database_specific":{"severity":"LOW"},"affected":[`+affected+`]}]}`), &response); err != nil {
				t.Fatal(err)
			}
			if got := response.toAdvisories("widget"); len(got) != 1 || got[0].Severity != SeverityCritical {
				t.Errorf("got %+v, want one critical advisory", got)
			}
		})
	}
}

func TestOneAdvisoryCanRateVersionsDifferently(t *testing.T) {
	var response osvQueryResponse
	if err := json.Unmarshal([]byte(`{"vulns":[{"id":"GHSA-1","database_specific":{"severity":"CRITICAL"},"affected":[
		{"package":{"ecosystem":"npm","name":"widget"},"versions":["1.0.0","3.0.0"],"database_specific":{"severity":"LOW"}},
		{"package":{"ecosystem":"npm","name":"widget"},"versions":["2.0.0"]},
		{"package":{"ecosystem":"npm","name":"widget"},"versions":["3.0.0"],"database_specific":{"severity":"HIGH"}}]}]}`), &response); err != nil {
		t.Fatal(err)
	}
	advisories := response.toAdvisories("widget")
	for version, want := range map[string]Severity{"1.0.0": SeverityLow, "2.0.0": SeverityCritical, "3.0.0": SeverityHigh} {
		if got := Affecting(advisories, version); len(got) != 1 || got[0].Severity != want {
			t.Errorf("%s: got %+v, want one advisory rated %s", version, got, want)
		}
	}
}

func TestAnEmptyAnswerIsNotACheck(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "null") }))
	defer server.Close()
	if _, err := New(WithBaseURL(server.URL), WithoutCache()).fetchOne(context.Background(), "widget"); err == nil {
		t.Error("null was read as no advisories")
	}
}

func TestWhereARangeEnds(t *testing.T) {
	for name, tc := range map[string]struct {
		events []osvEvent
		fixed  int
	}{
		"fixed in a prerelease of 0.0.0": {[]osvEvent{{Introduced: "0"}, {Fixed: "0.0.0-beta.2"}}, 1},
		"limit":                          {[]osvEvent{{Introduced: "0.1.0"}, {Limit: "1.0.0"}}, 0},
	} {
		ranges, fixed := affectedRanges(tc.events)
		if advisory := (Advisory{AffectedRanges: ranges}); advisory.Affects("1.0.0") || len(fixed) != tc.fixed {
			t.Errorf("%s: ranges = %+v, fixed = %v", name, ranges, fixed)
		}
	}
	ranges, _ := affectedRanges([]osvEvent{{Introduced: "0.1.0"}, {Limit: "*"}})
	if advisory := (Advisory{AffectedRanges: ranges}); !advisory.Affects("1.0.0") {
		t.Errorf("no limit: ranges = %+v", ranges)
	}
}

func TestPagesThatRepeatAreAnError(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		fmt.Fprintf(w, `{"next_page_token":"%d"}`, requests%2)
	}))
	defer server.Close()
	if _, err := New(WithBaseURL(server.URL), WithoutCache()).fetchOne(context.Background(), "widget"); err == nil || requests != 3 {
		t.Errorf("%d requests, %v", requests, err)
	}
}
