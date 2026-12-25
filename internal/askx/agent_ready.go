package askx

import (
	"embed"
	"errors"
	"path/filepath"
	"sort"
	"strings"
)

// The ready-made agents: files askx carries, copied into the home by askx agent add NAME. A copy is
// an agent like any other, so the person can read it, change it and remove it.

//go:embed assets/agents/*.md
var readyFS embed.FS

// readyNames are the names of the ready-made agents.
func readyNames() []string {
	files, _ := readyFS.ReadDir("assets/agents")
	var names []string
	for _, f := range files {
		names = append(names, strings.TrimSuffix(f.Name(), ".md"))
	}
	sort.Strings(names)
	return names
}

// readyAgent is a ready-made agent, nil when there is none of this name.
func readyAgent(name string) *Agent {
	if !agentNameRe.MatchString(name) {
		return nil
	}
	b, err := readyFS.ReadFile("assets/agents/" + name + ".md")
	if err != nil {
		return nil
	}
	a, err := parseAgent(name, name+".md", agentGlobal, b)
	if err != nil {
		panic("askx: ready-made agent " + name + ": " + err.Error()) // a test parses every one
	}
	return a
}

// memberFamily is what answers behind a profile, so that claude-cli and claude-acp, or a CLI and the
// ACP mode of the same program, do not count as two opinions.
func memberFamily(p *Profile) string {
	if len(p.Command) > 0 {
		return strings.TrimSuffix(filepath.Base(p.Command), ".exe")
	}
	if p.URL != "" {
		return p.URL
	}
	return strings.TrimSuffix(strings.TrimSuffix(p.Provider, "-cli"), "-acp")
}

// pickMembers chooses the members of the ready-made council: up to three text profiles, one of each
// tool or endpoint before a second of any, the default first. They take the place of the names in the file askx carries.
func pickMembers(cfg *Config) ([]string, error) {
	var names []string
	for n, p := range cfg.Profiles {
		if p.Does == DoesText {
			names = append(names, n)
		}
	}
	sort.Slice(names, func(i, j int) bool {
		if d := cfg.Defaults.Text; (names[i] == d) != (names[j] == d) {
			return names[i] == d
		}
		return names[i] < names[j]
	})
	if len(names) < councilMin {
		return nil, errors.New("a council needs at least two text profiles (askx profile list), or name its members: --ask PROFILE,@AGENT")
	}
	const want = 3
	var picked, rest []string
	seen := map[string]bool{}
	for _, n := range names {
		if f := memberFamily(cfg.Profiles[n]); !seen[f] {
			seen[f] = true
			picked = append(picked, n)
		} else {
			rest = append(rest, n)
		}
	}
	picked = append(picked, rest...)
	return picked[:min(want, len(picked))], nil
}
