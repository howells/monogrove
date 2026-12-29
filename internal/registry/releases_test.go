package registry

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/howells/monogrove/internal/cache"
)

// releaseClient answers npm with a GitHub repository, and GitHub with answer.
func releaseClient(t *testing.T, answer func(*http.Request) *http.Response) (*Client, *int) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	requests := 0
	client := New(WithoutCache(), WithHTTPClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.github.com" {
			return textResponse(r, `{"repository":"https://github.com/acme/lib"}`), nil
		}
		requests++
		return answer(r), nil
	})}))
	client.releases = cache.New[Release](filepath.Join(t.TempDir(), "releases.json"), time.Hour)
	return client, &requests
}

func textResponse(r *http.Request, body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}
}

func TestReleaseNotesFollowARenamedRepository(t *testing.T) {
	client, _ := releaseClient(t, func(r *http.Request) *http.Response {
		if strings.HasPrefix(r.URL.Path, "/repos/") {
			moved := textResponse(r, "")
			moved.StatusCode = http.StatusMovedPermanently
			moved.Header.Set("Location", "https://api.github.com/repositories/1/releases")
			return moved
		}
		return textResponse(r, `[{"tag_name":"v2.0.0","html_url":"https://github.com/acme/lib/releases/tag/v2.0.0","body":"Faster"}]`)
	})
	if release := client.ReleaseEvidence(context.Background(), "lib", "2.0.0"); release.Excerpt != "Faster" {
		t.Errorf("release = %+v", release)
	}
}

func TestGitHubIsAskedOnceAboutAPackageWithoutNotes(t *testing.T) {
	client, requests := releaseClient(t, func(r *http.Request) *http.Response { return textResponse(r, `[]`) })
	for range 3 {
		if release := client.ReleaseEvidence(context.Background(), "lib", "2.0.0"); release.Check.Status != "unavailable" || release.Check.Reason == "" {
			t.Errorf("release = %+v", release)
		}
	}
	if *requests != 1 {
		t.Errorf("GitHub was asked %d times", *requests)
	}
}
