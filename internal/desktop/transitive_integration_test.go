package desktop

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/howells/monogrove/internal/advisory"
	"github.com/howells/monogrove/internal/registry"
)

func TestSecurityRefreshThroughRealPackageManagers(t *testing.T) {
	for _, scenario := range []struct{ pm, mode string }{{"npm", "refresh"}, {"pnpm", "refresh"}, {"npm", "parent"}, {"pnpm", "parent"}, {"npm", "unsolved"}, {"pnpm", "unsolved"}, {"pnpm", "filtered"}, {"pnpm", "mixed"}} {
		pm, mode := scenario.pm, scenario.mode
		t.Run(pm+"/"+mode, func(t *testing.T) {
			childRange := func(version string) string {
				if (mode == "parent" || mode == "unsolved") && version == "1.0.0" {
					return "1.0.0"
				}
				if mode == "parent" {
					return "^1.0.1"
				}
				return "^1.0.0"
			}
			if _, err := exec.LookPath(pm); err != nil {
				t.Skip(pm + " is not installed")
			}
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			root := t.TempDir()
			var published atomic.Bool
			tarballs := map[string][]byte{}
			for _, entry := range []struct{ name, version string }{{"monogrove-parent", "1.0.0"}, {"monogrove-parent", "1.0.1"}, {"monogrove-child", "1.0.0"}, {"monogrove-child", "1.0.1"}} {
				manifest := map[string]any{"name": entry.name, "version": entry.version}
				if entry.name == "monogrove-parent" {
					manifest["dependencies"] = map[string]string{"monogrove-child": childRange(entry.version)}
				}
				data, _ := json.Marshal(manifest)
				var body bytes.Buffer
				gz := gzip.NewWriter(&body)
				archive := tar.NewWriter(gz)
				archive.WriteHeader(&tar.Header{Name: "package/package.json", Mode: 0644, Size: int64(len(data))})
				archive.Write(data)
				archive.Close()
				gz.Close()
				tarballs[entry.name+"-"+entry.version] = body.Bytes()
			}
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/query" {
					var query struct {
						Package struct {
							Name string `json:"name"`
						} `json:"package"`
					}
					json.NewDecoder(r.Body).Decode(&query)
					if query.Package.Name == "monogrove-child" {
						fmt.Fprint(w, `{"vulns":[{"id":"GHSA-proof","summary":"Fixture vulnerability","database_specific":{"severity":"HIGH"},"affected":[{"package":{"ecosystem":"npm","name":"monogrove-child"},"ranges":[{"type":"SEMVER","events":[{"introduced":"0"},{"fixed":"1.0.1"}]}]}]}]}`)
					} else {
						fmt.Fprint(w, `{"vulns":[]}`)
					}
					return
				}
				path := strings.TrimPrefix(r.URL.Path, "/")
				if strings.HasSuffix(path, ".tgz") {
					w.Write(tarballs[strings.TrimSuffix(path[strings.LastIndex(path, "/")+1:], ".tgz")])
					return
				}
				parts := strings.Split(path, "/")
				name := parts[0]
				if name != "monogrove-child" && name != "monogrove-parent" {
					http.NotFound(w, r)
					return
				}
				version := "1.0.0"
				if (name == "monogrove-child" || mode == "parent") && published.Load() {
					version = "1.0.1"
				}
				metadata := func(v string) map[string]any {
					sum := sha512.Sum512(tarballs[name+"-"+v])
					item := map[string]any{"name": name, "version": v, "dist": map[string]string{
						"tarball":   server.URL + "/" + name + "/-/" + name + "-" + v + ".tgz",
						"integrity": "sha512-" + base64.StdEncoding.EncodeToString(sum[:]),
					}}
					if name == "monogrove-parent" {
						item["dependencies"] = map[string]string{"monogrove-child": childRange(v)}
					}
					return item
				}
				if len(parts) == 2 {
					json.NewEncoder(w).Encode(metadata(parts[1]))
					return
				}
				versions := map[string]any{"1.0.0": metadata("1.0.0")}
				if version == "1.0.1" {
					versions[version] = metadata(version)
				}
				json.NewEncoder(w).Encode(map[string]any{"name": name, "dist-tags": map[string]string{"latest": version}, "versions": versions})
			}))
			defer server.Close()
			write := func(path, body string) {
				t.Helper()
				os.MkdirAll(filepath.Dir(path), 0700)
				if err := os.WriteFile(path, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write(filepath.Join(root, ".npmrc"), "registry="+server.URL+"\naudit=false\nfund=false\n")
			if pm == "pnpm" {
				write(filepath.Join(root, "package.json"), `{"name":"workspace","private":true}`)
				write(filepath.Join(root, "pnpm-workspace.yaml"), "packages:\n  - 'packages/*'\n")
				for _, project := range []string{"a", "b"} {
					manifest := fmt.Sprintf(`{"name":"%s","dependencies":{"monogrove-parent":"^1.0.0"}}`, project)
					if mode == "mixed" && project == "a" {
						manifest = `{"name":"a","dependencies":{"monogrove-child":"^1.0.0"}}`
					}
					write(filepath.Join(root, "packages", project, "package.json"), manifest)
				}
			} else {
				write(filepath.Join(root, "package.json"), `{"name":"app","dependencies":{"monogrove-parent":"^1.0.0"}}`)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			install := exec.CommandContext(ctx, pm, "install", "--ignore-scripts")
			install.Dir = root
			if out, err := install.CombinedOutput(); err != nil {
				t.Fatalf("fixture install: %v %s", err, out)
			}
			published.Store(true)
			s := NewService(root)
			s.reg = registry.New(registry.WithBaseURL(server.URL), registry.WithoutCache(), registry.WithNPMConfigFromRoot(root))
			s.adv = advisory.New(advisory.WithBaseURL(server.URL), advisory.WithoutCache())
			for _, name := range []string{"monogrove-parent", "monogrove-child"} {
				if err := s.reg.SetAdvisoryPermission(name, true); err != nil {
					t.Fatal(err)
				}
			}
			snapshot, err := s.Load(ctx, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(snapshot.Findings) != 1 {
				t.Fatalf("expected grouped transitive finding, got %+v", snapshot.Findings)
			}
			projects := []string{}
			for _, node := range snapshot.Findings[0].Exposures {
				if !slices.Contains(projects, node.Project) {
					projects = append(projects, node.Project)
				}
			}
			if mode == "filtered" {
				projects = projects[:1]
				if _, err := s.Load(ctx, projects, nil); err != nil {
					t.Fatal(err)
				}
			}
			plan, err := s.DryRunUpdate(ctx, UpdateRequest{Package: "monogrove-child", Projects: projects, Strategy: StrategySecurity})
			if mode == "unsolved" {
				if err == nil || !strings.Contains(err.Error(), "investigate") {
					t.Fatalf("expected investigation, got %+v %v", plan, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if mode == "refresh" && (len(plan.Projects) != 1 || !plan.Projects[0].LockRefresh) {
				t.Fatalf("not one shared refresh: %+v", plan)
			}
			if mode == "parent" && (len(plan.Projects) == 0 || plan.Projects[0].Package != "monogrove-parent" || plan.Projects[0].NewVersion != "1.0.1") {
				t.Fatalf("not a compatible parent update: %+v", plan)
			}
			if mode == "filtered" && len(plan.Projects[0].Consumers) != 2 {
				t.Fatalf("shared consumer omitted: %+v", plan)
			}
			if mode == "mixed" && len(plan.Projects) != 2 {
				t.Fatalf("mixed selection omitted: %+v", plan)
			}
			run, err := s.RunUpdate(ctx, UpdateRequest{PlanID: plan.PlanID, Package: "monogrove-child", Projects: projects, Strategy: StrategySecurity}, nil)
			if err != nil {
				t.Fatal(err)
			}
			// pnpm sometimes leaves the transitive copy alone when another project
			// has the package as a direct dependency. The run must then say so.
			if refresh := run.Projects[0]; mode == "mixed" && !refresh.SecurityVerified {
				remaining := 0
				for _, observed := range refresh.SecurityObserved {
					remaining += len(observed.Remaining)
				}
				if refresh.Success || refresh.Error == "" || remaining == 0 || run.Updated != len(plan.Projects)-1 {
					t.Fatalf("unfixed copy not reported: %+v", run.Projects)
				}
				return
			}
			if run.Updated != len(plan.Projects) || !run.Projects[0].SecurityVerified {
				t.Fatalf("remedy not verified: %+v", run.Projects)
			}
			for _, project := range s.last.Scan.Projects {
				b, _ := os.ReadFile(filepath.Join(project.Path, "package.json"))
				// Check only dependency sections; name/private are not maps.
				var parsed struct {
					Dependencies map[string]any `json:"dependencies"`
				}
				json.Unmarshal(b, &parsed)
				if _, exists := parsed.Dependencies["monogrove-child"]; exists && mode != "mixed" {
					t.Fatal("transitive package was added as a direct dependency")
				}
			}
		})
	}
}
