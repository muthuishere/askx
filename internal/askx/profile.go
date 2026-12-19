package askx

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// profileCmd is askx profile list | add NAME | show NAME | remove NAME | test NAME | models NAME.
func profileCmd(args []string, o IO) int {
	h := home(o.Env)
	cfg, err := loadConfig(h)
	if err != nil {
		return fail(o, ExitConfig, "%v", err)
	}
	if len(args) == 0 {
		args = []string{"list"}
	}
	verb, rest := args[0], args[1:]
	switch verb {
	case "list":
		type row struct {
			Name        string   `json:"name"`
			Does        string   `json:"does"`
			Provider    string   `json:"provider"`
			Model       string   `json:"model"`
			Endpoint    string   `json:"endpoint"`
			DefaultFor  []string `json:"default_for"`
			Description string   `json:"description,omitempty"`
			Fallback    []string `json:"fallback,omitempty"`
		}
		rows := []row{}
		for _, n := range cfg.names() {
			p := cfg.Profiles[n]
			rows = append(rows, row{n, p.Does, p.Provider, p.Model, endpointOf(p), cfg.defaultsOf(n), p.Description, p.Fallback})
		}
		return out(o, map[string]any{"status": "ok", "profiles": rows})
	case "add":
		return profileAdd(h, cfg, rest, o)
	case "show", "remove", "test", "models":
		if len(rest) != 1 {
			return fail(o, ExitUsage, "usage: askx profile %s NAME", verb)
		}
		name := rest[0]
		p, ok := cfg.Profiles[name]
		if !ok {
			return fail(o, ExitConfig, "no profile %q (askx profile list)", name)
		}
		switch verb {
		case "show":
			return out(o, map[string]any{"status": "ok", "name": name, "default_for": cfg.defaultsOf(name), "profile": redactProfile(p), "config": configPath(h)})
		case "remove":
			if refs := cfg.references(name); len(refs) > 0 {
				return fail(o, ExitConfig, "profile %q is still used by %s; change those first", name, strings.Join(refs, ", "))
			}
			err := editConfig(h, func(root *yaml.Node) error {
				if ps := mapGet(root, "profiles"); ps != nil {
					mapDel(ps, name)
				}
				return nil
			})
			if err != nil {
				return failEdit(o, err)
			}
			return out(o, map[string]any{"status": "ok", "removed": name})
		case "test":
			return profileTest(h, cfg, name, o)
		default:
			return modelsCmd(name, p, o)
		}
	}
	return fail(o, ExitUsage, "unknown: askx profile %s (list|add|show|remove|test|models)", verb)
}

// failEdit reports an editConfig error: a write that failed is an I/O problem, anything else
// means the change would leave the config invalid.
func failEdit(o IO, err error) int {
	if errors.Is(err, ErrIO) {
		return fail(o, ExitIO, "%v", err)
	}
	return fail(o, ExitConfig, "%v", err)
}

// endpointOf is where a profile's calls go, as one label.
func endpointOf(p *Profile) string {
	if p.URL != "" {
		return p.URL
	}
	return adapterEndpointLabel(backendOf(p, os.Getenv))
}

// defaultsOf lists the types a profile is the default for.
func (c *Config) defaultsOf(name string) []string {
	d := []string{}
	for _, t := range doesValues {
		if c.defaultFor(t) == name {
			d = append(d, t)
		}
	}
	return d
}

// references lists what still points at a profile: a default or another profile's fallback.
func (c *Config) references(name string) []string {
	var refs []string
	for _, t := range doesValues {
		if c.defaultFor(t) == name {
			refs = append(refs, "defaults."+t)
		}
	}
	for _, n := range c.names() {
		for _, fb := range c.Profiles[n].Fallback {
			if fb == name {
				refs = append(refs, "profiles."+n+".fallback")
			}
		}
	}
	return refs
}

