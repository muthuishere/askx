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

type nativeAgentTarget struct {
	dir    string
	format string
	ext    string
}

func nativeAgentTargets(userHome string) []nativeAgentTarget {
	return []nativeAgentTarget{
		{dir: filepath.Join(userHome, ".claude", "agents"), format: "claude", ext: ".md"},
		{dir: filepath.Join(userHome, ".codex", "agents"), format: "codex", ext: ".toml"},
		{dir: filepath.Join(userHome, ".config", "opencode", "agent"), format: "opencode", ext: ".md"},
	}
}

func inferAgentTarget(dir string) nativeAgentTarget {
	lower := strings.ToLower(filepath.ToSlash(dir))
	switch {
	case strings.Contains(lower, "codex"):
		return nativeAgentTarget{dir: dir, format: "codex", ext: ".toml"}
	case strings.Contains(lower, "opencode"):
		return nativeAgentTarget{dir: dir, format: "opencode", ext: ".md"}
	default:
		return nativeAgentTarget{dir: dir, format: "claude", ext: ".md"}
	}
}

func renderNativeAgent(format, name string, p *Profile) string {
	switch format {
	case "codex":
		return RenderCodexAgent(name, p)
	case "opencode":
		return RenderOpenCodeAgent(name, p)
	default:
		return RenderClaudeAgent(name, p)
	}
}

// installCmd: askx install [--dir DIR]... [--agents-dir DIR]... [--subagents] [--skills-only] | askx uninstall ...
func installCmd(args []string, o IO, remove bool) int {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	fs.SetOutput(o.Stderr)
	var dirs multi
	var agentDirs multi
	var subagents bool
	var skillsOnly bool
	fs.Var(&dirs, "dir", "skills root to use instead of the detected agents (repeatable)")
	fs.Var(&agentDirs, "agents-dir", "native host agents directory to write askx-<profile> definitions into (repeatable)")
	fs.BoolVar(&subagents, "subagents", false, "also install/remove askx-<profile> skills and native host agents for annotated profiles")
	fs.BoolVar(&skillsOnly, "skills-only", false, "with --subagents, write SKILL.md only and skip native host agents")
	if err := fs.Parse(args); err != nil {
		return fail(o, ExitUsage, "%v", err)
	}
	uh := o.Env("HOME")
	if uh == "" {
		uh, _ = os.UserHomeDir()
	}
	roots := []string(dirs)
	if len(roots) == 0 && len(agentDirs) == 0 {
		for _, r := range skillTargets(uh) {
			if st, err := os.Stat(filepath.Dir(r)); err == nil && st.IsDir() { // the agent is installed
				roots = append(roots, r)
			}
		}
	}
	var nativeTargets []nativeAgentTarget
	if subagents && !skillsOnly {
		if len(agentDirs) > 0 {
			for _, d := range agentDirs {
				nativeTargets = append(nativeTargets, inferAgentTarget(d))
			}
		} else if len(dirs) == 0 {
			for _, t := range nativeAgentTargets(uh) {
				if st, err := os.Stat(filepath.Dir(t.dir)); err == nil && st.IsDir() {
					nativeTargets = append(nativeTargets, t)
				}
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
	for _, nt := range nativeTargets {
		if remove {
			entries, err := os.ReadDir(nt.dir)
			if err != nil {
				continue
			}
			for _, e := range entries {
				if !e.IsDir() && strings.HasPrefix(e.Name(), "askx-") && strings.HasSuffix(e.Name(), nt.ext) {
					target := filepath.Join(nt.dir, e.Name())
					if err := os.Remove(target); err != nil {
						return fail(o, ExitIO, "%v", err)
					}
					done = append(done, target)
				}
			}
			continue
		}
		if cfg == nil {
			continue
		}
		for _, name := range cfg.names() {
			p := cfg.Profiles[name]
			if strings.TrimSpace(p.Description) == "" && strings.TrimSpace(p.WhenToUse) == "" {
				continue
			}
			slug := SubagentSkillSlug(name)
			if slug == "" {
				continue
			}
			if err := os.MkdirAll(nt.dir, 0o755); err != nil {
				return fail(o, ExitIO, "%v", err)
			}
			target := filepath.Join(nt.dir, slug+nt.ext)
			if err := os.WriteFile(target, []byte(renderNativeAgent(nt.format, name, p)), 0o644); err != nil {
				return fail(o, ExitIO, "%v", err)
			}
			done = append(done, target)
		}
	}
	key := "installed"
	if remove {
		key = "removed"
	}
	return out(o, map[string]any{"status": "ok", key: done})
}
