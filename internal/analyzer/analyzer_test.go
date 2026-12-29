package analyzer

import (
	"testing"

	"github.com/howells/monogrove/internal/advisory"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
)

func TestClassifySeverity(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		current string
		latest  string
		want    scanner.UpdateSeverity
	}{
		{name: "current", current: "1.2.3", latest: "1.2.3", want: scanner.Current},
		{name: "patch", current: "1.2.3", latest: "1.2.4", want: scanner.Patch},
		{name: "minor", current: "1.2.3", latest: "1.3.0", want: scanner.Minor},
		{name: "major", current: "1.2.3", latest: "2.0.0", want: scanner.Major},
		{name: "two majors is still version drift", current: "1.2.3", latest: "3.0.0", want: scanner.Major},
		{name: "workspace", current: "workspace:*", latest: "1.0.0", want: scanner.Unknown},
		{name: "wildcard", current: "1.x", latest: "2.0.0", want: scanner.Unknown},
		{name: "two ranges", current: "1.0.0 || ^2.0.0", latest: "3.0.0", want: scanner.Unknown},
		{name: "upper limit", current: "<2.0.0", latest: "2.0.0", want: scanner.Unknown},
		{name: "lower limit", current: ">2.0.0", latest: "2.0.0", want: scanner.Unknown},
		{name: "tag", current: "latest", latest: "1.0.0", want: scanner.Unknown},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := classifySeverity(tt.current, tt.latest); got != tt.want {
				t.Fatalf("classifySeverity(%q, %q) = %v, want %v", tt.current, tt.latest, got, tt.want)
			}
		})
	}
}

func TestCompareVersions(t *testing.T) {
	t.Parallel()

	if got := compareVersions("1.10.0", "1.2.0"); got <= 0 {
		t.Fatalf("compareVersions returned %d, want positive", got)
	}
}

func TestAnalyzeOnlyAppliesAdvisoriesToLockfileVersions(t *testing.T) {
	t.Parallel()

	result := &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Name: "manifest-only",
				Dependencies: []scanner.Dependency{{
					Name:    "demo",
					Range:   "^1.0.0",
					Current: "1.0.0",
					Source:  scanner.VersionSourceManifest,
				}},
			},
			{
				Name: "locked",
				Dependencies: []scanner.Dependency{{
					Name:    "demo",
					Range:   "^1.0.0",
					Current: "1.0.0",
					Source:  scanner.VersionSourceLockfile,
				}},
			},
		},
	}
	registryData := map[string]*registry.PackageInfo{
		"demo": {Name: "demo", LatestVersion: "1.0.1"},
	}
	advisoryData := map[string][]advisory.Advisory{
		"demo": {{
			ID:       "GHSA-demo",
			Severity: advisory.SeverityHigh,
			AffectedRanges: []advisory.VersionRange{{
				Introduced: "1.0.0",
				Fixed:      "1.0.1",
			}},
		}},
	}

	Analyze(result, registryData, advisoryData)

	manifestDep := result.Projects[0].Dependencies[0]
	if manifestDep.Severity != scanner.Patch {
		t.Fatalf("manifest-only severity = %v, want patch drift only", manifestDep.Severity)
	}
	if len(manifestDep.Advisories) != 0 {
		t.Fatalf("manifest-only advisories = %v, want none", manifestDep.Advisories)
	}

	lockedDep := result.Projects[1].Dependencies[0]
	if lockedDep.Severity != scanner.Critical {
		t.Fatalf("locked severity = %v, want critical", lockedDep.Severity)
	}
	if len(lockedDep.Advisories) != 1 || lockedDep.Advisories[0] != "GHSA-demo" {
		t.Fatalf("locked advisories = %v, want GHSA-demo", lockedDep.Advisories)
	}
}

func TestAnalyzeUsesRegistryNameForNpmAliases(t *testing.T) {
	t.Parallel()

	result := &scanner.ScanResult{
		Projects: []scanner.Project{{
			Name: "aliased",
			Dependencies: []scanner.Dependency{{
				Name:         "palette",
				RegistryName: "@acme/palette",
				Current:      "0.10.0",
				Source:       scanner.VersionSourceLockfile,
			}},
		}},
	}
	registryData := map[string]*registry.PackageInfo{
		"@acme/palette": {Name: "@acme/palette", LatestVersion: "0.10.1"},
	}

	Analyze(result, registryData, nil)

	dep := result.Projects[0].Dependencies[0]
	if dep.Latest != "0.10.1" {
		t.Fatalf("Latest = %q, want 0.10.1", dep.Latest)
	}
	if dep.Severity != scanner.Patch {
		t.Fatalf("Severity = %v, want patch", dep.Severity)
	}
}

