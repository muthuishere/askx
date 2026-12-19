package askx

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// The environment contract (spec section 16.5). askx sets these variables for every command
// it runs and every process it starts, and a child askx reads them, so a call made through the
// shell belongs to the run that made it: it is counted in the same ledger, held to the same
// policy and counted one level deeper.
const (
	envRunID    = "ASKX_RUN_ID"    // the ID of the top run; names the ledger
	envParentID = "ASKX_PARENT_ID" // the call that started this one
	envDepth    = "ASKX_DEPTH"     // the depth of the process that reads it; 0 at the top
	envApprove  = "ASKX_APPROVE"   // the approval mode of the call that started this one
	envHome     = "ASKX_HOME"      // the askx home, passed through
	// envCallFile is set by askx serve in the environment of a warm ACP or CLI process, which is
	// started before the call it serves and so cannot be given that call's variables. It names a
	// file, rewritten before each call the process serves, that holds them (16.5).
	envCallFile = "ASKX_CALL_FILE"
)

// idRe is what an ID in the contract may look like. A run ID names a file under runs/, so
// nothing that could leave that directory is accepted.
var idRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// inherited is what a call takes from the askx that started it. At the top there is nothing.
type inherited struct {
	runID    string // the run tree this call joins; empty at the top
	parentID string // the call that started this one
	depth    int    // this call's depth: 0 at the top, 1 for its child, and so on
	approve  string // the approval mode of the parent; empty when none was handed down
}

func (in inherited) nested() bool { return in.runID != "" }

// readInherited reads the contract from the environment of the process. Variables that are
// set but make no sense are an error, never a reason to run as if the call were at the top.
// A process that askx serve keeps warm has no run of its own to name: it points at the file that
// holds the variables of the call it is serving, and a call made from it reads them from there.
func readInherited(env func(string) string) (inherited, error) {
	if strings.TrimSpace(env(envRunID)) == "" {
		if f := strings.TrimSpace(env(envCallFile)); f != "" {
			vars, err := readCallFile(home(env), f)
			if err != nil {
				return inherited{}, err
			}
			return inheritedFrom(func(k string) string { return vars[k] })
		}
	}
	return inheritedFrom(env)
}

func inheritedFrom(env func(string) string) (inherited, error) {
	id := strings.TrimSpace(env(envRunID))
	if id == "" {
		return inherited{}, nil
	}
	if !idRe.MatchString(id) {
		return inherited{}, fmt.Errorf("%s=%q is not a run ID askx made", envRunID, id)
	}
	// a call that names a run but not its depth is a child of something: one level down
	in := inherited{runID: id, depth: 1}
	if p := strings.TrimSpace(env(envParentID)); p != "" {
		if !idRe.MatchString(p) {
			return inherited{}, fmt.Errorf("%s=%q is not a call ID askx made", envParentID, p)
		}
		in.parentID = p
	}
	if d := strings.TrimSpace(env(envDepth)); d != "" {
		n, err := strconv.Atoi(d)
		if err != nil || n < 0 {
			return inherited{}, fmt.Errorf("%s=%q is not a depth", envDepth, d)
		}
		in.depth = n
	}
	if a := strings.TrimSpace(env(envApprove)); a != "" {
		if !oneOf(a, approveModes) {
			return inherited{}, fmt.Errorf("%s=%q is not one of %s", envApprove, a, strings.Join(approveModes, ", "))
		}
		in.approve = a
	}
	return in, nil
}

// callFilePath is where askx serve writes the variables of the call a warm process is serving.
func callFilePath(h, key string) string { return filepath.Join(h, "warm", key+".call") }

