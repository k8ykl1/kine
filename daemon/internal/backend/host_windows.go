//go:build windows

package backend

import (
	"fmt"
	"os/exec"
)

// setProcessGroup on Windows keeps the V1 implementation simple: the main
// process is terminated via TerminateProcess. The V2 seam replaces this
// backend with a scriptable MicroVM.
func setProcessGroup(cmd *exec.Cmd) error {
	return nil
}

// terminateProcessGroup on Windows terminates the main process of the call.
func terminateProcessGroup(cmd *exec.Cmd, pgid int) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	if err := cmd.Process.Kill(); err != nil {
		return fmt.Errorf("backend: kill process %d: %w", cmd.Process.Pid, err)
	}
	return nil
}
