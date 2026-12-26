package askx

import (
	"os"
	"syscall"
	"time"
)

// metaTime is when anything of a file changed last, its name and mode included.
func metaTime(fi os.FileInfo) time.Time {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return time.Unix(st.Ctimespec.Unix())
	}
	return fi.ModTime()
}

// fileMoment returns a time between what was written before the call and what is written after it.
func fileMoment() time.Time {
	t := time.Now()
	for range 50 {
		if time.Now().After(t) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	return t
}
