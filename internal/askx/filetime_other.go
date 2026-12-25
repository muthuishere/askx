//go:build !darwin && !linux

package askx

import (
	"os"
	"time"
)

// metaTime is when anything of a file changed last, its name and mode included. Here it is not known apart
// from its date.
func metaTime(fi os.FileInfo) time.Time {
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
