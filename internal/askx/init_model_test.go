package askx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"gopkg.in/yaml.v3"
)

// askx init is held to rules, not to examples. initWorld is a machine: what is installed, what
// answers and what is on disk. mustInit runs init twice in it and checks every rule below. The rules
// are checked in every state of a small machine (TestInit_EveryStateOfASmallMachine), after random
// histories (TestInit_AfterAnyHistory) and in the states a fuzzer looks for (FuzzInit).
//
//	twice     a second run changes no file, not even its time, and adds and fixes nothing
//	keeps     a profile the person wrote is as it was, but for a fallback that leads nowhere
//	choice    a default that works stays
//	usable    when a text profile answers, a call without -p has one to use
//	hosts     every coding agent has the skill and the working agents, whatever is broken beside them
//	hands off a config init cannot put right is not touched
//	clean     no temporary file is left
type initWorld struct {
	t      *testing.T
	home   string // HOME; askx lives in home/ax
	on     map[string]bool
	broken map[string]bool // profiles whose test call fails
	log    []string        // how it came to be, for a failure
}

func newInitWorld(t *testing.T) *initWorld {
	w := &initWorld{t: t, home: t.TempDir(), on: map[string]bool{}, broken: map[string]bool{}}
	if err := os.MkdirAll(w.askx(), 0o700); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *initWorld) askx() string { return filepath.Join(w.home, "ax") }

func (w *initWorld) fatalf(format string, args ...any) {
	w.t.Helper()
	cfg, _ := os.ReadFile(configPath(w.askx()))
	w.t.Fatalf("%s\nhistory: %s\non: %v, not answering: %v\naskx.yaml:\n%s", fmt.Sprintf(format, args...), strings.Join(w.log, " > "), w.on, w.broken, cfg)
}

func (w *initWorld) write(rel, text string) {
	p := filepath.Join(w.home, rel)
	if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(text), 0o600)); err != nil {
		w.t.Fatal(err)
	}
}

func (w *initWorld) deps() initDeps {
	return initDeps{
		ollamaURL: "http://ollama/v1", localURL: "http://local/v1", hosts: installHosts,
		lookPath: func(bin string) (string, error) {
			if w.on[bin] {
				return "/bin/" + bin, nil
			}
			return "", fs.ErrNotExist
		},
		probeModels: func(_ context.Context, url string) ([]string, error) {
			if w.on[strings.TrimSuffix(strings.TrimPrefix(url, "http://"), "/v1")] {
				return []string{"m1"}, nil
			}
			return nil, errors.New("refused")
		},
		try: func(_ IO, ps map[string]*Profile, _ []string) (map[string]liveResult, error) {
			res := map[string]liveResult{}
			for n := range ps {
				res[n] = liveResult{OK: !w.broken[n], Error: "no answer"}
			}
			return res, nil
		},
	}
}

func (w *initWorld) init() (map[string]any, int) {
	vars := map[string]string{"HOME": w.home, "USERPROFILE": w.home, "ASKX_HOME": w.askx()}
	for name, key := range map[string]string{"gemini-key": geminiKeyEnv, "openai-key": "OPENAI_API_KEY"} {
		if w.on[name] {
			vars[key] = "x"
		}
	}
	o, so, _ := ioFor(vars)
	code := runInit(o, w.deps())
	var m map[string]any
	if err := json.Unmarshal(so.Bytes(), &m); err != nil {
		w.fatalf("init must print one object: %q", so)
	}
	return m, code
}