// profileAdd is askx profile add NAME with one flag per profile field (spec section 16.2).
func profileAdd(h string, cfg *Config, args []string, o IO) int {
	var p Profile
	var skills, fallback, cmdArgs, envs, budgets multi
	var price string
	fs := flag.NewFlagSet("profile add", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&p.Does, "does", "", "text | image | video | decision")
	fs.StringVar(&p.Provider, "provider", "", "provider")
	fs.StringVar(&p.Model, "model", "", "model id")
	fs.StringVar(&p.URL, "url", "", "base URL")
	fs.StringVar(&p.KeyEnv, "key-env", "", "NAME of the env var holding the key")
	fs.StringVar(&p.MCP, "mcp", "", "path to an mcp.json")
	fs.Var(&skills, "skills", "skills directory (repeatable)")
	fs.StringVar(&p.Tools, "tools", "", "standard | none | freehand | code")
	fs.Var(&budgets, "budget", "tokens (200k) or USD ($0.50); repeatable")
	fs.StringVar(&price, "price", "", "in=3,out=15,cached=0.3 (per 1M tokens) or unit=0.04")
	fs.StringVar(&p.Cost, "cost", "", "tokens charged per image or per second")
	fs.Var(&fallback, "fallback", "profile to try when this one fails (repeatable)")
	fs.StringVar(&p.Timeout, "timeout", "", "duration, e.g. 90s")
	fs.StringVar(&p.Command, "command", "", "executable for provider cli or acp")
	fs.Var(&cmdArgs, "arg", "argument for the command (repeatable)")
	fs.Var(&envs, "env", "K=V for the command's environment (repeatable)")
	fs.StringVar(&p.Description, "description", "", "one line shown in profile list")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return fail(o, ExitUsage, "%v", err)
	}
	if len(pos) != 1 {
		return fail(o, ExitUsage, "usage: askx profile add NAME --does TYPE --provider PROVIDER [flags]")
	}
	name := pos[0]
	if _, exists := cfg.Profiles[name]; exists {
		return fail(o, ExitConfig, "profile %q exists; change it with: askx config set profiles.%s.KEY VALUE", name, name)
	}
	p.Skills, p.Fallback, p.Args = skills, fallback, cmdArgs
	for _, e := range envs {
		k, v, ok := strings.Cut(e, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return fail(o, ExitUsage, "--env takes K=V, not %q", e)
		}
		if p.Env == nil {
			p.Env = map[string]string{}
		}
		p.Env[strings.TrimSpace(k)] = v
	}
	for _, b := range budgets {
		if p.Budget == nil {
			p.Budget = &BudgetLimits{}
		}
		if strings.HasPrefix(b, "$") {
			p.Budget.USD = strings.TrimPrefix(b, "$")
		} else {
			p.Budget.Tokens = b
		}
	}
	if price != "" {
		pr, perr := parsePriceFlag(price)
		if perr != nil {
			return fail(o, ExitUsage, "%v", perr)
		}
		p.Price = pr
	}
	setDefault := false
	err = editConfig(h, func(root *yaml.Node) error {
		ps, err := ensureMap(root, "profiles")
		if err != nil {
			return err
		}
		n, err := profileNode(&p)
		if err != nil {
			return err
		}
		mapSet(ps, name, n)
		if validDoes(p.Does) && cfg.defaultFor(p.Does) == "" {
			ds, err := ensureMap(root, "defaults")
			if err != nil {
				return err
			}
			mapSet(ds, p.Does, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name})
			setDefault = true
		}
		return nil
	})
	if err != nil {
		return failEdit(o, err)
	}
	return out(o, map[string]any{"status": "ok", "name": name, "default": setDefault, "profile": redactProfile(&p)})
}

// parsePriceFlag reads --price: in=3,out=15,cached=0.3 or unit=0.04.
func parsePriceFlag(s string) (*Price, error) {
	var p Price
	for _, kv := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(kv), "=")
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if !ok || err != nil {
			return nil, fmt.Errorf("--price takes in=3,out=15,cached=0.3 or unit=0.04, not %q", s)
		}
		switch strings.TrimSpace(k) {
		case "in":
			p.In = &f
		case "out":
			p.Out = &f
		case "cached":
			p.Cached = &f
		case "unit":
			p.Unit = &f
		default:
			return nil, fmt.Errorf("--price: unknown rate %q (in, out, cached, unit)", k)
		}
	}
	return &p, nil
}

