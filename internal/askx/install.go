package askx

import (
	"os"
	"path/filepath"
	"strings"
)

// helpTopic prints the help section whose header matches topic, or the whole help.
func helpTopic(topic string) (string, bool) {
	if topic == "" {
		return helpText, true
	}
	want := strings.ToUpper(topic)
	lines := strings.Split(helpText, "\n")
	var b strings.Builder
	in := false
	for _, l := range lines {
		isHeader := l != "" && l[0] != ' ' && strings.ToUpper(l) == l
		if isHeader {
			in = strings.HasPrefix(l, want)
		}
		if in {
			b.WriteString(l + "\n")
		}
	}
	return b.String(), b.Len() > 0
}

// skillTargets are the agent skill roots askx installs into, when the agent is present.
func skillTargets(userHome string) []string {
	return []string{
		filepath.Join(userHome, ".claude", "skills"),
		filepath.Join(userHome, ".codex", "skills"),
		filepath.Join(userHome, ".config", "opencode", "skills"),
		filepath.Join(userHome, ".config", "devin", "skills"),
		filepath.Join(userHome, ".agents", "skills"),
	}
}

// installCmd is askx install | uninstall: the askx skill and the exported agents, into every
// host found on this machine.
func installCmd(args []string, o IO, remove bool) int {
	if len(args) > 0 {
		verb := "install"
		if remove {
			verb = "uninstall"
		}
		return fail(o, ExitUsage, "askx %s takes no arguments", verb)
	}
	if remove {
		return uninstallHosts(o)
	}
	done, gone, code, err := installHosts(o)
	if err != nil {
		return fail(o, code, "%v", err)
	}
	res := map[string]any{"status": "ok", "installed": done}
	if len(gone) > 0 {
		res["removed"] = gone
	}
	return out(o, res)
}

// skillRoots are the skill targets whose agent is on this machine.
func skillRoots(userHome string) []string {
	var roots []string
	for _, r := range skillTargets(userHome) {
		if st, err := os.Stat(filepath.Dir(r)); err == nil && st.IsDir() { // the agent is installed
			roots = append(roots, r)
		}
	}
	return roots
}

func uninstallHosts(o IO) int {
	uh := userHome(o.Env)
	done := []string{}
	for _, r := range skillRoots(uh) {
		d := filepath.Join(r, "askx")
		if _, err := os.Stat(d); err == nil {
			if err := os.RemoveAll(d); err != nil {
				return fail(o, ExitIO, "%v", err)
			}
			done = append(done, d)
		}
	}
	for _, t := range detectedHostTargets(uh) {
		rm, err := removeExported(t)
		done = append(done, rm...)
		if err != nil {
			return fail(o, ExitIO, "%v", err)
		}
	}
	return out(o, map[string]any{"status": "ok", "removed": done})
}

// noHostsEnv keeps askx init and the installers out of the directories of other tools.
const noHostsEnv = "ASKX_NO_HOSTS"

// installHosts writes the skill and the exported agents. code is the exit code of err.
func installHosts(o IO) (done, gone []string, code int, err error) {
	uh := userHome(o.Env)
	done, gone = []string{}, []string{}
	// the agents are checked before anything is written
	agents, err := exportable(home(o.Env), "", o.Env, true)
	if err != nil {
		return done, gone, ExitConfig, err
	}
	for _, r := range skillRoots(uh) {
		d := filepath.Join(r, "askx")
		if err := os.MkdirAll(d, 0o755); err != nil {
			return done, gone, ExitIO, err
		}
		if err := os.WriteFile(filepath.Join(d, "SKILL.md"), []byte(skillText), 0o644); err != nil {
			return done, gone, ExitIO, err
		}
		done = append(done, filepath.Join(d, "SKILL.md"))
	}
	for _, t := range detectedHostTargets(uh) {
		w, rm, err := exportTo(t, agents)
		done, gone = append(done, w...), append(gone, rm...)
		if err != nil {
			return done, gone, exportExit(err), err
		}
	}
	return done, gone, ExitOK, nil
}
