package askx

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// The settings page of the chat page: who a new conversation starts with, and the person's own agents.
// It writes the same files as askx agent and askx config. It cannot loosen anything: an agent made here
// has the tools of its profile or none, and approve, budgets and profiles are for the terminal.

// chatDefault is who a new conversation starts with: chat.agent (@NAME is an agent, NAME a profile),
// else the default text profile. One that is gone counts as not set, so the page always opens.
func (c *Config) chatDefault(ok func(kind, name string) bool) (kind, name string) {
	if n, agent := strings.CutPrefix(c.Chat.Agent, "@"); agent && ok("agent", n) {
		return "agent", n
	} else if !agent && n != "" && ok("profile", n) {
		return "profile", n
	}
	return "profile", c.Defaults.Text
}

type chatAgentView struct {
	Name        string    `json:"name"`
	Does        string    `json:"does"`
	Description string    `json:"description"`
	Body        string    `json:"body"`
	Profile     string    `json:"profile"`
	Tools       bool      `json:"tools"`
	When        []string  `json:"when"`
	Steps       []string  `json:"steps"`
	Makes       string    `json:"makes"`
	Council     bool      `json:"council"`
	Project     bool      `json:"project"` // part of a repository: it is changed there
	Problem     string    `json:"problem"`
	Runs        *runsView `json:"runs,omitempty"`
}

type chatProfileView struct {
	Name      string    `json:"name"`
	Does      string    `json:"does"`
	Runs      *runsView `json:"runs,omitempty"`
	Label     string    `json:"label"` // how an agent on it behaves, with its tools and without
	LabelNone string    `json:"label_none"`
	Warn      bool      `json:"warn"`
	WarnNone  bool      `json:"warn_none"`
	Default   bool      `json:"default"`
}

func (c *chatServer) handleSettings(w http.ResponseWriter, _ *http.Request) {
	cfg, err := loadConfig(c.s.home)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "%v", err)
		return
	}
	cwd, _ := os.Getwd()
	agents, profiles := []chatAgentView{}, []chatProfileView{}
	for _, e := range discoverAgents(c.s.home, cwd, c.s.env) {
		if !e.Active {
			continue
		}
		v := chatAgentView{Name: e.Name, Project: e.Source == agentProject}
		if err := e.problem(cfg); err != nil {
			v.Problem = err.Error()
		}
		if a := e.Agent; a != nil {
			v.Does, v.Description, v.Body, v.Profile, v.Tools, v.Council = a.Does, a.Description, a.Body, a.Profile, a.Tools != ToolsNone, len(a.Ask) > 0
			v.When, v.Steps, v.Makes = a.When, a.Steps, a.makes()
			v.Runs = c.s.chatTarget(cfg, a, "").runs.view()
		}
		agents = append(agents, v)
	}
	for _, n := range cfg.names() {
		p := cfg.Profiles[n]
		with := c.s.chatTarget(cfg, &Agent{Does: p.Does, Profile: n}, "")
		none := c.s.chatTarget(cfg, &Agent{Does: p.Does, Profile: n, Tools: ToolsNone}, "")
		profiles = append(profiles, chatProfileView{Name: n, Does: p.Does, Runs: with.runs.view(), Label: with.label, Warn: with.warn, LabelNone: none.label, WarnNone: none.warn, Default: cfg.profileFor(p.Does) == n})
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "agents": agents, "profiles": profiles, "approve": cfg.approveMode(), "events": cfg.chatEvents()})
}

var notInAgentName = regexp.MustCompile(`[^a-z0-9_-]+`)

// agentNameFrom makes an agent name of what a person writes: "Recipe helper" is recipe-helper.
func agentNameFrom(s string) string {
	return strings.Trim(notInAgentName.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-"), "-_")
}

func (c *chatServer) handleSettingsDo(w http.ResponseWriter, r *http.Request) {
	c.settings.Lock()
	defer c.settings.Unlock()
	var err error
	reply := map[string]any{"status": "ok"}
	switch r.PathValue("do") {
	case "default":
		var req struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		}
		if !c.read(w, r, &req) {
			return
		}
		err = c.setDefault(req.Kind, req.Name)
	case "events":
		var req struct {
			On bool `json:"on"`
		}
		if !c.read(w, r, &req) {
			return
		}
		err = editConfig(c.s.home, func(root *yaml.Node) error {
			return setPath(root, []string{"chat", "events"}, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(req.On)})
		})
		if err == nil && req.On {
			c.sched.release()
		}
	case "notify": // one to see that notifications arrive
		var req struct{}
		if !c.read(w, r, &req) {
			return
		}
		if c.tell == nil {
			err = errors.New("this server posts no notifications")
		} else {
			err = c.tell("Askx", "Notifications arrive. Click this one to open Askx.", "")
		}
	case "agent":
		var req chatAgentEdit
		if !c.read(w, r, &req) {
			return
		}
		reply["name"], err = c.saveAgent(req)
	case "remove":
		var req struct {
			Name string `json:"name"`
		}
		if !c.read(w, r, &req) {
			return
		}
		reply["kept"], err = c.removeAgent(req.Name)
	default:
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusConflict, "%v", err)
		return
	}
	writeJSON(w, http.StatusOK, reply)
}

