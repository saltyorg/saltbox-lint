//go:build unix

package procrun

import (
	"context"
	"errors"
	"os/exec"
	"syscall"
)

func prepareCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
}

func attachProcess(cmd *exec.Cmd, _ context.Context) func() {
	pid := 0
	if cmd.Process != nil {
		pid = cmd.Process.Pid
	}
	return func() {
		if pid > 0 {
			// Ensure no orphaned descendants remain in the owned process group.
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}
	}
}
