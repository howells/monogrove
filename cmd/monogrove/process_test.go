package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// runMonogrove runs a command with its output piped, and with nothing of the
// user's own. It returns what the command wrote and the code of its error.
func runMonogrove(t *testing.T, config string, args ...string) (stdout, code, message string) {
	t.Helper()
	home := t.TempDir()
	settings := filepath.Join(home, "config", "monogrove")
	if err := os.MkdirAll(settings, 0o700); err != nil {
		t.Fatal(err)
	}
	if config != "" {
		if err := os.WriteFile(filepath.Join(settings, "config.json"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	command := exec.Command(os.Args[0], args...)
	command.Env = append(os.Environ(), "MONOGROVE_TEST_COMMAND=1", "MONOGROVE_ROOT=", "HOME="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, "config"), "XDG_CACHE_HOME="+filepath.Join(home, "cache"))
	var out, errors strings.Builder
	command.Stdout, command.Stderr = &out, &errors
	if command.Run() == nil {
		return out.String(), "", ""
	}
	var response struct {
		Error struct{ Code, Message string }
	}
	// Warnings are plain lines before the error.
	text := errors.String()
	if err := json.Unmarshal([]byte(text[max(strings.Index(text, "{"), 0):]), &response); err != nil {
		t.Fatalf("%v wrote an error that isn't JSON: %q", args, text)
	}
	return out.String(), response.Error.Code, response.Error.Message
}

func TestADamagedConfigFileOnlyStopsCommandsThatNeedAFolder(t *testing.T) {
	const damaged = "{damaged"
	for _, args := range []string{"help", "version", "schema", "config path", "config set-root " + t.TempDir()} {
		if _, code, message := runMonogrove(t, damaged, strings.Fields(args)...); code != "" {
			t.Errorf("%s: %s", args, message)
		}
	}
	for _, args := range []string{"scan", "config show"} {
		if _, code, _ := runMonogrove(t, damaged, strings.Fields(args)...); code != "failed" {
			t.Errorf("%s: code = %q", args, code)
		}
	}
}

func TestMistakesInACommandAreReportedBeforeAnyWork(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer server.Close()
	root := t.TempDir()
	for name, contents := range map[string]string{
		".npmrc":       "registry=" + server.URL + "\n",
		"package.json": `{"name":"web","dependencies":{"zod":"^3.0.0"}}`,
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for args, want := range map[string]string{
		"scan --root":                      "--root requires a value",
		"scan --root=":                     "--root requires a folder",
		"bogus":                            "unknown command",
		"config bogus":                     "usage: monogrove config",
		"config set-root":                  "usage: monogrove config",
		"config path --bogus":              "usage: monogrove config",
		"review --projects":                "--projects requires a value",
		"review --projects --json":         "--projects requires a value",
		"outdated --fields --json":         "--fields requires a value",
		"prompt zod --strategy newest":     "unknown update strategy",
		"prompt zod --nah":                 "unknown option",
		"defer zod 4.0.0 --yes":            "choose the projects",
		"update zod --projects --dry-run":  "--projects requires a value",
		"update zod --all --dry-run --nah": "unknown update option",
		"update zod --yes=false --plan x":  "unknown update option",
		"scan --json=false":                "unknown option",
		"version --bogus":                  "usage: monogrove version",
	} {
		full := strings.Fields(args)
		if !strings.Contains(args, "--root") {
			full = append([]string{"--root", root}, full...)
		}
		if _, code, message := runMonogrove(t, "", full...); code != "invalid_request" || !strings.Contains(message, want) {
			t.Errorf("%s: %s, %q", args, code, message)
		}
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("%d packages were looked up", n)
	}
}

func TestADryRunSaysWhenItsPackageCouldNotBeLookedUp(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/zod" {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		io.WriteString(w, `{"dist-tags":{"latest":"3.0.0"},"versions":{"3.0.0":{}}}`)
	}))
	defer server.Close()
	root := t.TempDir()
	for name, contents := range map[string]string{
		".npmrc":       "registry=" + server.URL + "\n",
		"package.json": `{"name":"web","dependencies":{"zod":"^3.0.0","other":"^1.0.0"}}`,
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, code, message := runMonogrove(t, "", "--root", root, "update", "other", "--all", "--dry-run"); code != "failed" || !strings.Contains(message, "other could not be looked up") {
		t.Errorf("other: %s, %q", code, message)
	}
	if stdout, code, message := runMonogrove(t, "", "--root", root, "update", "zod", "--all", "--dry-run"); code != "" || !strings.Contains(stdout, `"count": 0`) {
		t.Errorf("zod: %s, %q, %s", code, message, stdout)
	}
}
