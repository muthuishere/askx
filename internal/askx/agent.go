package askx

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// An agent is one markdown file: a few lines of frontmatter and the instructions (spec 16.4).
// It replaces soul, template and the catalog fields.

var agentNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Where agents come from.
const (
	agentGlobal  = "global"
	agentProject = "project"
)

// Agent is a parsed agent file.
type Agent struct {
	Name        string        `json:"name"`
	Does        string        `json:"does"`
	Description string        `json:"description"`
	Profile     string        `json:"profile,omitempty"`
	Model       string        `json:"model,omitempty"`
	Tools       string        `json:"tools,omitempty"`
	Ask         []string      `json:"ask,omitempty"`    // a council: profiles and @agents that answer first
	Rounds      int           `json:"rounds,omitempty"` // how often they answer; 0 means once
	Schema      string        `json:"schema,omitempty"` // inline JSON, or the absolute path of a schema file
	Budget      *BudgetLimits `json:"budget,omitempty"`
	Makes       string        `json:"makes,omitempty"`   // image | video: what the tool of a text agent makes
	Approve     string        `json:"approve,omitempty"` // every: each change is asked about first
	When        []string      `json:"when,omitempty"`    // the events that start it by itself (chat_events.go)
	Steps       []string      `json:"steps,omitempty"`   // what it is told in a run it is started for, one after another (schedule.go)
	Body        string        `json:"body"`
	Source      string        `json:"source"`
	Path        string        `json:"path"`
}

// agentFront is the frontmatter. Any other key is an error that names the key.
type agentFront struct {
	Does        string        `yaml:"does"`
	Description string        `yaml:"description"`
	Profile     string        `yaml:"profile"`
	Model       string        `yaml:"model"`
	Tools       string        `yaml:"tools"`
	Ask         []string      `yaml:"ask"`
	Rounds      int           `yaml:"rounds"`
	Schema      yaml.Node     `yaml:"schema"`
	Budget      *BudgetLimits `yaml:"budget"`
	Makes       string        `yaml:"makes"`
	Approve     string        `yaml:"approve"`
	When        whenList      `yaml:"when"`
	Steps       []string      `yaml:"steps"`
}

// whenList is one event or a list of them.
type whenList []string

func (l *whenList) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		*l = whenList{n.Value}
		return nil
	}
	return n.Decode((*[]string)(l))
}

// agentOut is the frontmatter askx writes, keys in reading order.
type agentOut struct {
	Does        string        `yaml:"does"`
	Description string        `yaml:"description"`
	Profile     string        `yaml:"profile,omitempty"`
	Model       string        `yaml:"model,omitempty"`
	Tools       string        `yaml:"tools,omitempty"`
	Ask         []string      `yaml:"ask,omitempty,flow"`
	Rounds      int           `yaml:"rounds,omitempty"`
	Schema      *yaml.Node    `yaml:"schema,omitempty"`
	Budget      *BudgetLimits `yaml:"budget,omitempty"`
	Makes       string        `yaml:"makes,omitempty"`
	Approve     string        `yaml:"approve,omitempty"`
	When        []string      `yaml:"when,omitempty,flow"`
	Steps       []string      `yaml:"steps,omitempty"`
}

// splitFrontmatter cuts an agent file into its YAML head and its body.
func splitFrontmatter(b []byte) (front, body []byte, err error) {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return nil, nil, errors.New("an agent file starts with a --- frontmatter holding does and description")
	}
	rest := s[len("---\n"):]
	end := -1
	for off := 0; off <= len(rest); {
		nl := strings.IndexByte(rest[off:], '\n')
		line := rest[off:]
		if nl >= 0 {
			line = rest[off : off+nl]
		}
		if strings.TrimRight(line, " \t") == "---" {
			end = off
			break
		}
		if nl < 0 {
			break
		}
		off += nl + 1
	}
	if end < 0 {
		return nil, nil, errors.New("the frontmatter is not closed by a --- line")
	}
	front = []byte(rest[:end])
	after := rest[end:]
	if i := strings.IndexByte(after, '\n'); i >= 0 {
		after = after[i+1:]
	} else {
		after = ""
	}
	return front, []byte(strings.TrimSpace(after)), nil
}

