package desktop

import (
	"fmt"
	"os"
	"testing"
)

// Plans and locks are saved in the config folder, so tests get their own.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "monogrove-desktop-test")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Setenv("XDG_CONFIG_HOME", dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
