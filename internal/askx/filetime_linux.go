package askx

import (
	"os"
	"syscall"
	"time"
)

// metaTime is when anything of a file changed last, its name and mode included.
func metaTime(fi os.FileInfo) time.Time {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return time.Unix(st.Ctim.Unix())
	}
	return fi.ModTime()
}

// clockSlack is how far the date of a new file may lie before the time it was made.
const clockSlack = 10 * time.Millisecond // file systems use the time of the last tick
