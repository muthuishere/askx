//go:build windows

package askx

import (
	"os"
	"syscall"
	"unsafe"
)

var (
	modKernel32      = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx   = modKernel32.NewProc("LockFileEx")
	procUnlockFileEx = modKernel32.NewProc("UnlockFileEx")
)

const winLockExclusive = 0x2 // LOCKFILE_EXCLUSIVE_LOCK; without FAIL_IMMEDIATELY the call waits

// lockFile takes an exclusive LockFileEx lock on the whole file and waits for it.
func lockFile(f *os.File) error {
	var ol syscall.Overlapped
	r, _, err := procLockFileEx.Call(f.Fd(), winLockExclusive, 0, ^uintptr(0)&0xFFFFFFFF, ^uintptr(0)&0xFFFFFFFF, uintptr(unsafe.Pointer(&ol)))
	if r == 0 {
		return err
	}
	return nil
}

func unlockFile(f *os.File) {
	var ol syscall.Overlapped
	procUnlockFileEx.Call(f.Fd(), 0, ^uintptr(0)&0xFFFFFFFF, ^uintptr(0)&0xFFFFFFFF, uintptr(unsafe.Pointer(&ol)))
}
