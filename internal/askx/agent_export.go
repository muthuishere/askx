package askx

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Host agents. askx agent export and askx init write each askx agent into the agent
// directory of the hosts found on this machine (Claude Code, Codex, OpenCode) as a short
// definition that runs `askx @NAME` through the shell. The host's model decides when to
// delegate; askx does the work under its own policy and budget.

// hostTarget is one place a host reads agent definitions from.
type hostTarget struct {
	format string // claude, codex or opencode
	dir    string
	ext    string
}

// hostTargets are the agent directories askx knows, under the person's home.
func hostTargets(userHome string) []hostTarget {
	return []hostTarget{
		{format: "claude", dir: filepath.Join(userHome, ".claude", "agents"), ext: ".md"},
		{format: "codex", dir: filepath.Join(userHome, ".codex", "agents"), ext: ".toml"},
		{format: "opencode", dir: filepath.Join(userHome, ".config", "opencode", "agent"), ext: ".md"},
	}
}

// detectedHostTargets are the ones whose host is installed: the directory above the agent
// directory exists.
func detectedHostTargets(userHome string) []hostTarget {
	var out []hostTarget
	for _, t := range hostTargets(userHome) {
		if st, err := os.Stat(filepath.Dir(t.dir)); err == nil && st.IsDir() {
			out = append(out, t)
		}
	}
	return out
}

// hostTargetFor picks the format for a directory the person named, from its path.
func hostTargetFor(dir string) hostTarget {
	lower := strings.ToLower(filepath.ToSlash(dir))
	switch {
	case strings.Contains(lower, "codex"):
		return hostTarget{format: "codex", dir: dir, ext: ".toml"}
	case strings.Contains(lower, "opencode"):
		return hostTarget{format: "opencode", dir: dir, ext: ".md"}
	}
	return hostTarget{format: "claude", dir: dir, ext: ".md"}
}

// hostSlug is the name an agent has in a host: askx-NAME, with _ written as - because hosts
// accept lower case letters, digits and hyphens.
func hostSlug(name string) string {
	return "askx-" + strings.ReplaceAll(name, "_", "-")
}

// exportExit is the exit code of an export that failed: a write that failed is I/O, anything
// else is something wrong with the agents.
func exportExit(err error) int {
	if errors.Is(err, ErrIO) {
		return ExitIO
	}
	return ExitConfig
}

// exportMarker is in every file askx writes, so askx removes only its own.
const exportMarker = "askx @"

