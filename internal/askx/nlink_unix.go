//go:build !windows

package askx

import (
	"os"
	"syscall"
)

// hardlinked reports a regular file with more than one hard link: writing it would also
// change the other name, which may sit outside the workdir.
func hardlinked(p string) bool {
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Nlink > 1
}
