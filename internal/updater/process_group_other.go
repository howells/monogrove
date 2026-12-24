//go:build !darwin && !linux

package updater

import (
	"os/exec"
	"time"
)

const processTerminationGracePeriod = 2 * time.Second

func configureProcessGroup(_ *exec.Cmd) {}

func terminateProcessGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func processGroupAlive(cmd *exec.Cmd) bool {
	return cmd.Process != nil && cmd.ProcessState == nil
}
