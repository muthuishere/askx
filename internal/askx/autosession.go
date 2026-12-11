package askx

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// AutoSessionWindow is how long a folder keeps its conversation: a question asked within
// this window of the previous one, in the same folder, continues the same session.
const AutoSessionWindow = 5 * time.Minute

type folderSession struct {
	Dir     string    `json:"dir"`
	Session string    `json:"session"`
	Last    time.Time `json:"last"`
}

func folderStatePath(home, dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return filepath.Join(home, "folders", hex.EncodeToString(sum[:8])+".json")
}

func absDir(dir string) string {
	if dir == "" {
		dir, _ = os.Getwd()
	}
	if a, err := filepath.Abs(dir); err == nil {
		dir = a
	}
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		dir = r
	}
	return dir
}

// autoSession returns the session id for dir: the folder's current one if its last question
// was under AutoSessionWindow ago, else a fresh one. It records now as the last question.
func autoSession(home, dir string, now time.Time) string {
	dir = absDir(dir)
	path := folderStatePath(home, dir)
	var st folderSession
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	if st.Session == "" || st.Dir != dir || now.Sub(st.Last) > AutoSessionWindow || now.Before(st.Last) {
		st = folderSession{Dir: dir, Session: "auto-" + now.UTC().Format("20060102-150405") + "-" + newID()[:6]}
	}
	st.Last = now
	if b, err := json.Marshal(st); err == nil {
		_ = os.MkdirAll(filepath.Dir(path), 0o700)
		_ = os.WriteFile(path, b, 0o600)
	}
	return st.Session
}

// clearFolderSession forgets dir's session, so the next question starts fresh.
func clearFolderSession(home, dir string) (string, error) {
	dir = absDir(dir)
	err := os.Remove(folderStatePath(home, dir))
	if os.IsNotExist(err) {
		err = nil
	}
	return dir, err
}
