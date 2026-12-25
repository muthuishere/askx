package askx

import (
	"errors"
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

// uninstallCmd is askx uninstall: it takes the skill and the exported agents out of every host.
// askx init puts them there.
func uninstallCmd(args []string, o IO) int {
	if len(args) > 0 {
		return fail(o, ExitUsage, "askx uninstall takes no arguments")
	}
	return uninstallHosts(o)
}

// syncHosts writes the global agents again into the hosts that have the askx skill, after one was
// added or removed. A host without the skill was never set up, or askx uninstall cleared it.
func syncHosts(o IO) (written []string, skipped map[string]string, err error) {
	if envLookup(o.Env, loadEnvFiles(o.Env))(noHostsEnv) != "" {
		return nil, nil, nil
	}
	var targets []hostTarget
	for _, t := range detectedHostTargets(userHome(o.Env)) {
		if _, err := os.Stat(filepath.Join(filepath.Dir(t.dir), "skills", "askx", "SKILL.md")); err == nil {
			targets = append(targets, t)
		}
	}
	if len(targets) == 0 {
		return nil, nil, nil
	}
	agents, skipped := hostAgents(home(o.Env))
	for _, t := range targets {
		w, _, err := exportTo(t, agents, skipped)
		written = append(written, w...)
		if err != nil {
			return written, skipped, err
		}
	}
	return written, skipped, nil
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

// hostsDone is what installHosts did.
type hostsDone struct {
	installed []string          // every file that is in place now
	skipped   map[string]string // the agents that could not be exported, and why
}

// installHosts puts the skill and the global agents into every coding agent on the machine. Run
// again, it changes only what is missing, old or damaged. A problem with one coding agent or one
// askx agent does not stop the others.
func installHosts(o IO) (hostsDone, error) {
	uh := userHome(o.Env)
	res := hostsDone{installed: []string{}}
	var errs []error
	for _, r := range skillRoots(uh) {
		p := filepath.Join(r, "askx", "SKILL.md")
		err := os.MkdirAll(filepath.Dir(p), 0o755)
		if err == nil {
			err = writeChanged(p, []byte(skillText), 0o644)
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		res.installed = append(res.installed, p)
	}
	agents, skipped := hostAgents(home(o.Env))
	res.skipped = skipped
	for _, t := range detectedHostTargets(uh) {
		w, _, err := exportTo(t, agents, skipped)
		res.installed = append(res.installed, w...)
		if err != nil {
			errs = append(errs, err)
		}
	}
	return res, errors.Join(errs...)
}

// report puts what was done into the answer of a command.
func (d hostsDone) report(m map[string]any, err error) {
	m["installed"] = d.installed
	if len(d.skipped) > 0 {
		m["agents_skipped"] = d.skipped
	}
	if err != nil {
		m["install_error"] = err.Error()
	}
}