// writeCallFile makes the call file of a warm process: one NAME=value line for each variable of
// the call it is about to serve. It is replaced whole, so a process that reads it sees one call.
func writeCallFile(path string, vars []string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	var b strings.Builder
	for _, kv := range vars {
		b.WriteString(kv + "\n")
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// readCallFile reads the call file a warm process points at. The file must be one askx serve
// made, under the warm directory of the home; a process that is between calls has none, and a
// call it makes is refused rather than run as a top call outside every budget.
func readCallFile(h, path string) (map[string]string, error) {
	if filepath.Dir(filepath.Clean(path)) != filepath.Join(h, "warm") || !strings.HasSuffix(path, ".call") {
		return nil, fmt.Errorf("%s=%q is not a call file askx serve made", envCallFile, path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%s names a process that is not serving a call: start the call from the one askx serve is running it for", envCallFile)
	}
	if len(b) > 4096 {
		return nil, fmt.Errorf("%s=%q is too large to be a call file", envCallFile, path)
	}
	vars := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			vars[k] = v
		}
	}
	return vars, nil
}

// approveRank orders the approval modes from the tightest. A child may only move toward 0.
func approveRank(mode string) int {
	switch mode {
	case ApproveDeny:
		return 0
	case ApproveAsk:
		return 1
	}
	return 2
}

// looser says whether mode asks for more than the parent allowed.
func looser(mode, parent string) bool { return approveRank(mode) > approveRank(parent) }

// tighter returns the stricter of two approval modes.
func tighter(a, b string) string {
	if approveRank(b) < approveRank(a) {
		return b
	}
	return a
}

// callVars are the variables a call sets for everything it starts: the run it belongs to, its
// own ID as the parent of what it starts, one level more depth and the mode it runs in.
func (r *run) callVars() []string {
	return []string{
		envRunID + "=" + r.res.RunID,
		envParentID + "=" + r.res.CallID,
		envDepth + "=" + strconv.Itoa(r.depth+1),
		envApprove + "=" + r.approve,
		envHome + "=" + r.o.home,
	}
}

// envPrefix is the start of the argv of a shell that runs its commands with vars set: the env
// utility, then one NAME=value for each. A shell tool of ToolNexus uses its shell argv
// verbatim, so this sets the environment of that toolkit's commands and of nothing else, even
// while other calls run in the same process. ok is false where there is no env utility.
func envPrefix(vars []string) (prefix []string, ok bool) {
	if runtime.GOOS == "windows" {
		return nil, false
	}
	bin, err := exec.LookPath("env")
	if err != nil {
		return nil, false
	}
	return append([]string{bin}, vars...), true
}

// posixShell is the interpreter ToolNexus picks for its bash tool on POSIX.
func posixShell() string {
	if _, err := os.Stat("/bin/sh"); err == nil {
		return "/bin/sh"
	}
	return "sh"
}

// processEnvMu serialises the calls of this process that have to set their variables in the
// process itself.
var processEnvMu sync.Mutex

// holdProcessEnv sets vars in this process and keeps every other call that needs the same out
// until the returned function is called. It is for a shell that cannot be given variables for
// one command at a time (Windows): commands inherit the process environment, so one call of
// the process at a time may have it set to its own.
func holdProcessEnv(vars []string) (release func()) {
	processEnvMu.Lock()
	type was struct {
		val string
		set bool
	}
	old := make(map[string]was, len(vars))
	for _, kv := range vars {
		k, v, _ := strings.Cut(kv, "=")
		val, set := os.LookupEnv(k)
		old[k] = was{val, set}
		os.Setenv(k, v)
	}
	return func() {
		for k, w := range old {
			if w.set {
				os.Setenv(k, w.val)
			} else {
				os.Unsetenv(k)
			}
		}
		processEnvMu.Unlock()
	}
}

// withVars returns env with vars set, the later value winning.
func withVars(env, vars []string) []string {
	out := make([]string, 0, len(env)+len(vars))
	skip := map[string]bool{}
	for _, kv := range vars {
		k, _, _ := strings.Cut(kv, "=")
		skip[k] = true
	}
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); !skip[k] {
			out = append(out, kv)
		}
	}
	return append(out, vars...)
}
