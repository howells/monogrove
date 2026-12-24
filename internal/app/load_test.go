package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/howells/monogrove/internal/advisory"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
)

func TestPackageNamesSkipsLocalProtocols(t *testing.T) {
	t.Parallel()

	result := &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Dependencies: []scanner.Dependency{
					{Name: "next", Range: "^16.0.0"},
					{Name: "palette", RegistryName: "@acme/palette", Range: "npm:@acme/palette@0.10.0"},
					{Name: "local", Range: "workspace:*", Unpublished: true},
					{Name: "linked", Range: "link:../linked", Unpublished: true},
					{Name: "filedep", Range: "file:../filedep", Unpublished: true},
				},
			},
		},
	}

	names := PackageNames(result)
	if len(names) != 2 || !contains(names, "next") || !contains(names, "@acme/palette") {
		t.Fatalf("PackageNames = %v, want [next @acme/palette]", names)
	}
}

func TestAdvisoryPackageNamesSkipsPrivateRegistryPackages(t *testing.T) {
	t.Parallel()

	result := &scanner.ScanResult{
		Projects: []scanner.Project{
			{
				Dependencies: []scanner.Dependency{
					{Name: "react", Range: "^19.0.0"},
					{Name: "@private/ui", Range: "^1.0.0"},
				},
			},
		},
	}

	names, skipped := AdvisoryPackageNames(result, func(name string) error {
		if name == "react" {
			return nil
		}
		return errors.New("private registry")
	})

	if len(names) != 1 || names[0] != "react" {
		t.Fatalf("AdvisoryPackageNames names = %v, want [react]", names)
	}
	if len(skipped) != 1 || skipped["@private/ui"] == nil {
		t.Fatalf("AdvisoryPackageNames skipped = %v, want @private/ui skip error", skipped)
	}
}

func TestLoadHonorsCancellationDuringScan(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result, err := Load(ctx, t.TempDir(), registry.New(registry.WithoutCache()), nil, nil, nil)
	if result != nil {
		t.Fatalf("Load result = %#v, want nil", result)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Load error = %v, want context.Canceled", err)
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestLoadReportsIncompleteChecksWithoutCallingThemCurrent(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"dependencies":{"next":"1.0.0","react":"1.0.0"}}`), 0600)
	os.WriteFile(filepath.Join(root, "package-lock.json"), []byte(`{"lockfileVersion":3,"packages":{"node_modules/next":{"version":"1.0.0"},"node_modules/react":{"version":"1.0.0"}}}`), 0600)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			io.WriteString(w, `{"vulns":[]}`)
			return
		}
		if r.URL.Path == "/next" {
			http.Error(w, "unavailable", 503)
			return
		}
		io.WriteString(w, `{"dist-tags":{"latest":"1.0.0"},"versions":{"1.0.0":{}}}`)
	}))
	defer server.Close()
	result, err := Load(context.Background(), root, registry.New(registry.WithBaseURL(server.URL), registry.WithoutCache()), advisory.New(advisory.WithBaseURL(server.URL), advisory.WithoutCache()), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, dep := range result.Scan.Projects[0].Dependencies {
		if dep.Name == "next" && (dep.Severity.String() != "unknown" || dep.RegistryCheck.Status != "failed") {
			t.Fatalf("next is falsely current: %+v", dep)
		}
		if dep.AdvisoryCheck.Status != "skipped" {
			t.Fatalf("custom registry must show privacy skip: %+v", dep)
		}
	}
	if result.Spreads[0].WorstSeverity.String() != "unknown" {
		t.Fatalf("spread lost unknown: %+v", result.Spreads)
	}
}

func TestOnlyPublicNamesLeaveTheMac(t *testing.T) {
	root := t.TempDir()
	write := func(path, body string) {
		t.Helper()
		path = filepath.Join(root, path)
		os.MkdirAll(filepath.Dir(path), 0o700)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	asked := map[string]bool{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == "POST" {
			var query struct{ Package struct{ Name string } }
			json.NewDecoder(r.Body).Decode(&query)
			asked["osv "+query.Package.Name] = true
			io.WriteString(w, `{"vulns":[]}`)
			return
		}
		asked["npm"+r.URL.Path] = true
		io.WriteString(w, `{"dist-tags":{"latest":"1.0.0"},"versions":{"1.0.0":{}}}`)
	}))
	defer server.Close()
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"dist-tags":{"latest":"1.0.0"},"versions":{"1.0.0":{}}}`)
	}))
	defer private.Close()

	write("sources/package.json", `{"name":"sources","dependencies":{"public":"^1.0.0","private-git":"git+ssh://git@github.com/acme/private-git.git","private-short":"acme/private-short","private-file":"file:../x","private-tar":"https://acme.test/private-tar.tgz"}}`)
	write("sources/package-lock.json", `{"lockfileVersion":3,"packages":{"":{"dependencies":{"public":"^1.0.0","private-git":"*","private-short":"*","private-tar":"*"}},
		"node_modules/public":{"version":"1.0.0","resolved":"https://registry.npmjs.org/public/-/public-1.0.0.tgz"},
		"node_modules/private-git":{"version":"1.0.0","resolved":"git+ssh://git@github.com/acme/private-git.git#abc"},
		"node_modules/private-short":{"version":"1.0.0","resolved":"git+ssh://git@github.com/acme/private-short.git#abc"},
		"node_modules/private-tar":{"version":"1.0.0","resolved":"https://acme.test/private-tar.tgz","dependencies":{"private-lock":"1"}},
		"node_modules/private-lock":{"version":"1.0.0","resolved":"https://npm.acme.test/private-lock/-/private-lock-1.0.0.tgz"}}}`)
	write("apps/registry/package.json", `{"name":"registry","dependencies":{"private-npmrc":"^1.0.0"}}`)
	write("apps/registry/.npmrc", "registry="+private.URL+"\n")
	write("yarn/package.json", `{"name":"yarn","dependencies":{"private-yarn":"^1.0.0"}}`)
	write("yarn/yarn.lock", "__metadata:\n  version: 8\n")
	write("yarn/.yarnrc.yml", "npmRegistryServer: "+private.URL+"\n")
	write("bun/package.json", `{"name":"bun","dependencies":{"private-bun":"^1.0.0"}}`)
	write("bun/bun.lock", `{"lockfileVersion":1,"workspaces":{"":{"name":"bun"}},"packages":{}}`)
	write("bun/bunfig.toml", "[install]\nregistry = { url = \""+private.URL+"\", token = \"$TOKEN\" }\n")
	write("mono/package.json", `{"name":"mono","private":true,"workspaces":["packages/*"]}`)
	write("mono/packages/a/package.json", `{"name":"a","dependencies":{"private-member":"^1.0.0"}}`)
	write("mono/packages/b/package.json", `{"name":"private-member","version":"1.0.0"}`)

	reg := registry.New(registry.WithBaseURL(server.URL), registry.WithoutCache())
	adv := advisory.New(advisory.WithBaseURL(server.URL), advisory.WithoutCache())
	result, err := Load(context.Background(), root, reg, adv, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name := range asked {
		if strings.Contains(name, "private") {
			t.Errorf("asked a public service about %q", name)
		}
	}
	if !asked["npm/public"] {
		t.Errorf("the public package was not looked up: %v", asked)
	}
	for _, name := range []string{"private-lock", "private-npmrc", "private-yarn", "private-bun"} {
		if !errors.Is(result.AdvisorySkips[name], registry.ErrAdvisoryCustomRegistry) {
			t.Errorf("%s: skip reason = %v", name, result.AdvisorySkips[name])
		}
	}
}
