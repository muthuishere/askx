//go:build !windows

package askx

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

const maxUnixSocketPathLen = 96

func warmSocketPath(homeDir string) string {
	p := filepath.Join(homeDir, "warm.sock")
	if len(p) <= maxUnixSocketPathLen {
		return p
	}
	sum := sha256.Sum256([]byte(homeDir))
	name := "askx-warm-" + hex.EncodeToString(sum[:8]) + ".sock"
	cand := filepath.Join(os.TempDir(), name)
	if len(cand) <= maxUnixSocketPathLen {
		return cand
	}
	return filepath.Join("/tmp", name)
}

func warmListen(homeDir string) (net.Listener, warmEndpoint, func(), error) {
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		return nil, warmEndpoint{}, nil, fmt.Errorf("create askx home: %w", err)
	}
	sockPath := warmSocketPath(homeDir)
	if _, err := os.Stat(sockPath); err == nil {
		// Check if another live daemon is already listening on this socket.
		conn, derr := net.DialTimeout("unix", sockPath, 300*time.Millisecond)
		if derr == nil {
			conn.Close()
			return nil, warmEndpoint{}, nil, fmt.Errorf("warm daemon already listening on %s", sockPath)
		}
		_ = os.Remove(sockPath)
	}
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, warmEndpoint{}, nil, fmt.Errorf("listen unix %s: %w", sockPath, err)
	}
	if err := os.Chmod(sockPath, 0o600); err != nil {
		ln.Close()
		_ = os.Remove(sockPath)
		return nil, warmEndpoint{}, nil, fmt.Errorf("chmod socket %s: %w", sockPath, err)
	}
	ep := warmEndpoint{
		Network: "unix",
		Address: sockPath,
	}
	cleanup := func() {
		_ = os.Remove(sockPath)
	}
	return ln, ep, cleanup, nil
}

func warmDialContext(ctx context.Context, ep warmEndpoint) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, ep.Network, ep.Address)
}

func configureDaemonCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func configureChildCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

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

func setupDaemonProcessGroup() func() {
	return func() {}
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func terminateDaemonProcess(pid int) {
	if pid <= 0 {
		return
	}
	// Signal the daemon's process group first so child processes are cleaned up too.
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

func warmSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}
