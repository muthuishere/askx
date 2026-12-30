package askx

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// agentCmd is askx agent list | add NAME | show NAME | remove NAME | export [--dir D].
func agentCmd(args []string, o IO) int {
	h := home(o.Env)
	if len(args) == 0 {
		args = []string{"list"}
	}
	verb, rest := args[0], args[1:]
	switch verb {
	case "list", "show", "add":
		cfg, err := loadConfig(h)
		if err != nil {
			return fail(o, ExitConfig, "%v", err)
		}
		switch verb {
		case "list":
			return agentList(h, cfg, rest, o)
		case "show":
			return agentShow(h, cfg, rest, o)
		}
		return agentAdd(h, cfg, rest, o)
	case "remove":
		return agentRemove(h, rest, o)
	case "export":
		return agentExport(h, rest, o)
	}
	return fail(o, ExitUsage, "unknown: askx agent %s (list|add|show|remove|export)", verb)
}

// profileOfAgent is the profile an agent uses: the one it names, else the default for its type.
func profileOfAgent(cfg *Config, a *Agent) string {
	return firstNonEmpty(a.Profile, cfg.profileFor(a.Does))
}

// problem is the first thing wrong with an agent file: it does not parse, or it does not fit
// the config.
func (e *agentEntry) problem(cfg *Config) error {
	if e.Err != nil {
		return e.Err
	}
	return checkAgent(cfg, e.Agent)
}

func agentList(h string, cfg *Config, args []string, o IO) int {
	if len(args) > 0 {
		return fail(o, ExitUsage, "usage: askx agent list")
	}
	cwd, _ := os.Getwd()
	type row struct {
		Name        string `json:"name"`
		Does        string `json:"does,omitempty"`
		Description string `json:"description,omitempty"`
		Profile     string `json:"profile,omitempty"`
		Source      string `json:"source"`
		Path        string `json:"path"`
		Active      bool   `json:"active"`
		Error       string `json:"error,omitempty"`
	}
	rows := []row{}
	broken := false
	for _, e := range discoverAgents(h, cwd, o.Env) {
		r := row{Name: e.Name, Source: e.Source, Path: e.Path, Active: e.Active}
		if e.Agent != nil {
			r.Does, r.Description, r.Profile = e.Agent.Does, e.Agent.Description, profileOfAgent(cfg, e.Agent)
		}
		if err := e.problem(cfg); err != nil {
			r.Error = err.Error()
			broken = true
		}
		rows = append(rows, r)
	}
	code := out(o, map[string]any{"status": "ok", "agents": rows})
	if broken {
		fmt.Fprintln(o.Stderr, "askx: an agent file is not valid (see error in the list)")
		return ExitConfig
	}
	return code
}

// view is an agent as agent show prints it.
func (a *Agent) view(cfg *Config) map[string]any {
	m := map[string]any{
		"name": a.Name, "does": a.Does, "description": a.Description,
		"source": a.Source, "path": a.Path, "body": a.Body,
	}
	if p := profileOfAgent(cfg, a); p != "" {
		m["profile"] = p
	}
	if a.Model != "" {
		m["model"] = a.Model
	}
	if a.Tools != "" {
		m["tools"] = a.Tools
	}
	if a.Makes != "" {
		m["makes"] = a.Makes
	}
	if a.Approve != "" {
		m["approve"] = a.Approve
	}
	if len(a.When) > 0 {
		m["when"] = a.When
	}
	if len(a.Steps) > 0 {
		m["steps"] = a.Steps
	}
	if len(a.Ask) > 0 {
		m["ask"], m["rounds"] = a.Ask, max(a.Rounds, 1)
	}
	if a.Budget != nil {
		m["budget"] = a.Budget
	}
	if a.Schema != "" {
		if strings.HasPrefix(a.Schema, "{") {
			m["schema"] = json.RawMessage(a.Schema)
		} else {
			m["schema"] = a.Schema
		}
	}
	return m
}

func agentShow(h string, cfg *Config, args []string, o IO) int {
	if len(args) != 1 {
		return fail(o, ExitUsage, "usage: askx agent show NAME")
	}
	cwd, _ := os.Getwd()
	e, err := findAgent(h, cwd, args[0], o.Env)
	if err != nil {
		return fail(o, ExitConfig, "%v", err)
	}
	if err := checkAgent(cfg, e.Agent); err != nil {
		return fail(o, ExitConfig, "%v", err)
	}
	m := e.Agent.view(cfg)
	m["status"] = "ok"
	if len(e.Shadows) > 0 {
		m["shadows"] = e.Shadows
	}
	return out(o, m)
}