// disk is every file under home, with its content, mode and time.
func (w *initWorld) disk() map[string]string {
	all := map[string]string{}
	err := filepath.WalkDir(w.home, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		all[strings.TrimPrefix(p, w.home)] = fmt.Sprintf("%v %v %s", st.Mode(), st.ModTime().UnixNano(), b)
		return err
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return all
}

// written is the config as the file has it, valid or not; nil when it is not YAML of that shape.
func (w *initWorld) written() *Config {
	b, err := os.ReadFile(configPath(w.askx()))
	c := &Config{}
	if err != nil {
		return c
	}
	if yaml.Unmarshal(b, c) != nil {
		return nil
	}
	return c
}

var initHosts = map[string]string{".claude": "agents/askx-%s.md", ".codex": "agents/askx-%s.toml", ".config/opencode": "agent/askx-%s.md"}

// mustInit runs init and checks the rules. fixable is false for a config init has to refuse.
func (w *initWorld) mustInit(fixable bool) {
	w.t.Helper()
	w.log = append(w.log, "init")
	was, before := w.written(), w.disk()
	m, code := w.init()
	after := w.disk()

	if !fixable {
		if cfg := "/ax/" + configFile; code != ExitConfig || before[cfg] != after[cfg] {
			w.fatalf("hands off: exit %d, %v", code, m)
		}
		return
	}
	if code != ExitOK {
		w.fatalf("exit %d: %v", code, m)
	}
	cfg, err := loadConfig(w.askx())
	if err != nil {
		w.fatalf("init left a config that does not load: %v", err)
	}
	for p, f := range after {
		if strings.HasSuffix(p, ".tmp") {
			w.fatalf("clean: %s was left", p)
		}
		if runtime.GOOS != "windows" && strings.HasSuffix(p, "/"+configFile) && !strings.HasPrefix(f, "-rw------- ") {
			w.fatalf("askx.yaml can be read by others: %.12s", f)
		}
	}

	does := func(n string) string {
		if p := was.Profiles[strings.TrimSpace(n)]; p != nil {
			return p.Does
		}
		return ""
	}
	starter := was.Profiles["local"] != nil && sameProfile(was.Profiles["local"], starterProfile())
	for n, p := range was.Profiles {
		if n == "local" && starter {
			continue
		}
		got := cfg.Profiles[n]
		if got == nil {
			w.fatalf("keeps: profile %s is gone", n)
		}
		want := *p
		want.Fallback = slices.DeleteFunc(slices.Clone(p.Fallback), func(f string) bool { return does(f) != p.Does })
		if gave := *got; !sameProfile(&gave, &want) { // init may complete a profile that is its own
			gave.Fallback, want.Fallback = nil, nil
			if (n != "devin" && n != "devin-cli") || !sameProfile(&gave, &want) || len(got.Fallback) < len(p.Fallback) {
				w.fatalf("keeps: profile %s was %+v and is %+v", n, *p, *got)
			}
		}
	}
	for _, d := range []string{DoesText, DoesImage, DoesVideo, DoesDecision} {
		old := was.defaultFor(d)
		works := does(old) == d || d == DoesDecision && does(old) == DoesText
		if old != "" && works && !(old == "local" && d == DoesText && starter) && cfg.defaultFor(d) != old {
			w.fatalf("choice: the %s default was %s and is %q", d, old, cfg.defaultFor(d))
		}
	}
	answers := false
	for n, p := range cfg.Profiles {
		answers = answers || p.Does == DoesText && was.Profiles[n] == nil && !sameProfile(p, starterProfile())
	}
	if def := cfg.Profiles[cfg.Defaults.Text]; answers && (def == nil || sameProfile(def, starterProfile())) {
		w.fatalf("usable: a text profile was added and the default is %q", cfg.Defaults.Text)
	}

	for host, agent := range initHosts {
		if !w.on[host] {
			continue
		}
		if b, _ := os.ReadFile(filepath.Join(w.home, host, "skills", "askx", "SKILL.md")); string(b) != skillText {
			w.fatalf("hosts: %s does not have the skill: %v", host, m)
		}
		for _, name := range []string{"good", "bad"} {
			src, err := os.ReadFile(filepath.Join(w.askx(), "agents", name+".md"))
			works := err == nil && string(src) == goodAgent
			_, xerr := os.Stat(filepath.Join(w.home, host, fmt.Sprintf(agent, name)))
			switch {
			case works && xerr != nil:
				w.fatalf("hosts: %s does not have agent %s: %v", host, name, m)
			case err == nil && !works && before["/"+host+"/"+fmt.Sprintf(agent, name)] != "" && xerr != nil:
				w.fatalf("hosts: %s lost agent %s, which is broken and not gone", host, name)
			case err != nil && xerr == nil:
				w.fatalf("hosts: %s still has agent %s, which is gone", host, name)
			}
			if skipped, _ := m["agents_skipped"].(map[string]any); err == nil && !works && skipped[name] == nil {
				w.fatalf("a broken agent must be named: %v", m)
			}
		}
	}

	m2, code := w.init()
	if again := w.disk(); !mapsEqual(after, again) {
		w.fatalf("twice: the second run changed %v", changed(after, again))
	}
	if code != ExitOK || len(m2["added"].([]any)) != 0 || m2["fixed"] != nil {
		w.fatalf("twice: the second run did something: exit %d %v", code, m2)
	}
}

func changed(a, b map[string]string) (names []string) {
	for p := range a {
		if a[p] != b[p] {
			names = append(names, p)
		}
	}
	for p := range b {
		if _, ok := a[p]; !ok {
			names = append(names, "+"+p)
		}
	}
	return names
}

func mapsEqual(a, b map[string]string) bool { return len(changed(a, b)) == 0 }

const (
	goodAgent = "---\ndoes: text\ndescription: d\n---\nx\n"
	badAgent  = "no frontmatter\n"
)

// initConfigs are the configs init can meet. The layout and the comments are on purpose: a run with
// nothing to do must leave them.
var initConfigs = []struct {
	name, text string
	fixable    bool
}{
	{"none", "", true},
	{"empty", "\n", true},
	{"null profiles", "profiles:\n", true},
	{"theirs", "# mine\ndefaults:   {text: mine}\nprofiles:\n    mine: {does: text,   provider: openai, url: 'http://x/v1', model: m} # keep\n", true},
	{"no default", "profiles:\n  mine: {does: text, provider: openai, url: 'http://x/v1', model: m}\n", true},
	{"dead default", "defaults: {text: gone, decision: mine}\nprofiles:\n  mine: {does: text, provider: openai, url: 'http://x/v1', model: m}\n", true},
	{"dead fallback", "defaults: {text: mine}\nprofiles:\n  mine: {does: text, provider: openai, url: 'http://x/v1', model: m, fallback: [gone, pic]}\n  pic: {does: image, provider: grok-cli}\n", true},
	{"same names, other work", "profiles:\n  ollama: {does: image, provider: grok-cli}\n  devin-acp: {does: image, provider: grok-cli}\n  gemini-decision: {does: text, provider: openai, url: 'http://x/v1', model: m}\n", true},
	{"unknown key", "defaults: {text: gone}\nnonsense: 1\nprofiles: {}\n", false},
	{"not yaml", "profiles: [\n", false},
}

// Every state of a small machine: what is installed, what answers, the config and the agents. This
// is a proof for these states, all of them, and says nothing about others.
func TestInit_EveryStateOfASmallMachine(t *testing.T) {
	t.Parallel()
	bits := []string{"ollama", "local", "claude", "devin", "gemini-key", "!devin-acp"}
	states := 0
	for _, c := range append(initConfigs, struct {
		name, text string
		fixable    bool
	}{"starter", "starter", true}) {
		for n := range 1 << len(bits) {
			for _, agents := range []string{"", "good", "good bad"} {
				states++
				w := newInitWorld(t)
				w.log = []string{"config: " + c.name, "agents: " + agents}
				w.on[".claude"], w.on[".config/opencode"] = true, true
				for _, h := range []string{".claude", ".config/opencode"} {
					if err := os.MkdirAll(filepath.Join(w.home, h), 0o755); err != nil {
						t.Fatal(err)
					}
				}
				if c.text == "starter" {
					w.init()
				} else if c.text != "" {
					w.write("ax/"+configFile, c.text)
				}
				for i, b := range bits {
					if n&(1<<i) == 0 {
						continue
					}
					if p, ok := strings.CutPrefix(b, "!"); ok {
						w.broken[p] = true
					} else {
						w.on[b] = true
					}
				}
				for _, a := range strings.Fields(agents) {
					w.write("ax/agents/"+a+".md", map[string]string{"good": goodAgent, "bad": badAgent}[a])
				}
				w.mustInit(c.fixable)
				if !c.fixable {
					continue
				}
				// what did not answer the first time does now: the result is that of one good run
				if c.name == "none" && w.broken["devin-acp"] && w.on["devin"] {
					w.broken = map[string]bool{}
					w.mustInit(true)
					clean := newInitWorld(t)
					clean.on = w.on
					clean.init()
					a, b := w.written(), clean.written()
					if len(a.Profiles) != len(b.Profiles) {
						w.fatalf("healed: %v, and one good run gives %v", a.names(), b.names())
					}
					for name, p := range b.Profiles {
						if !sameProfile(p, a.Profiles[name]) {
							w.fatalf("healed: %s is %+v, and one good run gives %+v", name, a.Profiles[name], p)
						}
					}
				}
			}
		}
	}
	t.Logf("%d states", states)
}

// step does one thing to the machine, picked by b, as a person, an update or a crash could.
func (w *initWorld) step(b byte) {
	things := []string{"ollama", "local", "claude", "codex", "devin", "grok", "gemini-key", "openai-key"}
	profiles := []string{"devin", "devin-acp", "devin-cli", "claude-cli", "ollama", "gemini-decision"}
	hosts := []string{".claude", ".codex", ".config/opencode"}
	k := int(b) / 16
	note := func(format string, args ...any) { w.log = append(w.log, fmt.Sprintf(format, args...)) }
	// edit changes the file as an editor does: nothing checks it
	edit := func(what string, fn func(root *yaml.Node)) {
		c := w.written()
		if c == nil {
			return
		}
		b, _ := os.ReadFile(configPath(w.askx()))
		var doc yaml.Node
		if yaml.Unmarshal(b, &doc) != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
			return
		}
		note("%s", what)
		fn(doc.Content[0])
		out, err := yaml.Marshal(&doc)
		if err != nil {
			w.t.Fatal(err)
		}
		w.write("ax/"+configFile, string(out))
	}
	switch b % 16 {
	case 0, 1, 2:
		n := things[k%len(things)]
		w.on[n] = !w.on[n]
		note("%s=%v", n, w.on[n])
	case 3, 4:
		n := profiles[k%len(profiles)]
		w.broken[n] = !w.broken[n]
		note("%s fails=%v", n, w.broken[n])
	case 5:
		h := hosts[k%len(hosts)]
		if err := os.MkdirAll(filepath.Join(w.home, h), 0o755); err != nil {
			w.t.Fatal(err)
		}
		w.on[h] = true
		note("host %s", h)
	case 6:
		w.write("ax/agents/good.md", goodAgent)
		note("agent good")
	case 7:
		w.write("ax/agents/bad.md", []string{badAgent, goodAgent}[k%2])
		note("agent bad, %s", []string{"broken", "mended"}[k%2])
	case 8:
		n := []string{"good", "bad"}[k%2]
		os.Remove(filepath.Join(w.askx(), "agents", n+".md"))
		note("agent %s removed", n)
	case 9: // a write that was cut off, or an old version
		if h := hosts[k%len(hosts)]; w.on[h] {
			w.write(h+"/skills/askx/SKILL.md", skillText[:k*10])
			note("skill of %s cut", h)
		}
	case 10:
		if h := hosts[k%len(hosts)]; w.on[h] {
			os.RemoveAll(filepath.Join(w.home, h, "skills"))
			note("skills of %s deleted", h)
		} else if os.Chmod(configPath(w.askx()), 0o644) == nil {
			note("askx.yaml open to others")
		}
	case 11:
		edit(fmt.Sprintf("profile mine, model %d", k), func(root *yaml.Node) {
			if ps, err := ensureMap(root, "profiles"); err == nil {
				mapSet(ps, "mine", yamlValue(fmt.Sprintf("{does: text, provider: openai, url: 'http://x/v1', model: m%d, fallback: [claude-cli]}", k)))
			}
		})
	case 12:
		n := append(profiles, "mine", "local")[k%8]
		edit("default "+n, func(root *yaml.Node) {
			if ds, err := ensureMap(root, "defaults"); err == nil {
				mapSet(ds, DoesText, yamlValue(n))
			}
		})
	case 13:
		n := append(profiles, "mine", "local")[k%8]
		edit("profile "+n+" deleted by hand", func(root *yaml.Node) {
			if ps, err := ensureMap(root, "profiles"); err == nil {
				mapDel(ps, n)
			}
		})
	case 14:
		n := profiles[k%len(profiles)]
		edit("profile "+n+" edited", func(root *yaml.Node) {
			if ps := mapGet(root, "profiles"); ps != nil && ps.Kind == yaml.MappingNode {
				if p := mapGet(ps, n); p != nil {
					mapSet(p, "description", yamlValue("mine now"))
				}
			}
		})
	case 15:
		w.mustInit(true)
	}
}

