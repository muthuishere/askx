//go:build windows

package askx

import "os"

// processAlive says whether a process is running.
func processAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	p.Release()
	return true
}