func TestBuildPackageSpreadsSortsByProjectCountThenName(t *testing.T) {
	t.Parallel()

	result := &scanner.ScanResult{
		Projects: []scanner.Project{
			{Name: "alpha", Dependencies: []scanner.Dependency{
				{Name: "typescript", Current: "5.0.0", Latest: "5.0.1", Severity: scanner.Patch},
				{Name: "react", Current: "18.0.0", Latest: "19.0.0", Severity: scanner.Major},
				{Name: "next", Current: "15.0.0", Latest: "16.0.0", Severity: scanner.Major},
			}},
			{Name: "beta", Dependencies: []scanner.Dependency{
				{Name: "typescript", Current: "5.0.0", Latest: "5.0.1", Severity: scanner.Patch},
				{Name: "react", Current: "18.0.0", Latest: "19.0.0", Severity: scanner.Major},
			}},
			{Name: "gamma", Dependencies: []scanner.Dependency{
				{Name: "typescript", Current: "5.0.0", Latest: "5.0.1", Severity: scanner.Patch},
			}},
		},
	}

	spreads := BuildPackageSpreads(result)
	got := []string{spreads[0].Name, spreads[1].Name, spreads[2].Name}
	want := []string{"typescript", "react", "next"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("spreads[%d] = %q, want %q (full order: %v)", i, got[i], want[i], got)
		}
	}
}

func TestBuildPackageSpreadsAttachesGuidance(t *testing.T) {
	t.Parallel()

	result := &scanner.ScanResult{
		Projects: []scanner.Project{{
			Name: "web",
			Dependencies: []scanner.Dependency{{
				Name:     "lodash",
				Current:  "4.17.21",
				Latest:   "4.17.21",
				Severity: scanner.Current,
			}},
		}},
	}

	spreads := BuildPackageSpreads(result)
	if len(spreads) != 1 {
		t.Fatalf("BuildPackageSpreads returned %d spreads, want 1", len(spreads))
	}
	if len(spreads[0].Guidance) != 1 {
		t.Fatalf("Guidance count = %d, want 1", len(spreads[0].Guidance))
	}
	if spreads[0].Guidance[0].ID != "lodash-esm-tree-shaking" {
		t.Fatalf("Guidance ID = %q, want lodash-esm-tree-shaking", spreads[0].Guidance[0].ID)
	}
}

func TestBuildPackageSpreadsUsesVersionsForGuidance(t *testing.T) {
	t.Parallel()

	result := &scanner.ScanResult{
		Projects: []scanner.Project{{
			Name: "web",
			Dependencies: []scanner.Dependency{{
				Name:     "core-js",
				Current:  "2.6.12",
				Latest:   "3.38.0",
				Severity: scanner.Major,
			}},
		}},
	}

	spreads := BuildPackageSpreads(result)
	if len(spreads) != 1 {
		t.Fatalf("BuildPackageSpreads returned %d spreads, want 1", len(spreads))
	}
	if len(spreads[0].Guidance) != 1 || spreads[0].Guidance[0].ID != "core-js-v2" {
		t.Fatalf("Guidance = %#v, want core-js-v2 note", spreads[0].Guidance)
	}
}

func TestPackageSpreadsKeepTheWorstAdvisoryRating(t *testing.T) {
	project := func(name, version, rating string) scanner.Project {
		return scanner.Project{Name: name, Dependencies: []scanner.Dependency{{
			Name: "tar", Current: version, Severity: scanner.Critical, SecuritySeverity: rating,
		}}}
	}
	spreads := BuildPackageSpreads(&scanner.ScanResult{Projects: []scanner.Project{
		project("a", "1.0.0", "HIGH"), project("b", "2.0.0", "CRITICAL"), project("c", "2.0.0", "HIGH"),
	}})
	if got := spreads[0].Security; got != "CRITICAL" {
		t.Errorf("package rating = %q", got)
	}
	for i, want := range []string{"critical", "high"} { // Newest version first.
		usage := spreads[0].VersionSpread[i]
		if got := scanner.SeverityLabel(usage.Severity, usage.Security); got != want {
			t.Errorf("%s = %q, want %q", usage.Version, got, want)
		}
	}
}
