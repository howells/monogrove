package registry

import "testing"

func TestPublicAdvisoryPermissionIsScopedAndRevocable(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	c := New(WithoutCache())
	c.npmConfig.authTokens["registry.npmjs.org"] = "test-token"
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
