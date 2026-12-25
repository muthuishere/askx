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

// clockSlack is how far the date of a new file may lie before the time it was made.
const clockSlack = 20 * time.Millisecond
