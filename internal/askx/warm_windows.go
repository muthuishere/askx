//go:build windows

package askx

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

const (
	winDetachedProcess                 = 0x00000008
	winProcessQueryLimitedInformation  = 0x1000
	winStillActive                     = 259
	winJobObjectExtendedLimitInfoClass = 9
	winJobObjectLimitKillOnJobClose    = 0x00002000
)

var (
	modKernel32                 = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW        = modKernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject = modKernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObj   = modKernel32.NewProc("AssignProcessToJobObject")
)

type winIOCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type winJobObjectBasicLimitInformation struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type winJobObjectExtendedLimitInformation struct {
	BasicLimitInformation winJobObjectBasicLimitInformation
	IoInfo                winIOCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

func warmListen(homeDir string) (net.Listener, warmEndpoint, func(), error) {
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		return nil, warmEndpoint{}, nil, fmt.Errorf("create askx home: %w", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, warmEndpoint{}, nil, fmt.Errorf("listen tcp loopback: %w", err)
	}
	ep := warmEndpoint{
		Network: "tcp",
		Address: ln.Addr().String(),
	}
	return ln, ep, func() {}, nil
}

func warmDialContext(ctx context.Context, ep warmEndpoint) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, ep.Network, ep.Address)
}

func configureDaemonCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | winDetachedProcess,
	}
}

func configureChildCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP,
	}
}

func killChildProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}

// setupDaemonProcessGroup creates a Windows Job Object with
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE and assigns the current daemon process to
// it so all child processes (ACP/CLI) inherit membership and are terminated
// automatically when the daemon exits.
func setupDaemonProcessGroup() func() {
	job, _, _ := procCreateJobObjectW.Call(0, 0)
	if job == 0 {
		return func() {}
	}
	var info winJobObjectExtendedLimitInformation
	info.BasicLimitInformation.LimitFlags = winJobObjectLimitKillOnJobClose
	r1, _, _ := procSetInformationJobObject.Call(
		job,
		uintptr(winJobObjectExtendedLimitInfoClass),
		uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info),
	)
	if r1 == 0 {
		_ = syscall.CloseHandle(syscall.Handle(job))
		return func() {}
	}
	cur, err := syscall.GetCurrentProcess()
	if err != nil {
		_ = syscall.CloseHandle(syscall.Handle(job))
		return func() {}
	}
	r2, _, _ := procAssignProcessToJobObj.Call(job, uintptr(cur))
	if r2 == 0 {
		_ = syscall.CloseHandle(syscall.Handle(job))
		return func() {}
	}
	return func() {
		_ = syscall.CloseHandle(syscall.Handle(job))
	}
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := syscall.OpenProcess(winProcessQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == winStillActive
}

func terminateDaemonProcess(pid int) {
	if pid <= 0 {
		return
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	_ = p.Kill()
}

func warmSignals() []os.Signal {
	return []os.Signal{os.Interrupt}
}
