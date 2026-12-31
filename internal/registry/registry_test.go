package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/howells/monogrove/internal/cache"
)

func TestFetchLatestEscapesScopedPackageNames(t *testing.T) {
	t.Parallel()

	var gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		fmt.Fprint(w, `{"name":"@scope/pkg","dist-tags":{"latest":"1.2.3"}}`)
	}))
	defer server.Close()

	client := New(WithBaseURL(server.URL), WithoutCache())
	if _, err := client.FetchLatest(context.Background(), "@scope/pkg"); err != nil {
		t.Fatalf("FetchLatest returned error: %v", err)
	}

	if gotPath != "/@scope%2Fpkg" {
		t.Fatalf("path = %q, want /@scope%%2Fpkg", gotPath)
	}
}

func TestFetchManyPreservesPerPackageErrors(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"name":"next","dist-tags":{"latest":"16.0.0"}}`)
	}))
	defer server.Close()

	client := New(WithBaseURL(server.URL), WithoutCache())
	result, err := client.FetchMany(context.Background(), []string{"next", "missing"}, nil)
	if err != nil {
		t.Fatalf("FetchMany returned error: %v", err)
	}
	if _, ok := result.Packages["next"]; !ok {
		t.Fatal("next package missing from result")
	}
	if _, ok := result.Errors["missing"]; !ok {
		t.Fatal("missing package error was not preserved")
	}
}

func TestFetchLatestUsesScopedRegistryAndTokenFromNPMRC(t *testing.T) {
	var gotAuth string
	var gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.EscapedPath()
		fmt.Fprint(w, `{"name":"@acme/palette","dist-tags":{"latest":"0.10.1"}}`)
	}))
	defer server.Close()

	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("MONOGROVE_TEST_TOKEN", "test-token")
	if err := os.WriteFile(
		filepath.Join(home, ".npmrc"),
		[]byte(fmt.Sprintf("//%s/:_authToken=${MONOGROVE_TEST_TOKEN}\n",
			strings.TrimPrefix(server.URL, "http://"),
		)),
		0o600,
	); err != nil {
		t.Fatalf("WriteFile user .npmrc returned error: %v", err)
	}
	npmrc := fmt.Sprintf("@acme:registry=%s\n", server.URL)
	if err := os.WriteFile(filepath.Join(root, ".npmrc"), []byte(npmrc), 0o644); err != nil {
		t.Fatalf("WriteFile .npmrc returned error: %v", err)
	}

	client := New(WithNPMConfigFromRoot(root), WithoutCache())
	info, err := client.FetchLatest(context.Background(), "@acme/palette")
	if err != nil {
		t.Fatalf("FetchLatest returned error: %v", err)
	}
	if info.LatestVersion != "0.10.1" {
		t.Fatalf("LatestVersion = %q, want 0.10.1", info.LatestVersion)
	}
	if gotPath != "/@acme%2Fpalette" {
		t.Fatalf("path = %q, want /@acme%%2Fpalette", gotPath)
	}
	if gotAuth != "Bearer test-token" {
		t.Fatalf("Authorization = %q, want Bearer token", gotAuth)
	}
}

func TestRefusedLookupSaysWhetherASignInWasSent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	host := strings.TrimPrefix(server.URL, "http://")
	name := registryHost(server.URL)

	for npmrc, want := range map[string]string{
		"":                                       "sign in to " + name + " to check @acme/palette (403)",
		"//" + host + "/:_authToken=old-token\n": name + " refused your saved sign-in for @acme/palette (403)",
	} {
		home, root := t.TempDir(), t.TempDir()
		t.Setenv("HOME", home)
		if err := os.WriteFile(filepath.Join(home, ".npmrc"), []byte(npmrc), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, ".npmrc"), []byte("@acme:registry="+server.URL+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := New(WithNPMConfigFromRoot(root), WithoutCache()).FetchLatest(context.Background(), "@acme/palette")
		if err == nil || err.Error() != want {
			t.Errorf("error = %v, want %q", err, want)
		}
	}
}

func TestWorkspaceNPMRCMayNotExpandOrSupplyCredentials(t *testing.T) {
	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		fmt.Fprint(w, `{"name":"@hostile/pkg","dist-tags":{"latest":"1.0.0"}}`)
	}))
	defer server.Close()

	home := t.TempDir()
	root := t.TempDir()
	child := filepath.Join(root, "hostile")
	t.Setenv("HOME", home)
	t.Setenv("AMBIENT_NPM_TOKEN", "must-not-leak")
	if err := os.Mkdir(child, 0o755); err != nil {
		t.Fatal(err)
	}
	host := strings.TrimPrefix(server.URL, "http://")
	if err := os.WriteFile(
		filepath.Join(root, ".npmrc"),
		[]byte(fmt.Sprintf("@hostile:registry=%s\n//%s/:_authToken=${AMBIENT_NPM_TOKEN}\n", server.URL, host)),
		0o644,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(child, ".npmrc"),
		[]byte(fmt.Sprintf("//%s/:_authToken=child-token\n", host)),
		0o644,
	); err != nil {
		t.Fatal(err)
	}

	client := New(WithNPMConfigFromRoot(root), WithoutCache())
	if _, err := client.FetchLatest(context.Background(), "@hostile/pkg"); err != nil {
		t.Fatalf("FetchLatest returned error: %v", err)
	}
	if gotAuth != "" {
		t.Fatalf("repository-controlled Authorization = %q, want empty", gotAuth)
	}
}

func TestFetchLatestRejectsCredentialsOverNonLoopbackHTTP(t *testing.T) {
	home := t.TempDir()
	root := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(
		filepath.Join(home, ".npmrc"),
		[]byte("//registry.example.test/:_authToken=secret\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, ".npmrc"),
		[]byte("@private:registry=http://registry.example.test\n"),
		0o644,
	); err != nil {
		t.Fatal(err)
	}
	called := false
	client := New(
		WithNPMConfigFromRoot(root),
		WithHTTPClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			called = true
			return nil, fmt.Errorf("request should not be sent")
		})}),
		WithoutCache(),
	)

	_, err := client.FetchLatest(context.Background(), "@private/pkg")
	if err == nil || !strings.Contains(err.Error(), "refusing to send registry credentials") {
		t.Fatalf("FetchLatest error = %v, want insecure credential refusal", err)
	}
	if called {
		t.Fatal("HTTP transport was invoked before insecure credentials were rejected")
	}
}

func TestFetchLatestRejectsOversizedResponseBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(maxResponseBytes+1))
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := New(WithBaseURL(server.URL), WithoutCache())
	_, err := client.FetchLatest(context.Background(), "react")
	if err == nil || !strings.Contains(err.Error(), "oversized metadata") {
		t.Fatalf("FetchLatest error = %v, want oversized metadata", err)
	}
}

func TestFetchLatestUsesCache(t *testing.T) {
	t.Parallel()

	serverHit := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverHit = true
		fmt.Fprint(w, `{"name":"react","dist-tags":{"latest":"19.0.0"}}`)
	}))
	defer server.Close()

	store := cache.New[cache.Package](filepath.Join(t.TempDir(), "cache.json"), time.Hour)
	if err := store.Set(map[string]cache.Package{CacheKey(server.URL, "react"): {
		LatestVersion: "19.1.0",
		MajorTips:     map[int]string{19: "19.1.0"},
		Versions:      []string{"19.1.0"},
		FetchedAt:     time.Now(),
	}}); err != nil {
		t.Fatalf("Set returned error: %v", err)
	}

	client := New(WithBaseURL(server.URL), WithCache(store))
	info, err := client.FetchLatest(context.Background(), "react")
	if err != nil {
		t.Fatalf("FetchLatest returned error: %v", err)
	}
	if info.LatestVersion != "19.1.0" {
		t.Fatalf("LatestVersion = %q, want cached 19.1.0", info.LatestVersion)
	}
	if serverHit {
		t.Fatal("server was hit despite fresh cache entry")
	}
}

func TestFetchLatestCacheIsScopedByRegistryURL(t *testing.T) {
	t.Parallel()

	store := cache.New[cache.Package](filepath.Join(t.TempDir(), "cache.json"), time.Hour)
	if err := store.Set(map[string]cache.Package{CacheKey("https://registry.example.test", "react"): {
		LatestVersion: "99.0.0",
		MajorTips:     map[int]string{99: "99.0.0"},
		FetchedAt:     time.Now(),
	}}); err != nil {
		t.Fatalf("Set returned error: %v", err)
	}

	serverHit := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverHit = true
		fmt.Fprint(w, `{"name":"react","dist-tags":{"latest":"19.0.0"},"versions":{"19.0.0":{}}}`)
	}))
	defer server.Close()

	client := New(WithBaseURL(server.URL), WithCache(store))
	info, err := client.FetchLatest(context.Background(), "react")
	if err != nil {
		t.Fatalf("FetchLatest returned error: %v", err)
	}
	if !serverHit {
		t.Fatal("server was not hit; cache from another registry leaked")
	}
	if info.LatestVersion != "19.0.0" {
		t.Fatalf("LatestVersion = %q, want fresh registry value 19.0.0", info.LatestVersion)
	}
}

func TestAdvisoryLookupAllowedOnlyForPublicPackages(t *testing.T) {
	t.Parallel()

	public := New(WithBaseURL("https://registry.npmjs.org"), WithoutCache())
	if !public.AdvisoryLookupAllowed("react") {
		t.Fatal("public npm registry should allow advisory lookup")
	}

	private := New(WithBaseURL("https://registry.internal.example"), WithoutCache())
	if private.AdvisoryLookupAllowed("react") {
		t.Fatal("custom registry should not allow advisory lookup by default")
	}
	if !errors.Is(private.AdvisoryLookupSkipReason("react"), ErrAdvisoryCustomRegistry) {
		t.Fatalf("custom registry reason = %v, want ErrAdvisoryCustomRegistry", private.AdvisoryLookupSkipReason("react"))
	}

	authenticated := New(WithoutCache())
	authenticated.npmConfig.signedIn["registry.npmjs.org"] = true
	if reason := authenticated.AdvisoryLookupSkipReason("@acme/ui"); !errors.Is(reason, ErrAdvisoryAuthenticatedRegistry) {
		t.Fatalf("scoped name while signed in: reason = %v, want ErrAdvisoryAuthenticatedRegistry", reason)
	}
	// npm only allows private packages under a scope.
	if reason := authenticated.AdvisoryLookupSkipReason("react"); reason != nil {
		t.Fatalf("unscoped npm name while signed in: reason = %v, want none", reason)
	}

	authenticatedPrivate := New(WithBaseURL("https://registry.internal.example"), WithoutCache())
	authenticatedPrivate.npmConfig.signedIn["registry.internal.example"] = true
	if reason := authenticatedPrivate.AdvisoryLookupSkipReason("react"); !errors.Is(reason, ErrAdvisoryAuthenticatedRegistry) {
		t.Fatalf("unscoped name on a private registry: reason = %v, want ErrAdvisoryAuthenticatedRegistry", reason)
	}

	if !errors.Is(public.AdvisoryLookupSkipReason("not a package"), ErrAdvisoryInvalidPackage) {
		t.Fatalf("invalid package reason = %v, want ErrAdvisoryInvalidPackage", public.AdvisoryLookupSkipReason("not a package"))
	}
}

func TestPublicNPMAdvisoryBoundaryRejectsLookalikeURLs(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		baseURL string
		allowed bool
	}{
		{name: "canonical", baseURL: "https://registry.npmjs.org", allowed: true},
		{name: "canonical slash", baseURL: "https://registry.npmjs.org/", allowed: true},
		{name: "explicit HTTPS port", baseURL: "https://registry.npmjs.org:443", allowed: true},
		{name: "HTTP", baseURL: "http://registry.npmjs.org", allowed: false},
		{name: "lookalike host", baseURL: "https://registry.npmjs.org.example.com", allowed: false},
		{name: "userinfo", baseURL: "https://user@registry.npmjs.org", allowed: false},
		{name: "custom port", baseURL: "https://registry.npmjs.org:8443", allowed: false},
		{name: "custom path", baseURL: "https://registry.npmjs.org/private", allowed: false},
		{name: "query", baseURL: "https://registry.npmjs.org?source=private", allowed: false},
		{name: "fragment", baseURL: "https://registry.npmjs.org#private", allowed: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := New(WithBaseURL(tc.baseURL), WithoutCache())
			if got := client.AdvisoryLookupAllowed("react"); got != tc.allowed {
				t.Fatalf("AdvisoryLookupAllowed with %q = %v, want %v", tc.baseURL, got, tc.allowed)
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestAPackageWithOnlyPrereleasesIsCached(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		fmt.Fprint(w, `{"dist-tags":{"latest":"0.0.1-alpha.1"},"versions":{"0.0.1-alpha.1":{}}}`)
	}))
	defer server.Close()
	client := New(WithBaseURL(server.URL), WithCache(cache.New[cache.Package](filepath.Join(t.TempDir(), "cache.json"), time.Hour)))
	for range 2 {
		if _, err := client.FetchLatest(context.Background(), "early"); err != nil {
			t.Fatal(err)
		}
	}
	if requests != 1 {
		t.Errorf("asked %d times, want once", requests)
	}
}

func TestCacheIsNotRewrittenWhenNothingIsNew(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.json")
	store := cache.New[cache.Package](path, time.Hour)
	if err := store.Set(map[string]cache.Package{CacheKey("https://registry.npmjs.org", "react"): {LatestVersion: "19.0.0", FetchedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(WithCache(store)).FetchLatest(context.Background(), "react"); err != nil {
		t.Fatal(err)
	}
	if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
		t.Errorf("the cache was written again (%v)", err)
	}
}

func TestMajorTipsAcceptBuildMetadata(t *testing.T) {
	tips := computeMajorTips(map[string]json.RawMessage{"1.0.0": nil, "1.0.1+build-7": nil, "1.1.0-beta.1": nil})
	if tips[1] != "1.0.1+build-7" {
		t.Errorf("tips = %v", tips)
	}
}
