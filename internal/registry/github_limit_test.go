package registry

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReleaseLookupsStopWhenGitHubRefuses(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	requests := map[string]int{}
	client := New(WithoutCache(), WithHTTPClient(&http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		requests[r.URL.Host]++
		status, body := http.StatusOK, `{"repository":"https://github.com/acme/lib"}`
		if r.URL.Host == "api.github.com" {
			status, body = http.StatusTooManyRequests, ""
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Retry-After": {"60"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}))
	for i := range 5 {
		release := client.ReleaseEvidence(context.Background(), fmt.Sprintf("lib-%d", i), "2.0.0")
		if release.Check.Status != "unavailable" || release.Check.Reason != githubLimitReason {
			t.Fatalf("release = %+v", release)
		}
	}
	if requests["api.github.com"] != 1 || requests["registry.npmjs.org"] != 1 {
		t.Fatalf("requests = %v", requests)
	}
}
