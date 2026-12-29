//go:build darwin || linux

package desktopprotocol

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/howells/monogrove/internal/updater"
)

func TestServerEOFCancelsAndReapsPackageManagerProcessTree(t *testing.T) {
	dir := t.TempDir()
	childPIDFile := filepath.Join(dir, "grandchild.pid")
	manager := filepath.Join(dir, "synthetic-package-manager")
	script := "#!/bin/sh\n" +
		"( trap '' TERM; while :; do sleep 1; done ) &\n" +
		"echo $! > \"" + childPIDFile + "\"\n" +
		"while :; do sleep 1; done\n"
	if err := os.WriteFile(manager, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	handler := handlerFunc(func(ctx context.Context, _ Request, _ EventEmitter) (any, error) {
		close(started)
		result := updater.RunUpdate(ctx, dir, updater.Command{Name: manager}, nil)
		if result.Success {
			return map[string]bool{"success": true}, nil
		}
		return nil, ctx.Err()
	})
	reader, writer := io.Pipe()
	server := NewServer(handler, reader, io.Discard, io.Discard)
	done := make(chan error, 1)
	go func() { done <- server.Serve(context.Background()) }()

	_, err := io.WriteString(
		writer,
		`{"id":"run","method":"runUpdate","params":{"planId":"plan","package":"react","projects":["alpha"],"strategy":"latest"}}`+"\n",
	)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	waitForProtocolFile(t, childPIDFile)
	childPIDBytes, err := os.ReadFile(childPIDFile)
	if err != nil {
		t.Fatal(err)
	}
	childPID, err := strconv.Atoi(strings.TrimSpace(string(childPIDBytes)))
	if err != nil {
		t.Fatal(err)
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve after EOF: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not wait for package-manager shutdown after EOF")
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(childPID, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("grandchild process %d remained alive after helper EOF", childPID)
}

func waitForProtocolFile(t *testing.T, path string) {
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
