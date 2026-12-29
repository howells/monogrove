package registry

import (
	"path/filepath"
	"testing"

	"github.com/howells/monogrove/internal/scanner"
)

func TestPublicAdvisoryPermissionIsScopedAndRevocable(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	c := New(WithoutCache())
	c.npmConfig.signedIn["registry.npmjs.org"] = true
	if c.AdvisoryLookupSkipReason("@acme/ui") == nil {
		t.Fatal("authenticated package was disclosed")
	}
	if err := c.SetAdvisoryPermission("@acme/ui", true); err != nil {
		t.Fatal(err)
	}
	if c.AdvisoryLookupSkipReason("@acme/ui") != nil {
		t.Fatal("explicit permission ignored")
	}
	if c.AdvisoryLookupSkipReason("@acme/private") == nil {
		t.Fatal("permission spilled across names")
	}
	c.baseURL = "https://registry.example.test"
	if c.AdvisoryLookupSkipReason("@acme/ui") == nil {
		t.Fatal("permission spilled across registries")
	}
	c.baseURL = "https://registry.npmjs.org"
	if err := c.SetAdvisoryPermission("@acme/ui", false); err != nil {
		t.Fatal(err)
	}
	if c.AdvisoryLookupSkipReason("@acme/ui") == nil {
		t.Fatal("revocation ignored")
	}
}

func TestRevokingReachesEveryRegistryAndEveryProcess(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := realTempDir(t)
	writeSettings(t, root, map[string]string{"web/.npmrc": "@acme:registry=https://npm.acme.test\n"})
	projects := []scanner.Project{{Path: filepath.Join(root, "web"), Dependencies: []scanner.Dependency{{Name: "@acme/ui"}}}}
	app := New(WithNPMConfigFromRoot(root), WithoutCache())
	app.UseProjects(projects, nil)
	if err := app.SetAdvisoryPermission("@acme/ui", true); err != nil || !app.AdvisoryLookupAllowed("@acme/ui") {
		t.Fatalf("not allowed: %v", err)
	}
	// Another process, which hasn't read the projects.
	if err := New(WithNPMConfigFromRoot(root), WithoutCache()).SetAdvisoryPermission("@acme/ui", false); err != nil {
		t.Fatal(err)
	}
	app.UseProjects(projects, nil)
	if app.AdvisoryLookupAllowed("@acme/ui") {
		t.Error("still allowed after being revoked")
	}
}
