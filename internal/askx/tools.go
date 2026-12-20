package askx

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	tn "github.com/muthuishere/toolnexus/golang"
	"github.com/muthuishere/toolnexus/golang/coderuntime"
	"github.com/muthuishere/toolnexus/golang/harness/codemode"
	"github.com/muthuishere/toolnexus/golang/harness/freehand"
)

// harnessLookup is how a harness is found by name. A test can replace it.
var harnessLookup = tn.LookupHarness

// harnessFor returns the ToolNexus harness a tools mode asks for (spec section 6): none for
// standard and none, the freehand harness for freehand, the code mode harness for code.
// dir is the working directory of the tools; hooks are the host hooks the code mode harness
// runs its inner tool calls through, so the deny list and the audit still apply. envPrefix is
// the start of the shell argv that gives a command the variables of the call (callenv.go), or
// nil where the process environment carries them: freehand brings its own bash tool, so it
// needs the same prefix the builtin one gets. stateDir is where freehand keeps the model's
// transcript file: empty for a run without a session (a private directory, removed when the
// run ends), the session's own directory otherwise, so a resumed run edits the same file.
func harnessFor(mode, dir, stateDir string, hooks *tn.Hooks, envPrefix []string) (tn.Harness, error) {
	switch mode {
	case ToolsFreehand:
		var shell []string
		if len(envPrefix) > 0 {
			shell = append(append([]string{}, envPrefix...), "bash", "-lc") // freehand's own default shell
		}
		h, err := harnessLookup("freehand", freehand.Options{Dir: dir, Shell: shell, StateDir: stateDir, AcknowledgeTrusted: true, Hooks: hooks})
		var sm *freehand.ShellMissingError
		if errors.As(err, &sm) {
			return nil, fmt.Errorf("%w: tools freehand: %v", ErrConfig, err)
		}
		return h, err
	case ToolsCode:
		h, err := harnessLookup("codemode", codemode.Options{AcknowledgeTrusted: true, InnerHooks: hooks != nil, Hooks: hooks})
		var ru *coderuntime.RuntimeUnavailableError
		if errors.As(err, &ru) {
			return nil, fmt.Errorf("%w: tools code: %v", ErrConfig, err)
		}
		return h, err
	}
	return nil, nil
}

var plainSessionName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,80}$`)

// freehandStateDir is where a stored conversation keeps its freehand transcript: one directory
// per session under the session store, named by askx so that askx can remove it.
func freehandStateDir(home, session string) string {
	name := session
	if !plainSessionName.MatchString(name) || name == "." || name == ".." {
		sum := sha256.Sum256([]byte(session))
		name = "x-" + hex.EncodeToString(sum[:8])
	}
	return filepath.Join(sessionDir(home), "freehand", name)
}

// forgetFreehandState removes a session's freehand transcript. Freehand resumes from that file,
// so after the session's history is rewound, dropped, restored or deleted the next run must
// start the transcript again from the history askx keeps.
func forgetFreehandState(home, session string) {
	_ = os.RemoveAll(freehandStateDir(home, session))
}

// toolkitOn says whether a tools mode gives the model a toolkit at all.
func toolkitOn(mode string) bool { return mode != ToolsNone }
