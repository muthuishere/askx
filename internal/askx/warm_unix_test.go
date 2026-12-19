//go:build !windows

package askx

import (
	"fmt"
	"os"
	"strings"
	"syscall"
)

// processAlive says whether a process is running. One that has ended and was not waited for yet is
// not.
func processAlive(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		// the state is the first field after the command, which is in parentheses
		if i := strings.LastIndexByte(string(b), ')'); i >= 0 && len(b) > i+2 && b[i+2] == 'Z' {
			return false
		}
	}
	return true
}