func (c *chatServer) setDefault(kind, name string) error {
	if _, err := c.s.chatTargetFor(kind, name); err != nil {
		return err
	}
	if kind == "agent" {
		name = "@" + name
	}
	return editConfig(c.s.home, func(root *yaml.Node) error {
		return setPath(root, []string{"chat", "agent"}, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name})
	})
}

type chatAgentEdit struct {
	New         bool      `json:"new"`
	Name        string    `json:"name"`
	Description string    `json:"description"` // empty: the first line of the instructions
	Body        string    `json:"body"`
	Profile     string    `json:"profile"` // empty: the default one
	Tools       bool      `json:"tools"`   // the tools of its profile; else none
	When        *[]string `json:"when"`    // what starts it by itself; absent: as it is
	Steps       *[]string `json:"steps"`   // what it is told in a run that starts by itself; absent: as it is
	Makes       *string   `json:"makes"`   // image, video or empty: what its tool makes; absent: as it is
}

// saveAgent writes a new agent or changes one. What the form does not show, such as a schema or a
// budget, stays as it is in the file.
func (c *chatServer) saveAgent(req chatAgentEdit) (string, error) {
	cfg, err := loadConfig(c.s.home)
	if err != nil {
		return "", err
	}
	name := req.Name
	if req.New {
		name = agentNameFrom(name)
	}
	if !agentNameRe.MatchString(name) {
		return "", errors.New("give the agent a name with letters or digits")
	}
	cwd, _ := os.Getwd()
	path := filepath.Join(globalAgentDir(c.s.home), name+".md")
	a := &Agent{Name: name, Does: DoesText}
	if req.New {
		for _, e := range discoverAgents(c.s.home, cwd, c.s.env) {
			if e.Name == name {
				return "", fmt.Errorf("there is already an agent called %s", name)
			}
		}
	} else {
		b, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("there is no agent %s of your own", name)
		}
		if a, err = parseAgent(name, path, agentGlobal, b); err != nil {
			return "", fmt.Errorf("the file of %s has a problem, so it is not changed here: %v", name, err)
		}
	}
	a.Body, a.Profile = strings.TrimSpace(req.Body), req.Profile
	if req.Steps != nil {
		a.Steps = filled(*req.Steps)
	}
	about := a.Body
	if about == "" && len(a.Steps) > 0 {
		about = a.Steps[0]
	}
	if about == "" && req.New {
		return "", errors.New("say what the agent should do")
	}
	desc := strings.Join(strings.Fields(req.Description), " ")
	if desc == "" {
		line := []rune(firstLine(about, 1<<20))
		desc = string(line[:min(120, len(line))])
	}
	a.Description = desc
	if req.When != nil {
		a.When = filled(*req.When)
	}
	if req.Makes != nil && a.Does == DoesText {
		a.Makes = *req.Makes
	}
	if a.Does == DoesText {
		if !req.Tools {
			a.Tools = ToolsNone
		} else if a.Tools == ToolsNone {
			a.Tools = "" // those of its profile, never more
		}
	}
	data, err := a.render()
	if err != nil {
		return "", err
	}
	parsed, err := parseAgent(name, path, agentGlobal, data) // what is written has to read back
	if err == nil {
		err = checkAgent(cfg, parsed)
	}
	if err == nil && len(parsed.When)+len(parsed.Steps) > 0 {
		err = c.s.canAsk(cfg, parsed)
	}
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := writeAtomic(path, data, 0o644); err != nil {
		return "", err
	}
	c.syncAgents()
	return name, nil
}

// filled is a list without its empty lines.
func filled(in []string) (out []string) {
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// removeAgent takes an agent away. Its file is moved, not deleted, so a wrong click costs nothing.
func (c *chatServer) removeAgent(name string) (string, error) {
	if !agentNameRe.MatchString(name) {
		return "", fmt.Errorf("%q is not an agent name", name)
	}
	kept := filepath.Join(globalAgentDir(c.s.home), "removed", name+"-"+time.Now().Format("20060102-150405")+".md")
	if err := os.MkdirAll(filepath.Dir(kept), 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(filepath.Join(globalAgentDir(c.s.home), name+".md"), kept); err != nil {
		return "", fmt.Errorf("there is no agent %s of your own", name)
	}
	c.sched.forget(name)
	c.syncAgents()
	return kept, nil
}

// syncAgents brings the agents in the coding agents up to date, as askx agent add does. The change
// itself is made, so a problem here is only reported.
func (c *chatServer) syncAgents() {
	_, skipped, err := syncHosts(IO{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: c.s.stderr, Env: c.s.env})
	if err != nil {
		fmt.Fprintln(c.s.stderr, "askx: chat: the agents in your coding agents are not up to date:", err)
	}
	names := []string{}
	for n := range skipped {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(c.s.stderr, "askx: chat: agent %s is not in your coding agents: %s\n", n, skipped[n])
	}
}
