//go:build darwin || linux

package updater

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRunUpdateCancellationTerminatesProcessGroup(t *testing.T) {
	dir := t.TempDir()
	childPIDFile := filepath.Join(dir, "child.pid")
	script := filepath.Join(dir, "package-manager")
	content := "#!/bin/sh\n" +
		"( trap '' TERM; while :; do sleep 1; done ) &\n" +
		"echo $! > \"" + childPIDFile + "\"\n" +
		"while :; do sleep 1; done\n"
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	resultCh := make(chan *UpdateResult, 1)
	go func() {
		resultCh <- RunUpdate(ctx, dir, Command{Name: script})
	}()

	waitForUpdaterFile(t, childPIDFile)
	pidBytes, err := os.ReadFile(childPIDFile)
	if err != nil {
		t.Fatal(err)
	}
	childPID, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	if err != nil {
		t.Fatal(err)
	}

	cancel()
	select {
	case result := <-resultCh:
		if result.Success {
			t.Fatal("cancelled process unexpectedly succeeded")
		}
		if !strings.Contains(result.Error, context.Canceled.Error()) {
			t.Fatalf("Error = %q, want cancellation", result.Error)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunUpdate did not return after cancellation")
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		err := syscall.Kill(childPID, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("grandchild process %d remained alive after cancellation", childPID)
}

func waitForUpdaterFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", path)
}