// quoteInline writes s as a one-line double-quoted string that YAML and TOML both read.
func quoteInline(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case r == '"':
			b.WriteString(`\"`)
		case r < 0x20 || r == 0x7f:
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// renderHost writes the definition of an agent in the format of a host.
func (a *Agent) renderHost(format string) string {
	slug := hostSlug(a.Name)
	desc := strings.Join(strings.Fields(a.Description), " ")
	call := "askx @" + a.Name
	how := fmt.Sprintf("Delegate the task by running `%s` through the shell (`-f PATH` attaches a file, `--json` prints the whole result) and return its answer without redoing the work yourself.", call)
	var b strings.Builder
	switch format {
	case "codex":
		b.WriteString("name = " + quoteInline(slug) + "\n")
		b.WriteString("description = " + quoteInline(desc) + "\n")
		b.WriteString("developer_instructions = " + quoteInline(how+" Run: "+call+` [-f PATH] "<task>"`) + "\n")
	case "opencode":
		b.WriteString("---\n")
		b.WriteString("description: " + quoteInline(desc) + "\n")
		b.WriteString("mode: subagent\n")
		b.WriteString("---\n\n")
		fmt.Fprintf(&b, "%s\n\n```sh\n%s [-f PATH] \"<task>\"\n```\n", how, call)
	default:
		b.WriteString("---\n")
		b.WriteString("name: " + slug + "\n")
		b.WriteString("description: " + quoteInline(desc) + "\n")
		b.WriteString("tools: Bash\n")
		b.WriteString("---\n\n")
		fmt.Fprintf(&b, "You are `%s`, backed by `%s`.\n\n%s\n\n```sh\n%s [-f PATH] \"<task>\"\n```\n", slug, call, how, call)
	}
	return b.String()
}

// hostFiles maps each agent to the file name it gets, refusing two agents that would share one.
func hostFiles(agents []*Agent, ext string) (map[string]*Agent, error) {
	files := map[string]*Agent{}
	for _, a := range agents {
		f := hostSlug(a.Name) + ext
		if other, dup := files[f]; dup {
			return nil, fmt.Errorf("agents %q and %q would both be exported as %s; rename one", other.Name, a.Name, f)
		}
		files[f] = a
	}
	return files, nil
}

// exportTo writes the agents into one host directory and removes the askx-* files an earlier
// export left there for agents that are gone. The file of an agent in skipped stays: its agent is
// still there. It returns the paths written and removed.
func exportTo(t hostTarget, agents []*Agent, skipped map[string]string) (written, removed []string, err error) {
	files, err := hostFiles(agents, t.ext)
	if err != nil {
		return nil, nil, err
	}
	if err := os.MkdirAll(t.dir, 0o755); err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrIO, err)
	}
	names := make([]string, 0, len(files))
	for f := range files {
		names = append(names, f)
	}
	sort.Strings(names)
	for _, f := range names {
		p := filepath.Join(t.dir, f)
		if err := writeChanged(p, []byte(files[f].renderHost(t.format)), 0o644); err != nil {
			return written, removed, fmt.Errorf("%w: %v", ErrIO, err)
		}
		written = append(written, p)
	}
	still := map[string]bool{}
	for name := range skipped {
		still[hostSlug(name)+t.ext] = true
	}
	stale, err := exportedFiles(t)
	if err != nil {
		return written, nil, err
	}
	for _, p := range stale {
		if _, keep := files[filepath.Base(p)]; keep || still[filepath.Base(p)] {
			continue
		}
		if err := os.Remove(p); err != nil {
			return written, removed, fmt.Errorf("%w: %v", ErrIO, err)
		}
		removed = append(removed, p)
	}
	return written, removed, nil
}

// removeExported deletes every file askx exported into a host directory.
func removeExported(t hostTarget) ([]string, error) {
	files, err := exportedFiles(t)
	if err != nil {
		return nil, err
	}
	var removed []string
	for _, p := range files {
		if err := os.Remove(p); err != nil {
			return removed, fmt.Errorf("%w: %v", ErrIO, err)
		}
		removed = append(removed, p)
	}
	return removed, nil
}

// exportedFiles lists the askx-* files in a host directory that askx wrote: the name starts
// with askx- and the text holds the call it makes. A file somebody wrote by hand under that
// name is left alone.
func exportedFiles(t hostTarget) ([]string, error) {
	entries, err := os.ReadDir(t.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: %v", ErrIO, err)
	}
	var out []string
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasPrefix(n, "askx-") || !strings.HasSuffix(n, t.ext) {
			continue
		}
		p := filepath.Join(t.dir, n)
		b, err := os.ReadFile(p)
		if err != nil || !strings.Contains(string(b), exportMarker) {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

// writeAtomic writes a file through a temporary file of its own in the same directory, so a reader
// never sees half of it and two writers do not share one.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, mode)
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// writeChanged writes a file unless it already holds data.
func writeChanged(path string, data []byte, mode os.FileMode) error {
	if b, err := os.ReadFile(path); err == nil && bytes.Equal(b, data) {
		return nil
	}
	return writeAtomic(path, data, mode)
}

// hostAgents are the global agents that can be exported, and why each of the others cannot. One
// broken file does not keep the rest from the coding agents.
func hostAgents(h string) (agents []*Agent, skipped map[string]string) {
	skipped = map[string]string{}
	slugs := map[string]string{}
	for _, e := range discover([]agentDir{{globalAgentDir(h), agentGlobal}}) {
		if e.Agent.asksEvery() { // it needs the person: a coding agent has nobody to put its questions to
			continue
		}
		switch other := slugs[hostSlug(e.Name)]; {
		case !e.Active:
		case e.Err != nil:
			skipped[e.Name] = e.Err.Error()
		case other != "":
			skipped[e.Name] = fmt.Sprintf("it would have the same name there as %q; rename one", other)
		default:
			slugs[hostSlug(e.Name)] = e.Name
			agents = append(agents, e.Agent)
		}
	}
	return agents, skipped
}
