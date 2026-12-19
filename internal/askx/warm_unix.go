//go:build !windows

package askx

import (
	"os/exec"
	"syscall"
	"time"
)

// configureChildCmd puts a warm CLI in a process group of its own, so closing it reaches what it
// started too.
func configureChildCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killChildProcessGroup ends a warm CLI that did not leave when its input closed.
func killChildProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	if pid <= 0 {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	time.Sleep(50 * time.Millisecond)
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}
