package askx

import (
	"flag"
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

// installCmd: askx install [--dir DIR]... [--subagents] | askx uninstall [--dir DIR]... [--subagents]
func installCmd(args []string, o IO, remove bool) int {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	fs.SetOutput(o.Stderr)
	var dirs multi
	var subagents bool
	fs.Var(&dirs, "dir", "skills root to use instead of the detected agents (repeatable)")
	fs.BoolVar(&subagents, "subagents", false, "also install/remove askx-<profile>/SKILL.md for profiles with description or when_to_use")
	if err := fs.Parse(args); err != nil {
		return fail(o, ExitUsage, "%v", err)
	}
	roots := []string(dirs)
	if len(roots) == 0 {
		uh := o.Env("HOME")
		if uh == "" {
			uh, _ = os.UserHomeDir()
		}
		for _, r := range skillTargets(uh) {
			if st, err := os.Stat(filepath.Dir(r)); err == nil && st.IsDir() { // the agent is installed
				roots = append(roots, r)
			}
		}
	}
	var cfg *Config
	if subagents {
		var err error
		cfg, err = loadConfig(home(o.Env))
		if err != nil {
			return fail(o, ExitConfig, "%v", err)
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
			if subagents {
				if entries, err := os.ReadDir(r); err == nil {
					for _, e := range entries {
						if e.IsDir() && strings.HasPrefix(e.Name(), "askx-") {
							sd := filepath.Join(r, e.Name())
							if err := os.RemoveAll(sd); err != nil {
								return fail(o, ExitIO, "%v", err)
							}
							done = append(done, sd)
						}
					}
				}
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
		if subagents && cfg != nil {
			for _, name := range cfg.names() {
				p := cfg.Profiles[name]
				if strings.TrimSpace(p.Description) == "" && strings.TrimSpace(p.WhenToUse) == "" {
					continue
				}
				slug := SubagentSkillSlug(name)
				if slug == "" {
					continue
				}
				sd := filepath.Join(r, slug)
				if err := os.MkdirAll(sd, 0o755); err != nil {
					return fail(o, ExitIO, "%v", err)
				}
				target := filepath.Join(sd, "SKILL.md")
				if err := os.WriteFile(target, []byte(RenderSubagentSkill(name, p)), 0o644); err != nil {
					return fail(o, ExitIO, "%v", err)
				}
				done = append(done, target)
			}
		}
	}
	key := "installed"
	if remove {
		key = "removed"
	}
	return out(o, map[string]any{"status": "ok", key: done})
}
