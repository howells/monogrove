package registry

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/howells/monogrove/internal/cache"
	"github.com/howells/monogrove/internal/scanner"
)

// realTempDir has no symlinks in its path, like the folders the scanner reports.
func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeSettings(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, contents := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// Each of these is a way to say that @acme/ui may be private.
func TestNamesThatMayBePrivateAreKeptBack(t *testing.T) {
	for name, tc := range map[string]struct {
		manager       scanner.PackageManager
		home, project map[string]string
	}{
		"token that isn't set": {home: map[string]string{".npmrc": "//registry.npmjs.org/:_authToken=${MONOGROVE_TEST_UNSET}\n"}},
		"host in capitals":     {home: map[string]string{".npmrc": "//REGISTRY.npmjs.org/:_authToken=secret\n"}},
		"default port":         {home: map[string]string{".npmrc": "//registry.npmjs.org:443/:_authToken=secret\n"}},
		"basic sign-in":        {home: map[string]string{".npmrc": "//registry.npmjs.org/:_auth=c2VjcmV0\n"}},
		"password":             {home: map[string]string{".npmrc": "//registry.npmjs.org/:_password=c2VjcmV0\n"}},
		"token for any host":   {home: map[string]string{".npmrc": "_authToken=secret\n"}},
		"registry not set":     {home: map[string]string{".npmrc": "registry=${MONOGROVE_TEST_UNSET}\n"}},
		"project's own token":  {project: map[string]string{"group/web/.npmrc": "//registry.npmjs.org/:_authToken=${NPM_TOKEN}\n"}},
		"folder of projects":   {project: map[string]string{"group/.npmrc": "@acme:registry=https://npm.acme.test\n"}},
		"pnpm workspace":       {manager: scanner.PNPM, project: map[string]string{"group/web/pnpm-workspace.yaml": "registries:\n  '@acme': https://npm.acme.test\n"}},
		"user's Yarn settings": {manager: scanner.Yarn, home: map[string]string{".yarnrc.yml": "npmScopes:\n  acme:\n    npmRegistryServer: https://npm.acme.test\n"}},
		"Yarn scope token":     {manager: scanner.Yarn, home: map[string]string{".yarnrc.yml": "npmScopes:\n  acme:\n    npmAuthToken: secret\n"}},
		"Yarn registry token":  {manager: scanner.Yarn, home: map[string]string{".yarnrc.yml": "npmRegistries:\n  //registry.npmjs.org:\n    npmAuthToken: secret\n"}},
		"Yarn's own address":   {manager: scanner.Yarn, home: map[string]string{".yarnrc.yml": "npmRegistries:\n  //registry.yarnpkg.com:\n    npmAuthToken: secret\n"}},
		"user's Bun settings":  {manager: scanner.Bun, home: map[string]string{".bunfig.toml": "[install.scopes]\nacme = \"https://npm.acme.test\"\n"}},
		"Bun token":            {manager: scanner.Bun, home: map[string]string{".bunfig.toml": "[install.scopes]\nacme = { token = \"secret\" }\n"}},
		"folder with Yarn":     {project: map[string]string{"group/.yarnrc.yml": "npmScopes:\n  acme:\n    npmRegistryServer: https://npm.acme.test\n"}, manager: scanner.Yarn},
		"empty npm scope":      {project: map[string]string{"group/web/.npmrc": "@acme:registry=\n"}},
		"empty Yarn scope":     {manager: scanner.Yarn, project: map[string]string{"group/web/.yarnrc.yml": "npmScopes:\n  acme:\n    npmRegistryServer:\n"}},
		"Bun scope by number":  {manager: scanner.Bun, project: map[string]string{"group/web/bunfig.toml": "[install.scopes]\nacme = 123\n"}},
		"damaged settings":     {manager: scanner.Bun, home: map[string]string{".bunfig.toml": "[install\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			home, root := t.TempDir(), realTempDir(t)
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			writeSettings(t, home, tc.home)
			writeSettings(t, root, tc.project)
			client := New(WithNPMConfigFromRoot(root), WithoutCache())
			client.UseProjects([]scanner.Project{{
				Path:           filepath.Join(root, "group", "web"),
				PackageManager: tc.manager,
				Dependencies:   []scanner.Dependency{{Name: "@acme/ui"}},
			}}, nil)
			if client.AdvisoryLookupSkipReason("@acme/ui") == nil {
				t.Error("@acme/ui would be sent to the advisory service")
			}
		})
	}
}

func TestSigningInCountsFromTheNextScan(t *testing.T) {
	home, root := t.TempDir(), realTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	projects := []scanner.Project{{Path: root, Dependencies: []scanner.Dependency{{Name: "@acme/ui"}}}}
	client := New(WithNPMConfigFromRoot(root), WithoutCache())
	client.UseProjects(projects, nil)
	if !client.AdvisoryLookupAllowed("@acme/ui") {
		t.Fatal("a public name was kept back")
	}
	writeSettings(t, home, map[string]string{".npmrc": "//registry.npmjs.org/:_authToken=secret\n"})
	client.UseProjects(projects, nil)
	if client.AdvisoryLookupAllowed("@acme/ui") {
		t.Error("the new sign-in was missed")
	}
}

func TestACredentialDoesNotFollowAPathOutOfItsRegistry(t *testing.T) {
	settings := newNPMConfig()
	settings.credentials["npm.acme.test/team"] = "Bearer secret"
	for address, want := range map[string]string{
		"https://npm.acme.test/team/below":      "Bearer secret",
		"https://npm.acme.test/team/../other":   "",
		"https://npm.acme.test/team/%2e%2e/oth": "",
	} {
		if got := settings.authorizationFor(address); got != want {
			t.Errorf("%s is sent %q, want %q", address, got, want)
		}
	}
}

func TestProjectsCanDisagreeAboutWhereAPackageComesFrom(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	writeSettings(t, root, map[string]string{"private/.npmrc": "@acme:registry=https://npm.acme.test\n"})
	project := func(name string) scanner.Project {
		return scanner.Project{Path: filepath.Join(root, name), Dependencies: []scanner.Dependency{{Name: "@acme/ui"}}}
	}
	projects := []scanner.Project{project("public"), project("private")}
	client := New(WithoutCache())

	client.UseProjects(projects, nil)
	if client.AdvisoryLookupAllowed("@acme/ui") {
		t.Error("a project with no lockfile or settings made the name public")
	}
	client.UseProjects(projects, []scanner.ResolvedNode{{ProjectPath: projects[0].Path, Name: "@acme/ui"}})
	if !client.AdvisoryLookupAllowed("@acme/ui") {
		t.Error("the name is kept back although a project installed it from npm")
	}
}

// One of your own packages, installed from npm in one project and named without a
// lockfile in another: npm can say its newest version, but OSV isn't asked.
func TestAnInstalledPackageIsLookedUpWhereItCameFrom(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := realTempDir(t)
	writeSettings(t, root, map[string]string{".npmrc": "//registry.npmjs.org/:_authToken=secret\n"})
	projects := []scanner.Project{
		{Path: filepath.Join(root, "installed"), Dependencies: []scanner.Dependency{{Name: "@acme/schema"}}},
		{Path: filepath.Join(root, "listed"), Dependencies: []scanner.Dependency{{Name: "@acme/schema", Doubt: "no lockfile"}, {Name: "@acme/secret", Doubt: "no lockfile"}}},
	}
	var asked []string
	client := New(WithNPMConfigFromRoot(root), WithoutCache(), WithHTTPClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.Host+r.URL.Path)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"dist-tags":{"latest":"2.0.0"},"versions":{"2.0.0":{}}}`)), Request: r}, nil
	})}))
	client.UseProjects(projects, []scanner.ResolvedNode{{ProjectPath: projects[0].Path, Name: "@acme/schema"}})

	info, err := client.FetchLatest(context.Background(), "@acme/schema")
	if err != nil || info.LatestVersion != "2.0.0" {
		t.Errorf("info = %+v, error = %v", info, err)
	}
	if client.AdvisoryLookupAllowed("@acme/schema") {
		t.Error("OSV may be asked about a package from an account you're signed in to")
	}
	if _, err := client.FetchLatest(context.Background(), "@acme/secret"); err == nil || len(asked) != 1 {
		t.Errorf("a package no lockfile shows was looked up: error = %v, asked = %v", err, asked)
	}
}

func TestCredentialsStayWithTheirRegistry(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for name, location := range map[string]string{
		"without encryption": "http://npm.acme.test/moved",
		"to a subdomain":     "https://files.npm.acme.test/moved",
		"to another port":    "https://npm.acme.test:8443/moved",
		"to another team":    "https://npm.acme.test/moved",
	} {
		t.Run(name, func(t *testing.T) {
			client := New(WithBaseURL("https://npm.acme.test/team"), WithoutCache(), WithHTTPClient(&http.Client{
				Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					authorization := r.Header.Get("Authorization")
					if r.URL.Path != "/moved" {
						if authorization != "Bearer secret" {
							t.Errorf("the registry itself was sent %q", authorization)
						}
						return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {location}}, Body: http.NoBody, Request: r}, nil
					}
					if authorization != "" || r.Referer() != "" {
						t.Errorf("%s was sent %q and came from %q", location, authorization, r.Referer())
					}
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"dist-tags":{"latest":"1.0.0"}}`)), Request: r}, nil
				}),
			}))
			client.npmConfig.credentials["npm.acme.test/team"] = "Bearer secret"
			if _, err := client.FetchLatest(context.Background(), "@acme/ui"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAPasswordInTheAddressIsProtected(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sent := false
	transport := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		sent = true
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"dist-tags":{"latest":"1.0.0"}}`)), Request: r}, nil
	})}
	path := filepath.Join(t.TempDir(), "cache.json")
	store := cache.New[cache.Package](path, time.Hour)

	insecure := New(WithBaseURL("http://me:secret@npm.acme.test"), WithCache(store), WithHTTPClient(transport))
	if _, err := insecure.FetchLatest(context.Background(), "ui"); err == nil || sent || strings.Contains(err.Error(), "secret") {
		t.Errorf("without encryption: error = %v, sent = %v", err, sent)
	}
	secure := New(WithBaseURL("https://me:secret@npm.acme.test"), WithCache(store), WithHTTPClient(transport))
	if _, err := secure.FetchLatest(context.Background(), "ui"); err != nil {
		t.Fatal(err)
	}
	if contents, err := os.ReadFile(path); err != nil || strings.Contains(string(contents), "secret") {
		t.Errorf("cache = %s, %v", contents, err)
	}
}

func TestExpandingAVariableHappensOnce(t *testing.T) {
	t.Setenv("MONOGROVE_TEST_LOOP", "${MONOGROVE_TEST_LOOP}")
	if got := expandNPMRCValue("a${MONOGROVE_TEST_LOOP}b"); got != "a${MONOGROVE_TEST_LOOP}b" {
		t.Errorf("got %q", got)
	}
}

// Each project asks for @acme/ui, which is on npm.acme.test.
func TestPrivatePackagesAreOnlyAskedForWhereTheyLive(t *testing.T) {
	const settings = "@acme:registry=https://npm.acme.test\n"
	for name, tc := range map[string]struct {
		files      map[string]string
		linked     bool
		unreadable bool
	}{
		"pnpm project not installed yet": {files: map[string]string{"web/pnpm-workspace.yaml": "registries:\n  '@acme': https://npm.acme.test\n"}},
		"scanned through a symlink":      {files: map[string]string{".npmrc": settings}, linked: true},
		"files kept on another server": {files: map[string]string{"web/.npmrc": settings, "web/pnpm-lock.yaml": `lockfileVersion: '9.0'
importers:
  .:
    dependencies:
      '@acme/ui':
        specifier: ^1.0.0
        version: 1.0.0
packages:
  '@acme/ui@1.0.0':
    resolution: {tarball: https://files.test/33.tgz}
snapshots:
  '@acme/ui@1.0.0': {}
`}},
		"npm lockfile with an unusual address": {files: map[string]string{"web/package-lock.json": `{"lockfileVersion":3,"packages":{
			"":{"dependencies":{"@acme/ui":"^1.0.0"}},
			"node_modules/@acme/ui":{"version":"1.0.0","resolved":"https://npm.acme.test/files/ui.tgz"}}}`}},
		"Yarn 1 lockfile with an unusual address": {files: map[string]string{"web/yarn.lock": "# yarn lockfile v1\n\n\"@acme/ui@^1.0.0\":\n  version \"1.0.0\"\n  resolved \"https://npm.acme.test/files/ui.tgz\"\n"}},
		"npm's address with its port": {files: map[string]string{
			"web/.npmrc": "registry=https://registry.npmjs.org:443\n",
			"web/package-lock.json": `{"lockfileVersion":3,"packages":{
				"":{"dependencies":{"@acme/ui":"^1.0.0"}},
				"node_modules/@acme/ui":{"version":"1.0.0","resolved":"https://npm.acme.test/@acme/ui/-/ui.tgz"}}}`,
		}},
		"lockfile older than package.json": {files: map[string]string{"web/package-lock.json": `{"lockfileVersion":3,"packages":{
			"":{},
			"node_modules/@acme/ui":{"version":"1.0.0","resolved":"https://npm.acme.test/@acme/ui/-/ui.tgz"}}}`}},
		"Yarn settings in the folder above": {files: map[string]string{".yarnrc.yml": "npmScopes:\n  acme:\n    npmRegistryServer: https://npm.acme.test\n"}},
		"settings that can't be read":       {files: map[string]string{"web/.npmrc/folder": ""}, unreadable: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			root := t.TempDir()
			writeSettings(t, root, map[string]string{"web/package.json": `{"dependencies":{"@acme/ui":"^1.0.0"}}`})
			writeSettings(t, root, tc.files)
			if tc.linked {
				link := filepath.Join(t.TempDir(), "sites")
				if err := os.Symlink(root, link); err != nil {
					t.Fatal(err)
				}
				root = link
			}
			scan, err := scanner.New(root).Scan()
			if err != nil {
				t.Fatal(err)
			}
			asked := []string{}
			client := New(WithNPMConfigFromRoot(root), WithoutCache(), WithHTTPClient(&http.Client{
				Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					asked = append(asked, r.URL.Host)
					return textResponse(r, `{"dist-tags":{"latest":"1.0.0"}}`), nil
				}),
			}))
			client.UseProjects(scan.Projects, scanner.ResolvedGraph(scan.Projects).Nodes)
			if client.AdvisoryLookupAllowed("@acme/ui") {
				t.Error("@acme/ui would be sent to the advisory service")
			}
			_, err = client.FetchLatest(context.Background(), "@acme/ui")
			if tc.unreadable {
				if err == nil || len(asked) != 0 {
					t.Errorf("asked %v, error %v", asked, err)
				}
			} else if err != nil || !slices.Equal(asked, []string{"npm.acme.test"}) {
				t.Errorf("asked %v, error %v", asked, err)
			}
		})
	}
}

// The scanned folder can be one package of a workspace, whose settings apply to it.
func TestSettingsAboveTheScannedFolderCount(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	outer := realTempDir(t)
	writeSettings(t, outer, map[string]string{".npmrc": "@acme:registry=https://npm.acme.test\n"})
	root := filepath.Join(outer, "packages", "web")
	client := New(WithNPMConfigFromRoot(root), WithoutCache())
	client.UseProjects([]scanner.Project{{Path: root, Dependencies: []scanner.Dependency{{Name: "@acme/ui"}, {Name: "@types/node"}}}}, nil)
	if client.AdvisoryLookupSkipReason("@acme/ui") == nil {
		t.Error("@acme/ui would be looked up")
	}
	if err := client.AdvisoryLookupSkipReason("@types/node"); err != nil {
		t.Errorf("@types/node: %v", err)
	}
}
