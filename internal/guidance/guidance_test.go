package guidance

import (
	"strings"
	"testing"
)

func TestLookupReturnsCuratedGuidance(t *testing.T) {
	t.Parallel()

	notes := Lookup("lodash", []string{"4.17.21"})
	if len(notes) != 1 {
		t.Fatalf("Lookup(lodash) returned %d notes, want 1", len(notes))
	}
	note := notes[0]
	if note.ID != "lodash-esm-tree-shaking" {
		t.Fatalf("note ID = %q, want lodash-esm-tree-shaking", note.ID)
	}
	if note.Package != "lodash" {
		t.Fatalf("note Package = %q, want lodash", note.Package)
	}
	if note.Confidence != "high" {
		t.Fatalf("note Confidence = %q, want high", note.Confidence)
	}
	if note.WhenToIgnore == "" {
		t.Fatalf("note WhenToIgnore is empty")
	}
}

func TestLookupHandlesGroupedPackageNames(t *testing.T) {
	t.Parallel()

	notes := Lookup("request-promise-native", []string{"1.0.9"})
	if len(notes) != 1 {
		t.Fatalf("Lookup(request-promise-native) returned %d notes, want 1", len(notes))
	}
	if notes[0].ID != "request-deprecated" {
		t.Fatalf("note ID = %q, want request-deprecated", notes[0].ID)
	}
	if notes[0].Package != "request-promise-native" {
		t.Fatalf("note Package = %q, want request-promise-native", notes[0].Package)
	}
}

func TestLookupAppliesVersionSensitiveRules(t *testing.T) {
	t.Parallel()

	if notes := Lookup("core-js", []string{"3.36.0"}); len(notes) != 0 {
		t.Fatalf("Lookup(core-js@3) returned %d notes, want none", len(notes))
	}
	notes := Lookup("core-js", []string{"^2.6.12"})
	if len(notes) != 1 {
		t.Fatalf("Lookup(core-js@2) returned %d notes, want 1", len(notes))
	}
	if notes[0].ID != "core-js-v2" {
		t.Fatalf("note ID = %q, want core-js-v2", notes[0].ID)
	}
}

func TestLookupStaysQuietForHealthyPackages(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"react", "typescript", "zod", "@tanstack/react-query"} {
		if notes := Lookup(name, []string{"1.0.0"}); len(notes) != 0 {
			t.Fatalf("Lookup(%s) returned %d notes, want none", name, len(notes))
		}
	}
}

func TestEveryRuleIsComplete(t *testing.T) {
	t.Parallel()

	confidences := map[string]bool{"low": true, "medium": true, "high": true}
	seen := map[string]bool{}
	for i, r := range rules {
		if len(r.names) == 0 {
			t.Fatalf("rule %d has no package names", i)
		}
		note := r.note
		label := "rule " + note.ID
		if note.ID == "" {
			label = "rule " + strings.Join(r.names, "/")
			if note.ID == "" {
				t.Fatalf("%s has no ID", label)
			}
		}
		if seen[note.ID] {
			t.Fatalf("duplicate note ID %q", note.ID)
		}
		seen[note.ID] = true
		for field, value := range map[string]string{
			"Category":       note.Category,
			"Title":          note.Title,
			"Suggested":      note.Suggested,
			"Reason":         note.Reason,
			"Confidence":     note.Confidence,
			"Effort":         note.Effort,
			"WhenToIgnore":   note.WhenToIgnore,
			"Recommendation": note.Recommendation,
			"Prompt":         note.Prompt,
		} {
			if strings.TrimSpace(value) == "" {
				t.Fatalf("%s has empty %s", label, field)
			}
		}
		if !confidences[note.Confidence] {
			t.Fatalf("%s has unknown Confidence %q", label, note.Confidence)
		}
	}
}

func TestLookupStampsReviewMetadata(t *testing.T) {
	t.Parallel()

	notes := Lookup("uuid", []string{"9.0.0"})
	if len(notes) != 1 {
		t.Fatalf("Lookup(uuid) returned %d notes, want 1", len(notes))
	}
	if notes[0].ReviewedAt != CurationReviewed {
		t.Fatalf("ReviewedAt = %q, want %q", notes[0].ReviewedAt, CurationReviewed)
	}
	if notes[0].Prompt == "" {
		t.Fatalf("Prompt is empty")
	}
}

func TestReviewedDatesFollowCurationHistory(t *testing.T) {
	t.Parallel()

	if CurationCreated != "2026-05-02" {
		t.Fatalf("CurationCreated = %q, want the first-shipped date", CurationCreated)
	}
	if CurationReviewed < CurationCreated {
		t.Fatalf("CurationReviewed %q predates CurationCreated %q", CurationReviewed, CurationCreated)
	}
}

func TestNewCurationsLookup(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"react-scripts":       "react-scripts-sunset",
		"create-react-app":    "react-scripts-sunset",
		"react-test-renderer": "react-test-renderer-deprecated",
		"protractor":          "protractor-retired",
		"angular":             "angularjs-end-of-life",
		"react-router-dom":    "react-router-dom-v7",
		"@material-ui/core":   "material-ui-mui-rename",
		"react-apollo":        "react-apollo-client-rename",
		"apollo-server":       "apollo-server-v4",
		"node-uuid":           "node-uuid-renamed",
		"querystring":         "legacy-querystring-urlsearchparams",
		"md5":                 "weak-hash-libs",
		"node-forge":          "weak-hash-libs",
		"uglify-es":           "uglify-retired",
		"nanoid":              "nanoid-randomuuid",
		"nyc":                 "nyc-runner-coverage",
		"del":                 "rimraf-fs-rm",
		"make-dir":            "mkdirp-fs-mkdir",
	}
	for name, want := range cases {
		notes := Lookup(name, []string{"1.0.0"})
		if len(notes) != 1 {
			t.Fatalf("Lookup(%s) returned %d notes, want 1", name, len(notes))
		}
		if notes[0].ID != want {
			t.Fatalf("Lookup(%s) ID = %q, want %q", name, notes[0].ID, want)
		}
	}
	if notes := Lookup("query-string", []string{"1.0.0"}); len(notes) != 1 || notes[0].ID != "query-string-urlsearchparams" {
		t.Fatalf("Lookup(query-string) crossed matches with querystring: %+v", notes)
	}
	if notes := Lookup("angular-cli", []string{"1.0.0"}); len(notes) != 0 {
		t.Fatalf("Lookup(angular-cli) should stay quiet: %+v", notes)
	}
}
