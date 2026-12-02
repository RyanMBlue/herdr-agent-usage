//go:build unix

package codex

import (
	"os/exec"
	"syscall"
)

// stopProcessGroupOnCancel starts cmd in its own process group and makes
// cancellation stop the whole group, not just its first process.
func stopProcessGroupOnCancel(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return killGroup(cmd) }
}

// stopProcessGroup stops whatever is left in cmd's group once cmd itself
// has been reaped (a launcher's child that outlived it). No group, no-op.
func stopProcessGroup(cmd *exec.Cmd) { _ = killGroup(cmd) }

func killGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}