func agentAdd(h string, cfg *Config, args []string, o IO) int {
	// a name that is ready-made and has no --does starts from the file askx carries
	const usage = "usage: askx agent add NAME --does TYPE --description TEXT [flags], or a ready-made one: askx agent add "
	var a Agent
	var budgets multi
	var ask listFlag
	var when, steps multi
	var rounds int
	var schema, body string
	fs := flag.NewFlagSet("agent add", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&a.Does, "does", "", "text | image | video | decision")
	fs.StringVar(&a.Description, "description", "", "one line: what the agent is for")
	fs.StringVar(&a.Profile, "profile", "", "profile to use; default is defaults.<does>")
	fs.StringVar(&a.Model, "model", "", "model override")
	fs.StringVar(&a.Tools, "tools", "", "standard | none | freehand | code (text only)")
	fs.StringVar(&schema, "schema", "", "JSON Schema, a file or inline JSON (text and decision)")
	fs.Var(&ask, "ask", "a council: profiles and @agents that answer first (comma separated, text only)")
	fs.IntVar(&rounds, "rounds", 0, "how often the council answers")
	fs.Var(&budgets, "budget", "tokens (200k) or USD ($0.50); repeatable")
	fs.StringVar(&a.Makes, "makes", "", "image or video: what the tool of a text agent makes")
	fs.StringVar(&a.Approve, "approve", "", "every: ask before each change (text only)")
	fs.Var(&when, "when", "an event that starts it by itself, such as \"memory below 10GB\" or \"daily 09:00\"; repeatable (text only)")
	fs.Var(&steps, "step", "what it is told in a run that starts by itself; repeat it for the next step (text only)")
	fs.StringVar(&body, "body", "", "the instructions; - reads them from stdin")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return fail(o, ExitUsage, "%v", err)
	}
	if len(pos) != 1 {
		return fail(o, ExitUsage, "%s", usage+strings.Join(readyNames(), " | "))
	}
	a.Name = pos[0]
	if !agentNameRe.MatchString(a.Name) {
		return fail(o, ExitUsage, "%q is not an agent name: use lower case letters, digits, - and _", a.Name)
	}
	if ready := readyAgent(a.Name); ready != nil && a.Does == "" {
		a.Does, a.Description = ready.Does, firstNonEmpty(a.Description, ready.Description)
		a.Tools, body = firstNonEmpty(a.Tools, ready.Tools), firstNonEmpty(body, ready.Body)
		a.Approve = firstNonEmpty(a.Approve, ready.Approve)
		if len(ready.Ask) > 0 {
			if rounds == 0 {
				rounds = ready.Rounds
			}
			if len(ask.items) == 0 {
				if ask.items, err = pickMembers(cfg); err != nil {
					return fail(o, ExitConfig, "%v", err)
				}
			}
		}
	}
	if a.Does == "" || strings.TrimSpace(a.Description) == "" {
		return fail(o, ExitUsage, "%s", usage+strings.Join(readyNames(), " | "))
	}
	a.Ask, a.Rounds, a.When, a.Steps = ask.items, rounds, when, steps
	for _, b := range budgets {
		if a.Budget == nil {
			a.Budget = &BudgetLimits{}
		}
		if strings.HasPrefix(b, "$") {
			a.Budget.USD = strings.TrimPrefix(b, "$")
		} else {
			a.Budget.Tokens = b
		}
	}
	if schema != "" {
		spec := strings.TrimSpace(schema)
		if !strings.HasPrefix(spec, "{") { // a file: the agent keeps a copy, so it needs no path later
			b, rerr := os.ReadFile(spec)
			if rerr != nil {
				return fail(o, ExitIO, "schema file %s: %v", spec, rerr)
			}
			spec = strings.TrimSpace(string(b))
		}
		ls, lerr := loadSchema(spec)
		if lerr != nil {
			return fail(o, ExitConfig, "schema: %v", lerr)
		}
		a.Schema = ls.raw
	}
	switch body {
	case "-":
		b, rerr := io.ReadAll(o.Stdin)
		if rerr != nil {
			return fail(o, ExitIO, "read stdin: %v", rerr)
		}
		a.Body = string(b)
	default:
		a.Body = body
	}

	dir := globalAgentDir(h)
	path := filepath.Join(dir, a.Name+".md")
	a.Source, a.Path = agentGlobal, path
	data, err := a.render()
	if err != nil {
		return fail(o, ExitConfig, "%v", err)
	}
	// what is written has to be an agent askx can read back, and one that fits the config
	parsed, err := parseAgent(a.Name, path, agentGlobal, data)
	if err == nil {
		err = checkAgent(cfg, parsed)
	}
	if err != nil {
		return fail(o, ExitConfig, "%v", err)
	}
	if _, serr := os.Stat(path); serr == nil {
		return fail(o, ExitConfig, "agent %q exists (%s); edit that file, or remove it first", a.Name, path)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fail(o, ExitIO, "%v", err)
	}
	if err := writeAtomic(path, data, 0o644); err != nil {
		return fail(o, ExitIO, "%v", err)
	}
	m := map[string]any{"status": "ok", "added": a.Name, "path": path}
	if len(a.Ask) > 0 {
		m["ask"] = a.Ask // who it will ask, which a ready-made council chose itself
	}
	return outSynced(o, m)
}

