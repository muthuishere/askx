package askx

import (
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// metaTime is when anything of a file changed last, its name and mode included.
func metaTime(fi os.FileInfo) time.Time {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return time.Unix(st.Ctim.Unix())
	}
	return fi.ModTime()
}

// fileMoment returns a time between what was written before the call and what is written after it. A
// Linux file system takes its times from a clock that moves once in some milliseconds, so this waits
// until that clock is past the moment: else a file written next could look older than it.
func fileMoment() time.Time {
	t := time.Now()
	for range 50 {
		var ts unix.Timespec
		if unix.ClockGettime(unix.CLOCK_REALTIME_COARSE, &ts) != nil || time.Unix(ts.Unix()).After(t) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	return t
}