// parseAgent reads an agent file. name is the file name without .md.
func parseAgent(name, path, source string, data []byte) (*Agent, error) {
	if !agentNameRe.MatchString(name) {
		return nil, fmt.Errorf("%q is not an agent name: use lower case letters, digits, - and _", name)
	}
	front, body, err := splitFrontmatter(data)
	if err != nil {
		return nil, err
	}
	var f agentFront
	dec := yaml.NewDecoder(bytes.NewReader(front))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		err = yamlProblem(err)
		if source == agentProject && strings.Contains(err.Error(), "unknown key") {
			err = fmt.Errorf("%v (a project agent sets only does, description, profile, model, tools, ask, rounds, schema and budget; it cannot define a provider, key, hook or policy)", err)
		}
		return nil, err
	}
	a := &Agent{Name: name, Does: f.Does, Description: f.Description, Profile: f.Profile, Model: f.Model, Tools: f.Tools,
		Ask: f.Ask, Rounds: f.Rounds, Budget: f.Budget, Makes: f.Makes, Approve: f.Approve, When: f.When, Steps: f.Steps, Body: string(body), Source: source, Path: path}
	if !validDoes(a.Does) {
		return nil, fmt.Errorf("does: %q is not one of %s", a.Does, strings.Join(doesValues, ", "))
	}
	a.Description = strings.TrimSpace(a.Description)
	if a.Description == "" {
		return nil, errors.New("description: required, one line")
	}
	if strings.ContainsAny(a.Description, "\r\n") {
		return nil, errors.New("description: must be one line")
	}
	if a.Tools != "" {
		if !oneOf(a.Tools, toolModes) {
			return nil, fmt.Errorf("tools: %q is not one of %s", a.Tools, strings.Join(toolModes, ", "))
		}
		if a.Does != DoesText {
			return nil, errors.New("tools: only a text agent has tools")
		}
	}
	if len(a.Ask) > 0 && a.Does != DoesText {
		return nil, errors.New("ask: only a text agent has a council")
	}
	if err := checkCouncil(a.Ask, a.Rounds); err != nil {
		return nil, err
	}
	if a.Makes != "" && (a.Does != DoesText || a.Makes != DoesImage && a.Makes != DoesVideo) {
		return nil, errors.New("makes: image or video, and only for a text agent whose tool makes one")
	}
	if a.Approve != "" && a.Approve != ApproveEvery {
		return nil, fmt.Errorf("approve: an agent takes only %s, which asks before every change", ApproveEvery)
	}
	if a.asksEvery() && len(a.Ask) > 0 {
		return nil, errors.New("ask: an agent that asks before every change, or starts by itself, cannot ask a council: askx could not hold its members to that")
	}
	if len(a.When) > 0 {
		if source == agentProject {
			return nil, errors.New("when: a project agent cannot start by itself; only one of your own can")
		}
		if a.Does != DoesText {
			return nil, errors.New("when: only a text agent starts by itself")
		}
		for _, w := range a.When {
			if _, err := parseWhen(w); err != nil {
				return nil, fmt.Errorf("when: %v", err)
			}
		}
	}
	if err := a.checkSteps(); err != nil {
		return nil, err
	}
	if a.Budget != nil {
		if _, err := parseTokenLimit(a.Budget.Tokens); err != nil {
			return nil, fmt.Errorf("budget.tokens: %v", err)
		}
		if _, err := parseUSDLimit(a.Budget.USD); err != nil {
			return nil, fmt.Errorf("budget.usd: %v", err)
		}
	}
	if f.Schema.Kind != 0 {
		if a.Does != DoesText && a.Does != DoesDecision {
			return nil, errors.New("schema: only a text or decision agent has a schema")
		}
		spec, err := agentSchemaSpec(&f.Schema, filepath.Dir(path), source)
		if err != nil {
			return nil, fmt.Errorf("schema: %v", err)
		}
		if _, err := loadSchema(spec); err != nil {
			return nil, fmt.Errorf("schema: %v", err)
		}
		a.Schema = spec
	}
	return a, nil
}

// agentSchemaSpec turns the schema key into what loadSchema takes: inline JSON, or a file path
// made absolute against the agent's directory. A project agent may read only files below its
// own directory, so a cloned repository cannot point it at a file elsewhere.
func agentSchemaSpec(n *yaml.Node, dir, source string) (string, error) {
	switch n.Kind {
	case yaml.MappingNode:
		var v any
		if err := n.Decode(&v); err != nil {
			return "", err
		}
		b, err := json.Marshal(v)
		if err != nil {
			return "", fmt.Errorf("not a JSON Schema: %v", err)
		}
		return string(b), nil
	case yaml.ScalarNode:
		s := strings.TrimSpace(n.Value)
		if s == "" {
			return "", errors.New("empty")
		}
		if strings.HasPrefix(s, "{") {
			return s, nil
		}
		if source == agentProject {
			clean := filepath.Clean(s)
			if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
				return "", fmt.Errorf("a project agent's schema file must be below its own directory, not %q", s)
			}
		}
		if !filepath.IsAbs(s) {
			s = filepath.Join(dir, s)
		}
		return s, nil
	}
	return "", errors.New("give a JSON Schema as a mapping, inline JSON or a file path")
}

