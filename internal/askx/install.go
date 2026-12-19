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
	uh := userHome(o.Env)
	var roots []string
	for _, r := range skillTargets(uh) {
		if st, err := os.Stat(filepath.Dir(r)); err == nil && st.IsDir() { // the agent is installed
			roots = append(roots, r)
		}
	}
	hosts := detectedHostTargets(uh)

	done, gone := []string{}, []string{}
	if remove {
		for _, r := range roots {
			d := filepath.Join(r, "askx")
			if _, err := os.Stat(d); err == nil {
				if err := os.RemoveAll(d); err != nil {
					return fail(o, ExitIO, "%v", err)
				}
				done = append(done, d)
			}
		}
		for _, t := range hosts {
			rm, err := removeExported(t)
			done = append(done, rm...)
			if err != nil {
				return fail(o, ExitIO, "%v", err)
			}
		}
		return out(o, map[string]any{"status": "ok", "removed": done})
	}

	// the agents are checked before anything is written
	agents, err := exportable(home(o.Env), "", o.Env, true)
	if err != nil {
		return fail(o, ExitConfig, "%v", err)
	}
	for _, r := range roots {
		d := filepath.Join(r, "askx")
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fail(o, ExitIO, "%v", err)
		}
		if err := os.WriteFile(filepath.Join(d, "SKILL.md"), []byte(skillText), 0o644); err != nil {
			return fail(o, ExitIO, "%v", err)
		}
		done = append(done, filepath.Join(d, "SKILL.md"))
	}
	for _, t := range hosts {
		w, rm, err := exportTo(t, agents)
		done, gone = append(done, w...), append(gone, rm...)
		if err != nil {
			return fail(o, exportExit(err), "%v", err)
		}
	}
	res := map[string]any{"status": "ok", "installed": done}
	if len(gone) > 0 {
		res["removed"] = gone
	}
	return out(o, res)
}
