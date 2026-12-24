package desktop

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/howells/monogrove/internal/advisory"
	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
)

func TestParentUpdateIsRefusedWhenAnotherPackageAlsoPullsInTheParent(t *testing.T) {
	root := t.TempDir()
	lock := `{"lockfileVersion":3,"packages":{"":{"dependencies":{"parent":"1","other":"1"}},"node_modules/other":{"version":"1.0.0","dependencies":{"parent":"1"}},"node_modules/parent":{"version":"1.0.0","dependencies":{"child":"1"}},"node_modules/child":{"version":"1.0.0"}}}`
	if err := os.WriteFile(filepath.Join(root, "package-lock.json"), []byte(lock), 0o600); err != nil {
		t.Fatal(err)
	}
	result := &groveapp.LoadResult{Scan: &scanner.ScanResult{Projects: []scanner.Project{{Name: "app", Path: root, PackageManager: scanner.NPM}}}}
	node := scanner.ResolvedNode{Project: "app", Name: "child", Version: "1.0.0", Path: []string{"parent@1.0.0", "child@1.0.0"}}
	_, err := NewService(root).compatibleParentTarget(context.Background(), result, node, "child", "parent", "1.0.0")
	if err == nil || !strings.Contains(err.Error(), "the immediate parent is also transitive") {
		t.Fatalf("err = %v", err)
	}
}

func TestLockfileRefreshIsRefusedForBunAndYarn(t *testing.T) {
	for _, lockfile := range []string{"bun.lock", "yarn.lock"} {
		root := t.TempDir()
		manifest := func(version, dependencies string) string {
			return `{"name":"parent","version":"` + version + `","dependencies":` + dependencies + `}`
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, manifest("1.0.0", `{"child":"^1.0.0"}`))
		}))
		s := NewService(root)
		s.reg = registry.New(registry.WithBaseURL(server.URL), registry.WithoutCache())
		result := &groveapp.LoadResult{
			AdvisoryData: map[string][]advisory.Advisory{"child": {{ID: "GHSA-test", FixedIn: []string{"1.0.1"}}}},
			Findings: []groveapp.Finding{{Package: "child", Version: "1.0.0", Check: scanner.Check{Status: "checked"}, Instances: []scanner.ResolvedNode{
				{Project: "app", Name: "child", Version: "1.0.0", Lockfile: filepath.Join(root, lockfile), Path: []string{"parent@1.0.0", "child@1.0.0"}},
			}}},
		}
		targets, err := s.transitiveSecurityTargets(context.Background(), result, "child", "", []string{"app"})
		server.Close()
		if err == nil || !strings.Contains(err.Error(), "with npm and pnpm") {
			t.Fatalf("%s: targets = %+v, err = %v", lockfile, targets, err)
		}
	}
}
