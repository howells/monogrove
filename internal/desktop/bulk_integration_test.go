package desktop

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/howells/monogrove/internal/advisory"
	"github.com/howells/monogrove/internal/registry"
)

// startRegistry serves versions 1.0.0 and 1.0.1 of any package. None has an
// advisory.
func startRegistry(t *testing.T) string {
	pack := func(name, version string) []byte {
		manifest := fmt.Sprintf(`{"name":%q,"version":%q}`, name, version)
		var body bytes.Buffer
		gz := gzip.NewWriter(&body)
		archive := tar.NewWriter(gz)
		archive.WriteHeader(&tar.Header{Name: "package/package.json", Mode: 0o644, Size: int64(len(manifest))})
		archive.Write([]byte(manifest))
		archive.Close()
		gz.Close()
		return body.Bytes()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/query", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"vulns":[]}`) })
	mux.HandleFunc("GET /{name}/-/{version}", func(w http.ResponseWriter, r *http.Request) {
		w.Write(pack(r.PathValue("name"), strings.TrimSuffix(r.PathValue("version"), ".tgz")))
	})
	mux.HandleFunc("GET /{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		versions := map[string]any{}
		for _, version := range []string{"1.0.0", "1.0.1"} {
			sum := sha512.Sum512(pack(name, version))
			versions[version] = map[string]any{"name": name, "version": version, "dist": map[string]string{
				"tarball":   fmt.Sprintf("http://%s/%s/-/%s.tgz", r.Host, name, version),
				"integrity": "sha512-" + base64.StdEncoding.EncodeToString(sum[:]),
			}}
		}
		json.NewEncoder(w).Encode(map[string]any{"name": name, "dist-tags": map[string]string{"latest": "1.0.1"}, "versions": versions})
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server.URL
}

// Package managers write a range of their own when they update a package. The next
// command must not take that for someone else's edit.
func TestBulkUpdatesThroughRealPackageManagers(t *testing.T) {
	for _, manager := range []string{"npm", "pnpm", "bun"} {
		for _, wanted := range []string{"^1.0.0", "~1.0.0", "1.x", "*", "<2", ">=1", "~1.x", "latest"} {
			for _, strategy := range []UpdateStrategy{StrategyCurrentRange, StrategyLatest} {
				t.Run(fmt.Sprintf("%s/%s/%s", manager, wanted, strategy), func(t *testing.T) {
					t.Parallel()
					if _, err := exec.LookPath(manager); err != nil {
						t.Skip(manager + " is not installed")
					}
					address := startRegistry(t)
					root := t.TempDir()
					write := func(contents string) {
						if err := os.WriteFile(filepath.Join(root, "app", "package.json"), []byte(contents), 0o600); err != nil {
							t.Fatal(err)
						}
					}
					if err := os.Mkdir(filepath.Join(root, "app"), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(root, "app", ".npmrc"), []byte("registry="+address+"\naudit=false\nfund=false\n"), 0o600); err != nil {
						t.Fatal(err)
					}
					install := func() {
						command := exec.CommandContext(t.Context(), manager, "install")
						command.Dir = filepath.Join(root, "app")
						if out, err := command.CombinedOutput(); err != nil {
							t.Fatalf("install: %v %s", err, out)
						}
					}
					write(`{"name":"app","dependencies":{"one":"1.0.0","two":"1.0.0"}}`)
					install()
					write(fmt.Sprintf(`{"name":"app","dependencies":{"one":%q,"two":%q}}`, wanted, wanted))
					if manager == "npm" {
						install()
					} else { // Installing again could take a newer version for the wider range.
						lockfile := filepath.Join(root, "app", map[string]string{"pnpm": "pnpm-lock.yaml", "bun": "bun.lock"}[manager])
						lock, err := os.ReadFile(lockfile)
						if err != nil {
							t.Fatal(err)
						}
						lock = []byte(strings.NewReplacer("specifier: 1.0.0", fmt.Sprintf("specifier: %q", wanted), `"one": "1.0.0"`, fmt.Sprintf(`"one": %q`, wanted), `"two": "1.0.0"`, fmt.Sprintf(`"two": %q`, wanted)).Replace(string(lock)))
						if err := os.WriteFile(lockfile, lock, 0o600); err != nil {
							t.Fatal(err)
						}
					}
					s := NewService(root)
					s.reg = registry.New(registry.WithBaseURL(address), registry.WithoutCache(), registry.WithNPMConfigFromRoot(root))
					s.adv = advisory.New(advisory.WithBaseURL(address), advisory.WithoutCache())
					if _, err := s.Load(t.Context(), nil, nil); err != nil {
						t.Fatal(err)
					}
					req := ProjectUpdateRequest{Projects: []string{"app"}, Strategy: strategy}
					plan, err := s.DryRunProjectUpdateAll(t.Context(), req)
					if err != nil {
						t.Fatal(err)
					}
					req.PlanID = plan.PlanID
					run, err := s.RunProjectUpdateAll(t.Context(), req, nil)
					if err != nil || plan.Count != 2 {
						t.Fatalf("%d planned, %v", plan.Count, err)
					}
					for _, target := range run.Projects {
						// pnpm and Bun keep an installed version that the range allows.
						kept := manager != "npm" && strategy == StrategyCurrentRange && strings.Contains(target.Error, "is still installed")
						if !target.Success && !kept {
							t.Errorf("%s: %s", target.Package, target.Error)
						}
					}
				})
			}
		}
	}
}

// Yarn 4 also tidies the other manifests in the workspace.
func TestBulkUpdatesInARealWorkspace(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("COREPACK_HOME", cmp.Or(os.Getenv("COREPACK_HOME"), filepath.Join(home, ".cache", "node", "corepack")))
	t.Setenv("HOME", t.TempDir()) // for its settings
	for _, setup := range []string{"npm", "pnpm", "bun", "yarn@1.22.22", "yarn@4.9.2",
		"pnpm catalogMode: strict", "pnpm catalogMode: prefer\ncatalog:\n  other: 1.0.0", "pnpm saveCatalogName: tools"} {
		t.Run(setup, func(t *testing.T) {
			manager, settings, _ := strings.Cut(setup, " ")
			name, version, pinned := strings.Cut(manager, "@")
			pin := ""
			if pinned {
				pin = `"packageManager":"` + manager + `",`
			}
			address := startRegistry(t)
			root := t.TempDir()
			manifests := map[string]string{
				"package.json":            `{` + pin + `"private":true,"name":"mono","workspaces":["packages/*","examples/*","!packages/other"],"devDependencies":{},"dependencies":{"two":"1.0.0","one":"1.0.0"}}`,
				"packages/a/package.json": `{"version":"1.0.0","name":"a","dependencies":{"two":"1.0.0","one":"1.0.0"}}`,
				"packages/b/package.json": `{"name":"b","version":"1.0.0","bin":{"b":"./b.js"},"dependencies":{"two":"1.0.0"},"devDependencies":{"one":"1.0.0"}}`,
			}
			write := func(files map[string]string) {
				for file, contents := range files {
					file = filepath.Join(root, "mono", file)
					if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o700), os.WriteFile(file, []byte(contents), 0o600)); err != nil {
						t.Fatal(err)
					}
				}
			}
			call := func(arg string) string {
				command := exec.CommandContext(t.Context(), name, arg)
				command.Dir = filepath.Join(root, "mono")
				out, err := command.CombinedOutput()
				if err != nil && arg == "install" {
					t.Fatalf("install: %v %s", err, out)
				}
				return strings.TrimSpace(string(out))
			}
			write(manifests)
			write(map[string]string{
				".npmrc":      "registry=" + address + "\naudit=false\nfund=false\n",
				".yarnrc.yml": "npmRegistryServer: " + address + "\nunsafeHttpWhitelist: ['127.0.0.1']\nnodeLinker: node-modules\nenableTelemetry: false\nenableGlobalCache: false\nenableImmutableInstalls: false\n",
			})
			switch name {
			case "yarn":
				write(map[string]string{"yarn.lock": ""})
			case "pnpm":
				write(map[string]string{"pnpm-workspace.yaml": "packages: ['packages/*','examples/*','!packages/other']\n" + settings + "\n"})
			}
			if _, err := exec.LookPath(name); err != nil {
				t.Skip(name + " is not installed")
			}
			if got := call("--version"); pinned && got != version {
				t.Skipf("%s isn't available: %s", manager, got)
			}
			call("install")
			write(manifests)
			s := NewService(root)
			s.reg = registry.New(registry.WithBaseURL(address), registry.WithoutCache(), registry.WithNPMConfigFromRoot(root))
			s.adv = advisory.New(advisory.WithBaseURL(address), advisory.WithoutCache())
			if _, err := s.Load(t.Context(), nil, nil); err != nil {
				t.Fatal(err)
			}
			req := ProjectUpdateRequest{Projects: []string{"mono/packages/a", "mono/packages/b"}, Strategy: StrategyLatest}
			plan, err := s.DryRunProjectUpdateAll(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			req.PlanID = plan.PlanID
			run, err := s.RunProjectUpdateAll(t.Context(), req, nil)
			if err != nil || plan.Count != 4 {
				t.Fatalf("%d planned, %v", plan.Count, err)
			}
			for _, target := range run.Projects {
				// With a version that is already in the catalog, pnpm 10 leaves the lockfile as it was.
				kept := settings != "" && strings.HasPrefix(target.Error, " Requested ") && strings.Contains(target.Error, "but 1.0.0 is installed")
				if !target.Success && !kept {
					t.Errorf("%s in %s: %s", target.Package, target.Path, target.Error)
				}
			}
			if settings != "" {
				if contents, err := os.ReadFile(filepath.Join(root, "mono", "pnpm-workspace.yaml")); err != nil || !strings.Contains(string(contents), "one: ") {
					t.Skipf("pnpm %s has no such setting: %v", call("--version"), err)
				}
			}
		})
	}
}

func TestAPnpmRefreshStaysOutOfOtherProjects(t *testing.T) {
	if _, err := exec.LookPath("pnpm"); err != nil {
		t.Skip("pnpm is not installed")
	}
	address := startRegistry(t)
	for name, workspace := range map[string]string{"alone": "", "workspace": "packages: ['packages/*']\n"} {
		t.Run(name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			for file, contents := range map[string]string{
				"package.json":               `{"name":"app","dependencies":{"one":"^1.0.0"}}`,
				"packages/ui/package.json":   `{"name":"ui","dependencies":{"one":"^1.0.0"}}`,
				"examples/demo/package.json": `{"name":"demo","dependencies":{"two":"1.0.0"}}`,
				"examples/demo/.npmrc":       "registry=" + address + "\n",
				".npmrc":                     "registry=" + address + "\n",
				"pnpm-workspace.yaml":        workspace,
			} {
				if contents == "" {
					continue
				}
				file = filepath.Join(root, file)
				if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(contents), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			command, err := refreshCommand(t.Context(), "pnpm", "one", root)
			if err != nil {
				t.Fatal(err)
			}
			run := exec.CommandContext(t.Context(), command.Name, command.Args...)
			run.Dir = root
			if out, err := run.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v %s", command, err, out)
			}
			lock, err := os.ReadFile(filepath.Join(root, "pnpm-lock.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(string(lock), "packages/ui"); got != (name == "workspace") {
				t.Errorf("%s: packages/ui in the lockfile: %v", command, got)
			}
			if left, _ := os.ReadDir(filepath.Join(root, "examples", "demo")); len(left) != 2 || strings.Contains(string(lock), "examples/demo") {
				t.Errorf("%s changed examples/demo: %v %s", command, left, lock)
			}
		})
	}
}
