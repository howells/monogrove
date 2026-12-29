package desktop

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/howells/monogrove/internal/advisory"
	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
)

func TestSecurityPlanChoosesSmallestVersionFixingAllAdvisories(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"dependencies":{"lib":"^1.0.0"}}`), 0600)
	s := NewService(root)
	now := time.Now()
	s.last = &groveapp.LoadResult{
		Scan:         &scanner.ScanResult{Projects: []scanner.Project{{Name: "app", Path: root, PackageManager: scanner.NPM, Dependencies: []scanner.Dependency{{Name: "lib", Range: "^1.0.0", Current: "1.0.0", Source: scanner.VersionSourceLockfile, AdvisoryCheck: scanner.Check{Status: "checked", LastSuccess: &now}}}}}},
		RegistryData: map[string]*registry.PackageInfo{"lib": {Name: "lib", Versions: []string{"1.0.0", "1.0.1", "1.0.2", "1.9.0", "2.0.0"}, FetchedAt: now}},
		AdvisoryData: map[string][]advisory.Advisory{"lib": {{ID: "A", AffectedRanges: []advisory.VersionRange{{Introduced: "0", Fixed: "1.0.1"}}}, {ID: "B", AffectedRanges: []advisory.VersionRange{{Introduced: "0", Fixed: "1.0.2"}}}}},
	}
	plan, err := s.DryRunUpdate(context.Background(), UpdateRequest{Package: "lib", Projects: []string{"app"}, Strategy: StrategySecurity})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Projects) != 1 || plan.Projects[0].NewVersion != "1.0.2" {
		t.Fatalf("not minimal: %+v", plan)
	}
}
