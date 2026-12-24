package app

import (
	"slices"
	"testing"

	"github.com/howells/monogrove/internal/advisory"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
)

func TestBuildFindingsGroupsEveryAdvisoryForAVersion(t *testing.T) {
	low := advisory.Advisory{ID: "low", Severity: advisory.SeverityLow, FixedIn: []string{"1.1.0"}, AffectedRanges: []advisory.VersionRange{{Introduced: "0", Fixed: "1.1.0"}}}
	high := advisory.Advisory{ID: "high", Severity: advisory.SeverityHigh, FixedIn: []string{"1.2.0", "2.0.1"}, AffectedRanges: []advisory.VersionRange{{Introduced: "0", Fixed: "1.2.0"}, {Introduced: "2.0.0", Fixed: "2.0.1"}}}
	// Only later versions have this one, including a fix for "high".
	later := advisory.Advisory{ID: "later", Severity: advisory.SeverityCritical, FixedIn: []string{"2.0.2"}, AffectedRanges: []advisory.VersionRange{{Introduced: "2.0.0", Fixed: "2.0.2"}}}
	graph := scanner.DependencyGraph{Nodes: []scanner.ResolvedNode{
		{Project: "a", Name: "lib", Version: "1.0.0"},
		{Project: "b", Name: "lib", Version: "1.0.0"},
		{Project: "b", Name: "lib", Version: "1.2.0"},
		{Project: "b", Name: "clean", Version: "1.0.0"},
	}}
	findings := BuildFindings(graph, map[string][]advisory.Advisory{"lib": {low, high, later}}, nil, nil)
	if len(findings) != 1 {
		t.Fatalf("findings = %+v", findings)
	}
	finding := findings[0]
	if len(finding.Instances) != 2 || len(finding.Advisories) != 2 || finding.Advisories[0].ID != "high" || finding.Severity != "HIGH" {
		t.Fatalf("finding = %+v", finding)
	}
	// 1.1.0 leaves "high" open. 2.0.1 brings in "later", which 2.0.2 fixes.
	if want := []string{"1.2.0", "2.0.2"}; !slices.Equal(finding.FixedIn, want) {
		t.Fatalf("fixed in %v, want %v", finding.FixedIn, want)
	}
}

func TestVersionsClearingFollowsFixesToAStableRelease(t *testing.T) {
	between := func(introduced, fixed string) advisory.Advisory {
		return advisory.Advisory{ID: introduced + fixed, FixedIn: []string{fixed}, AffectedRanges: []advisory.VersionRange{{Introduced: introduced, Fixed: fixed}}}
	}
	malware := advisory.Advisory{ID: "MAL", AffectedVersions: []string{"4.4.2"}}
	for _, test := range []struct {
		name      string
		known     []advisory.Advisory
		published []string
		installed string
		want      []string
	}{
		{"the first fix has a problem of its own", []advisory.Advisory{between("0", "1.2.0"), between("1.1.0", "1.3.0")}, nil, "1.0.0", []string{"1.3.0"}},
		{"the only fix is a pre-release", []advisory.Advisory{between("0", "2.0.0-canary.1")}, nil, "1.0.0", []string{}},
		{"malware names no fix", []advisory.Advisory{malware}, []string{"4.4.1", "4.4.2", "4.4.3", "4.5.0", "5.0.0"}, "4.4.2", []string{"4.4.3", "5.0.0"}},
	} {
		got := versionsClearing(test.known, &registry.PackageInfo{Versions: test.published}, test.installed)
		if !slices.Equal(got, test.want) {
			t.Errorf("%s: %v, want %v", test.name, got, test.want)
		}
	}
}
