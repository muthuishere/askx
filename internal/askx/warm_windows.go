//go:build windows

package askx

import (
	"os/exec"
	"syscall"
)

// configureChildCmd puts a warm CLI in a process group of its own.
func configureChildCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP,
	}
}

// killChildProcessGroup ends a warm CLI that did not leave when its input closed.
func killChildProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}
