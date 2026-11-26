//go:build windows

package askx

// hardlinked is not checked on Windows yet.
func hardlinked(string) bool { return false }