// outSynced brings the agents in the coding agents up to date and prints m. The agent file is
// written either way, so a problem there is reported and does not fail the command.
func outSynced(o IO, m map[string]any) int {
	w, skipped, err := syncHosts(o)
	if len(skipped) > 0 {
		m["agents_skipped"] = skipped
	}
	if len(w) > 0 {
		m["hosts"] = w
	}
	if err != nil {
		m["hosts_error"] = err.Error()
	}
	return out(o, m)
}

func agentRemove(h string, args []string, o IO) int {
	if len(args) != 1 {
		return fail(o, ExitUsage, "usage: askx agent remove NAME")
	}
	name := args[0]
	if !agentNameRe.MatchString(name) {
		return fail(o, ExitUsage, "%q is not an agent name", name)
	}
	path := filepath.Join(globalAgentDir(h), name+".md")
	if err := os.Remove(path); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return fail(o, ExitIO, "%v", err)
		}
		cwd, _ := os.Getwd()
		for _, e := range discoverAgents(h, cwd, o.Env) {
			if e.Name == name && e.Source == agentProject {
				return fail(o, ExitConfig, "agent %q is a project agent (%s); it is part of the repository, so remove that file there", name, e.Path)
			}
		}
		return fail(o, ExitConfig, "no global agent %q (askx agent list)", name)
	}
	return outSynced(o, map[string]any{"status": "ok", "removed": name})
}

// exportable are the agents an export writes. Without a directory they are the global agents,
// which any project can call. With a directory they are the agents visible from here, project
// ones included, so a repository can export its own into its own host directory.
func exportable(h, cwd string, env func(string) string, global bool) ([]*Agent, error) {
	var entries []agentEntry
	if global {
		entries = discover([]agentDir{{globalAgentDir(h), agentGlobal}})
	} else {
		entries = discoverAgents(h, cwd, env)
	}
	var agents []*Agent
	for _, e := range entries {
		if !e.Active {
			continue
		}
		if e.Err != nil {
			return nil, fmt.Errorf("agent %q (%s): %v", e.Name, e.Path, e.Err)
		}
		agents = append(agents, e.Agent)
	}
	return agents, nil
}

func agentExport(h string, args []string, o IO) int {
	var dir string
	fs := flag.NewFlagSet("agent export", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&dir, "dir", "", "host agent directory to write into (default: every host found)")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return fail(o, ExitUsage, "%v", err)
	}
	if len(pos) > 0 {
		return fail(o, ExitUsage, "usage: askx agent export [--dir D]")
	}
	cwd, _ := os.Getwd()
	var targets []hostTarget
	if dir != "" {
		targets = []hostTarget{hostTargetFor(absWorkdir(dir, cwd))}
	} else {
		targets = detectedHostTargets(userHome(o.Env))
	}
	agents, err := exportable(h, cwd, o.Env, dir == "")
	if err != nil {
		return fail(o, ExitConfig, "%v", err)
	}
	written, removed := []string{}, []string{}
	for _, t := range targets {
		w, r, err := exportTo(t, agents, nil)
		written, removed = append(written, w...), append(removed, r...)
		if err != nil {
			return fail(o, exportExit(err), "%v", err)
		}
	}
	return out(o, map[string]any{"status": "ok", "exported": written, "removed": removed})
}
