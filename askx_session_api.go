package askx

import iaskx "github.com/muthuishere/askx/internal/askx"

// In-memory attachment for Request.Media (library only).
type MemMedia = iaskx.MemMedia

// Session history management (same implementation as "askx session ...").
type (
	HistMessage = iaskx.HistMessage
	HistEdit    = iaskx.HistEdit
)

// SessionMessages lists a session's messages with stable IDs; the second result is the edit revision.
func SessionMessages(homeDir, id string) ([]HistMessage, int, error) {
	return iaskx.SessionMessages(homeDir, id)
}

// SessionRewind keeps turns 1..turn (number or message ID); without yes it only previews.
func SessionRewind(homeDir, id, turn string, yes bool) (*HistEdit, error) {
	return iaskx.SessionRewind(homeDir, id, turn, yes)
}

// SessionDrop removes whole turns; without yes it only previews.
func SessionDrop(homeDir, id string, turns []string, yes bool) (*HistEdit, error) {
	return iaskx.SessionDrop(homeDir, id, turns, yes)
}

// SessionBranch copies a session (optionally only up to a turn) to a new ID.
func SessionBranch(homeDir, id, newID, upTo string) (*HistEdit, error) {
	return iaskx.SessionBranch(homeDir, id, newID, upTo)
}

// SessionBackups lists backups; SessionRestore puts one back (default newest).
func SessionBackups(homeDir, id string) ([]string, error) { return iaskx.SessionBackups(homeDir, id) }
func SessionRestore(homeDir, id, backup string) (*HistEdit, error) {
	return iaskx.SessionRestore(homeDir, id, backup)
}
