package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/howells/monogrove/internal/desktop"
)

// TestMain runs the command itself when a test asks for it with this variable.
func TestMain(m *testing.M) {
	if os.Getenv("MONOGROVE_TEST_COMMAND") != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestInterruptingAnUpdateStopsThePackageManager(t *testing.T) {
	npm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"dist-tags":{"latest":"2.0.0"},"versions":{"1.0.0":{},"2.0.0":{}}}`)
	}))
	defer npm.Close()
	root, bin := t.TempDir(), t.TempDir()
	started := filepath.Join(bin, "started")
	for path, contents := range map[string]string{
		filepath.Join(root, "web", "package.json"): `{"dependencies":{"lib":"^1.0.0"}}`,
		filepath.Join(root, "web", ".npmrc"):       "registry=" + npm.URL + "\n",
		filepath.Join(bin, "npm"):                  "#!/bin/sh\necho $$ > '" + started + ".tmp'\nmv '" + started + ".tmp' '" + started + "'\nexec sleep 20\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("MONOGROVE_TEST_COMMAND", "1")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	update := func(args ...string) *exec.Cmd {
		return exec.Command(os.Args[0], append([]string{"--root", root, "update", "lib", "--all", "--json"}, args...)...)
	}

	output, err := update("--dry-run").Output()
	if err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	var plan desktop.UpdatePlan
	if err := json.Unmarshal(output, &plan); err != nil {
		t.Fatal(err)
	}
	command := update("--yes", "--plan", plan.PlanID)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	var contents []byte
	for deadline := time.Now().Add(10 * time.Second); contents == nil; time.Sleep(10 * time.Millisecond) {
		if contents, _ = os.ReadFile(started); time.Now().After(deadline) {
			command.Process.Kill()
			t.Fatal("npm never started")
		}
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(contents)))
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err == nil {
		t.Error("an interrupted update reported success")
	}
	if syscall.Kill(pid, 0) == nil {
		syscall.Kill(pid, syscall.SIGKILL)
		t.Error("npm was still running after Monogrove had quit")
	}
}