// agentEntry is one agent file found, good or broken.
type agentEntry struct {
	Name    string
	Source  string
	Path    string
	Agent   *Agent
	Err     error
	Active  bool     // the one that wins for its name
	Shadows []string // paths of the files this one overrides
}

// agentDir is a directory agent files are read from.
type agentDir struct{ path, source string }

// userHome is the person's home directory, which ends the search for project agents.
func userHome(env func(string) string) string {
	if h := env("HOME"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

// projectAgentDirs are the .askx/agents directories above workdir, nearest first. The walk
// goes up to the repository root (the first directory with a .git) or the home directory,
// whichever comes first, so a directory somewhere above a project cannot add agents to it.
func projectAgentDirs(workdir, home string) []string {
	var dirs []string
	d, err := filepath.Abs(workdir)
	if err != nil {
		return nil
	}
	// Compare real paths: a home or workdir reached through a symlink (macOS /var is
	// /private/var) must still stop the walk at the home directory.
	d = realPath(d)
	if home != "" {
		home = realPath(filepath.Clean(home))
	}
	for {
		if st, err := os.Stat(filepath.Join(d, ".askx", "agents")); err == nil && st.IsDir() {
			dirs = append(dirs, filepath.Join(d, ".askx", "agents"))
		}
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			break
		}
		if home != "" && d == home {
			break
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return dirs
}

func globalAgentDir(h string) string { return filepath.Join(h, "agents") }

// discoverAgents lists every agent file visible from workdir: the project ones, nearest
// first, then the global ones. For each name the first one wins.
func discoverAgents(h, workdir string, env func(string) string) []agentEntry {
	var dirs []agentDir
	for _, d := range projectAgentDirs(workdir, userHome(env)) {
		dirs = append(dirs, agentDir{d, agentProject})
	}
	return discover(append(dirs, agentDir{globalAgentDir(h), agentGlobal}))
}

// discover reads every agent file in dirs, which are in order of precedence, and marks for
// each name the file that wins.
func discover(dirs []agentDir) []agentEntry {
	var all []agentEntry
	for _, d := range dirs {
		files, _ := os.ReadDir(d.path)
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".md") {
				continue
			}
			name := strings.TrimSuffix(f.Name(), ".md")
			path := filepath.Join(d.path, f.Name())
			e := agentEntry{Name: name, Source: d.source, Path: path}
			if data, err := os.ReadFile(path); err != nil {
				e.Err = err
			} else {
				e.Agent, e.Err = parseAgent(name, path, d.source, data)
			}
			all = append(all, e)
		}
	}
	// the order found is the order of precedence; group by name and mark the winner
	sort.SliceStable(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	for i := range all {
		first := i == 0 || all[i-1].Name != all[i].Name
		if first {
			all[i].Active = true
			for j := i + 1; j < len(all) && all[j].Name == all[i].Name; j++ {
				all[i].Shadows = append(all[i].Shadows, all[j].Path)
			}
		}
	}
	return all
}

// findAgent returns the agent a call by this name uses: the project one over the global one.
func findAgent(h, workdir, name string, env func(string) string) (*agentEntry, error) {
	if !agentNameRe.MatchString(name) {
		return nil, fmt.Errorf("%q is not an agent name: use lower case letters, digits, - and _", name)
	}
	for _, e := range discoverAgents(h, workdir, env) {
		if e.Name == name && e.Active {
			e := e
			if e.Err != nil {
				return nil, fmt.Errorf("agent %q (%s): %v", name, e.Path, e.Err)
			}
			return &e, nil
		}
	}
	return nil, fmt.Errorf("no agent %q (askx agent list)", name)
}

// checkAgent checks an agent against the config: a profile it names must exist and do the same
// thing as the agent.
func checkAgent(cfg *Config, a *Agent) error {
	for _, m := range a.Ask { // a member that is an agent is looked up when the council is called
		if p := cfg.Profiles[m]; !strings.HasPrefix(m, "@") && (p == nil || p.Does != DoesText) {
			return fmt.Errorf("agent %q (%s): ask: %q is not a text profile in askx.yaml", a.Name, a.Path, m)
		}
	}
	if a.Profile == "" {
		return nil
	}
	p, ok := cfg.Profiles[a.Profile]
	if !ok {
		return fmt.Errorf("agent %q (%s): profile %q is not in askx.yaml", a.Name, a.Path, a.Profile)
	}
	if p.Does != a.Does {
		return fmt.Errorf("agent %q (%s): profile %q does %s, the agent does %s", a.Name, a.Path, a.Profile, p.Does, a.Does)
	}
	return nil
}

// asksEvery says that this agent asks before every change. One that starts by itself always does, and so
// does one with steps: nobody is watching when a step begins.
func (a *Agent) asksEvery() bool {
	return a != nil && (a.Approve == ApproveEvery || len(a.When) > 0 || len(a.Steps) > 0)
}

// makes is what comes out of this agent: image, video, or "" for an answer.
func (a *Agent) makes() string {
	if a.Does == DoesImage || a.Does == DoesVideo {
		return a.Does
	}
	return a.Makes
}

// What an agent sets in a call. Precedence is flag, agent, profile, global (spec section 4).

// agentProfile is the profile the agent names, or "".
func (r *run) agentProfile() string {
	if r.agent == nil {
		return ""
	}
	return r.agent.Profile
}

// agentBudget is the agent's own budget, which can only lower the call's.
func (r *run) agentBudget() *BudgetLimits {
	if r.agent == nil {
		return nil
	}
	return r.agent.Budget
}

// toolsFor is the tools mode for a profile: the flag, the agent, the profile, the config. A
// request to askx serve names a mode that may only be lower than the one the call would have
// without it, so a profile that asks for less than the request does keeps its own.
func (r *run) toolsFor(p *Profile) string {
	base := r.toolsBase(p)
	if r.o.tools == "" || r.o.request && raisesTools(r.o.tools, base) {
		return base
	}
	return r.o.tools
}

// toolsBase is the tools mode a call has without the one it names itself.
func (r *run) toolsBase(p *Profile) string {
	agent := ""
	if r.agent != nil {
		agent = r.agent.Tools
	}
	if agent == "" && len(r.council) > 0 {
		return ToolsNone // it settles what others said; an agent whose file asks for tools has them
	}
	return firstNonEmpty(agent, p.Tools, r.cfg.toolsMode())
}

// toolRank orders the tools modes by what they give a model, the least first.
func toolRank(mode string) int {
	switch mode {
	case ToolsNone:
		return 0
	case ToolsStandard:
		return 1
	case ToolsFreehand:
		return 2
	}
	return 3 // code
}

// raisesTools says whether mode gives more than base. What a program can do with its own tools is
// not known here: from own the only step down is none, and nothing but own itself gives own.
func raisesTools(mode, base string) bool {
	if mode == ToolsOwn || base == ToolsOwn {
		return mode != base && mode != ToolsNone
	}
	return toolRank(mode) > toolRank(base)
}

// modelFor is the model that replaces the profile's: --model, else the agent's. Only the first
// profile of a fallback chain takes it, and the agent's model goes only with the profile the
// agent itself uses: with -p naming another profile it would ask that provider for a model it
// may not have.
func (r *run) modelFor(profile string, primary bool) string {
	if !primary {
		return ""
	}
	if r.o.model != "" {
		return r.o.model
	}
	if r.agent != nil && r.agent.Model != "" && profile == profileOfAgent(r.cfg, r.agent) {
		return r.agent.Model
	}
	return ""
}

// render writes the file text of an agent.
func (a *Agent) render() ([]byte, error) {
	out := agentOut{Does: a.Does, Description: a.Description, Profile: a.Profile, Model: a.Model, Tools: a.Tools, Ask: a.Ask, Rounds: a.Rounds, Budget: a.Budget, Makes: a.Makes, Approve: a.Approve, When: a.When, Steps: a.Steps}
	if a.Schema != "" {
		var n yaml.Node
		if strings.HasPrefix(strings.TrimSpace(a.Schema), "{") {
			if err := yaml.Unmarshal([]byte(a.Schema), &n); err != nil || len(n.Content) != 1 {
				return nil, fmt.Errorf("schema: %v", err)
			}
			out.Schema = n.Content[0]
		} else {
			out.Schema = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: a.Schema}
		}
	}
	var buf bytes.Buffer
	buf.WriteString("---\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(out); err != nil {
		return nil, err
	}
	enc.Close()
	buf.WriteString("---\n")
	if body := strings.TrimSpace(a.Body); body != "" {
		buf.WriteString(body + "\n")
	}
	return buf.Bytes(), nil
}