// profileTest is askx profile test NAME: the same checks as doctor for this profile, then one
// tiny live call for a text profile.
func profileTest(h string, cfg *Config, name string, o IO) int {
	p := cfg.Profiles[name]
	lookup := envLookup(o.Env, loadEnvFiles(o.Env))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dc := checkProfile(ctx, name, p, lookup, defaultInitDeps())
	body := map[string]any{"name": name, "does": p.Does, "provider": p.Provider, "checks": dc}
	if !dc.OK {
		body["status"] = "error"
		out(o, body)
		return ExitConfig
	}
	if p.Does == DoesDecision {
		// one question with a plain answer: the call is a decision, so it answers yes, no or
		// unsure, and any of the three says the profile works
		c := &Client{cfg: cfg, base: callOpts{home: h, env: o.Env, stderr: o.Stderr}}
		co := callOpts{
			home: h, env: o.Env, profile: name, decide: true, stderr: o.Stderr,
			prompt: "Is 2 + 2 equal to 4?", budgetTokens: limit{set: true, n: 20000},
		}
		res := c.ask(context.Background(), &co)
		answered := res.ExitCode == ExitOK || res.ExitCode == ExitNo || res.ExitCode == ExitUnsure
		live := map[string]any{"ok": answered, "reply": res.Answer, "model": res.Model,
			"duration_ms": res.DurationMs, "usage": res.Usage, "error": res.Error}
		if d, ok := res.Data.(map[string]any); ok {
			live["calibrated"] = d["calibrated"]
		}
		body["live"] = live
		body["status"] = res.Status
		out(o, body)
		if answered {
			return ExitOK
		}
		return res.ExitCode
	}
	if p.Does != DoesText {
		// an image or a video is paid for, so a test that did not ask would spend money: the profile
		// is checked, and the call that pays for one generation is left to the person (spec 16.0)
		ext := map[string]string{DoesImage: "png", DoesVideo: "mp4"}[p.Does]
		body["status"] = "ok"
		body["live"] = fmt.Sprintf("skipped: a live call of %s %s profile pays for one generation; make it yourself: askx -p %s \"a red square\" -o test.%s",
			article(p.Does), p.Does, name, ext)
		return out(o, body)
	}
	c := &Client{cfg: cfg, base: callOpts{home: h, env: o.Env, stderr: o.Stderr}}
	co := callOpts{
		home: h, env: o.Env, profile: name, tools: ToolsNone, stderr: o.Stderr,
		prompt: "Reply with the single word: ok", budgetTokens: limit{set: true, n: 20000},
	}
	res := c.ask(context.Background(), &co)
	body["live"] = map[string]any{"ok": res.ExitCode == ExitOK, "reply": res.Answer, "model": res.Model,
		"duration_ms": res.DurationMs, "usage": res.Usage, "error": res.Error}
	body["status"] = res.Status
	out(o, body)
	return res.ExitCode
}

// redactProfile hides secret-looking env values in what the commands print; ${VAR} references
// are not secrets and stay visible.
func redactProfile(p *Profile) *Profile {
	if len(p.Env) == 0 {
		return p
	}
	cp := *p
	cp.Env = make(map[string]string, len(p.Env))
	for k, v := range p.Env {
		up := strings.ToUpper(k)
		if v != "" && !strings.Contains(v, "$") && (strings.Contains(up, "KEY") || strings.Contains(up, "TOKEN") || strings.Contains(up, "SECRET") || strings.Contains(up, "PASS")) {
			cp.Env[k] = "[set, hidden]"
		} else {
			cp.Env[k] = v
		}
	}
	return &cp
}

// auditCmd is askx audit [list | show RUN_ID].
func auditCmd(args []string, o IO) int {
	h := home(o.Env)
	if len(args) == 0 {
		args = []string{"list"}
	}
	recs, err := readAudit(h)
	if err != nil {
		return fail(o, ExitIO, "%v", err)
	}
	switch args[0] {
	case "list":
		if len(args) != 1 {
			return fail(o, ExitUsage, "usage: askx audit list")
		}
		if len(recs) > 20 {
			recs = recs[len(recs)-20:]
		}
		if recs == nil {
			recs = []Record{}
		}
		return out(o, map[string]any{"status": "ok", "records": recs})
	case "show":
		if len(args) != 2 {
			return fail(o, ExitUsage, "usage: askx audit show RUN_ID")
		}
		hit := []Record{}
		for _, r := range recs {
			if r.RunID == args[1] || r.CallID == args[1] {
				hit = append(hit, r)
			}
		}
		if len(hit) == 0 {
			return fail(o, ExitError, "no audit record for %q", args[1])
		}
		return out(o, map[string]any{"status": "ok", "run_id": hit[0].RunID, "records": hit})
	}
	return fail(o, ExitUsage, "unknown: askx audit %s (list|show)", args[0])
}
