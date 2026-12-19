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

// installCmd is askx install | uninstall: the askx skill into every detected agent host.
func installCmd(args []string, o IO, remove bool) int {
	if len(args) > 0 {
		verb := "install"
		if remove {
			verb = "uninstall"
		}
		return fail(o, ExitUsage, "askx %s takes no arguments", verb)
	}
	uh := o.Env("HOME")
	if uh == "" {
		uh, _ = os.UserHomeDir()
	}
	var roots []string
	for _, r := range skillTargets(uh) {
		if st, err := os.Stat(filepath.Dir(r)); err == nil && st.IsDir() { // the agent is installed
			roots = append(roots, r)
		}
	}
	done := []string{}
	for _, r := range roots {
		d := filepath.Join(r, "askx")
		if remove {
			if _, err := os.Stat(d); err == nil {
				if err := os.RemoveAll(d); err != nil {
					return fail(o, ExitIO, "%v", err)
				}
				done = append(done, d)
			}
			continue
		}
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fail(o, ExitIO, "%v", err)
		}
		if err := os.WriteFile(filepath.Join(d, "SKILL.md"), []byte(skillText), 0o644); err != nil {
			return fail(o, ExitIO, "%v", err)
		}
		done = append(done, filepath.Join(d, "SKILL.md"))
	}
	key := "installed"
	if remove {
		key = "removed"
	}
	return out(o, map[string]any{"status": "ok", key: done})
}
