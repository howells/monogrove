package config

import (
	"errors"
	"testing"
	"time"
)

func TestLockWaitsAndTryLockDoesNot(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	release, err := Lock("review")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := TryLock("review"); !errors.Is(err, ErrLocked) {
		t.Errorf("TryLock with the lock taken: %v", err)
	}
	waited := make(chan error, 1)
	go func() {
		second, err := Lock("review")
		if err == nil {
			second()
		}
		waited <- err
	}()
	select {
	case err := <-waited:
		t.Fatalf("Lock did not wait: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	release()
	if err := <-waited; err != nil {
		t.Error(err)
	}
}
