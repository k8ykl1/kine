//go:build unix

package backend

import (
	"fmt"
	"os/exec"
	"syscall"
)

// setProcessGroup puts the child in its own process group so a single SIGKILL
// can clean up the whole tree (SPEC section 6.3).
func setProcessGroup(cmd *exec.Cmd) error {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	return nil
}

// terminateProcessGroup sends SIGKILL to the whole process group (negative
// PID). An already-exited group is not an error.
func terminateProcessGroup(cmd *exec.Cmd, pgid int) error {
	if pgid <= 0 && cmd != nil && cmd.Process != nil {
		pgid = cmd.Process.Pid
	}
	if pgid <= 0 {
		return nil
	}
	if err := syscall.Kill(-pgid, syscall.SIGKILL); err != nil {
		if err == syscall.ESRCH {
			return nil
		}
		return fmt.Errorf("backend: kill process group %d: %w", pgid, err)
	}
	return nil
}