func runHistory(t *testing.T, steps []byte) {
	w := newInitWorld(t)
	for _, b := range steps {
		w.step(b)
	}
	w.mustInit(true)
}

// Random histories: tools come and go, calls fail, files are edited, cut off and deleted, and init
// runs at any point. A failure prints the history and the seed.
func TestInit_AfterAnyHistory(t *testing.T) {
	t.Parallel()
	seed := rand.Int63()
	r := rand.New(rand.NewSource(seed))
	defer func() {
		if t.Failed() {
			t.Logf("seed %d", seed)
		}
	}()
	for range 400 {
		steps := make([]byte, 1+r.Intn(40))
		r.Read(steps)
		runHistory(t, steps)
	}
}

// go test ./internal/askx -run '^$' -fuzz FuzzInit
func FuzzInit(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{15, 32, 15})     // the starter, then Claude
	f.Add([]byte{64, 19, 15, 19}) // Devin, whose ACP side answers only the second time
	f.Fuzz(func(t *testing.T, steps []byte) {
		if len(steps) > 60 {
			t.Skip()
		}
		runHistory(t, steps)
	})
}

// An edit reads the file, changes it and writes it: one that starts meanwhile must not undo it.
func TestConfig_EditsAtTheSameTimeAreAllKept(t *testing.T) {
	home := t.TempDir()
	var wg sync.WaitGroup
	for i := range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := editConfig(home, func(root *yaml.Node) error {
				ps, err := ensureMap(root, "profiles")
				if err == nil {
					mapSet(ps, fmt.Sprintf("p%d", i), yamlValue("{does: text, provider: openai, url: 'http://x/v1', model: m}"))
				}
				return err
			})
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if cfg, err := loadConfig(home); err != nil || len(cfg.Profiles) != 30 {
		t.Fatalf("%d of 30 edits are there: %v", len(cfg.Profiles), err)
	}
}

// Two installers, or an installer and a person, can run init at the same moment.
func TestInit_ManyAtOnceEndLikeOne(t *testing.T) {
	t.Parallel()
	for range 20 {
		w := newInitWorld(t)
		for _, n := range []string{"claude", "devin", "gemini-key", ".claude"} {
			w.on[n] = true
		}
		w.write(".claude/x", "")
		w.write("ax/agents/good.md", goodAgent)
		var wg sync.WaitGroup
		codes := make([]int, 8)
		for i := range codes {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, codes[i] = w.init()
			}()
		}
		wg.Wait()
		if slices.Max(codes) != ExitOK {
			w.fatalf("exit codes %v", codes)
		}
		at := w.disk()
		if w.mustInit(true); !mapsEqual(at, w.disk()) {
			w.fatalf("a run after them had something left to do: %v", changed(at, w.disk()))
		}
	}
}
