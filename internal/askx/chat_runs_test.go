package askx

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

func TestRuns_AreReadFromTheProviderTheCommandAndTheURL(t *testing.T) {
	env := func(k string) string {
		return map[string]string{"GATE": "https://openrouter.ai/api/v1", "BIN": "/opt/x"}[k]
	}
	for _, c := range []struct {
		p         Profile
		key, name string
	}{
		{Profile{Provider: "claude-cli"}, "claude", "Claude Code"},
		{Profile{Provider: "claude-acp", Command: "npx"}, "claude", "Claude Code"},
		{Profile{Provider: "codex-cli"}, "codex", "Codex"},
		{Profile{Provider: "copilot-cli"}, "copilot", "GitHub Copilot"},
		{Profile{Provider: "devin"}, "devin", "Devin"},
		{Profile{Provider: "devin-acp"}, "devin", "Devin"},
		{Profile{Provider: "opencode-acp"}, "opencode", "OpenCode"},
		{Profile{Provider: "grok-acp"}, "grok", "Grok"},
		{Profile{Provider: "grok-cli", Does: DoesImage}, "grok", "Grok"},
		{Profile{Provider: "gemini-cli"}, "gemini", "Gemini"},
		{Profile{Provider: "agy-cli", Does: DoesImage}, "antigravity", "Antigravity"},
		{Profile{Provider: "freehand-acp"}, "freehand", "Freehand"},

		{Profile{Provider: "cli", Command: "claude"}, "claude", "Claude Code"},
		{Profile{Provider: "cli", Command: "/usr/local/bin/codex"}, "codex", "Codex"},
		{Profile{Provider: "cli", Command: "$BIN/grok"}, "grok", "Grok"},
		{Profile{Provider: "cli", Command: `C:\Tools\Agy.EXE`}, "antigravity", "Antigravity"},
		{Profile{Provider: "acp", Command: "gemini"}, "gemini", "Gemini"},
		{Profile{Provider: "acp", Command: "opencode"}, "opencode", "OpenCode"},
		{Profile{Provider: "cli", Command: "/home/me/claude/muse"}, "", "muse"},
		{Profile{Provider: "cli", Command: "openrouter"}, "", "openrouter"}, // a command is not a service
		{Profile{Provider: "cli", Command: "sh", Args: []string{"-c", "claude -p"}}, "", "sh"},
		{Profile{Provider: "cli"}, "", "Unknown"},

		{Profile{Provider: "openai", URL: "https://api.openai.com/v1"}, "openai", "OpenAI"},
		{Profile{Provider: "openai", Does: DoesImage}, "openai", "OpenAI"},
		{Profile{Provider: "anthropic"}, "anthropic", "Anthropic"},
		{Profile{Provider: "openai", URL: "https://openrouter.ai/api/v1"}, "openrouter", "OpenRouter"},
		{Profile{Provider: "anthropic", URL: "$GATE"}, "openrouter", "OpenRouter"},
		{Profile{Provider: "openai", URL: "https://gateway.ai.cloudflare.com/v1/x"}, "cloudflare", "Cloudflare"},
		{Profile{Provider: "openai", URL: "https://generativelanguage.googleapis.com/v1beta/openai"}, "gemini", "Gemini"},
		{Profile{Provider: "openai", URL: "http://127.0.0.1:11434/v1", Model: "claude-gpt"}, "", "Local server"},
		{Profile{Provider: "openai", URL: "http://localhost:1234/v1"}, "", "Local server"},
		{Profile{Provider: "openai", URL: "http://192.168.1.5:8000/v1"}, "", "192.168.1.5"},
		{Profile{Provider: "openai", URL: "https://api.openai.com.example.net/v1"}, "", "api.openai.com.example.net"},
		{Profile{Provider: "openai", URL: "https://notopenai.com/v1"}, "", "notopenai.com"},
		{Profile{Provider: "openai", URL: "$NOT_SET"}, "", "Unknown"},
		{Profile{Provider: "a2e", Does: DoesVideo}, "a2e", "A2E"},
	} {
		if got := runsOf(&c.p, env); got != (runsOn{c.key, c.name}) {
			t.Errorf("%s %s %s: %+v, want %s %q", c.p.Provider, c.p.Command, c.p.URL, got, c.key, c.name)
		}
	}
	for p := range textProviders { // a new provider has to be given its place
		o := runsOf(&Profile{Provider: p}, env)
		if p != "cli" && p != "acp" && p != "openai" && o.Key == "" {
			t.Errorf("provider %s runs on nothing known", p)
		}
	}
	if v := (runsOn{"claude", "Claude Code"}).view(); *v != (runsView{Tile: "Cl", Name: "Claude Code"}) {
		t.Errorf("%+v", v)
	}
	if v := (runsOn{"devin", "Devin"}).view(); *v != (runsView{Logo: "devin", Name: "Devin"}) {
		t.Errorf("%+v", v)
	}
	if v := (runsOn{"", "muse"}).view(); *v != (runsView{Logo: "unknown", Name: "muse"}) {
		t.Errorf("%+v", v)
	}
}

// Every product askx knows can be told apart without its logo: by letters no other has, in a colour no
// other has, readable on a light and a dark page.
func TestRuns_LettersOfKnownProducts(t *testing.T) {
	css, _ := chatWeb.ReadFile("chatweb/app.css")
	record, _ := os.ReadFile("chat_logos.md")
	known := map[string]string{}
	for _, m := range []map[string]runsOn{runsProviders, runsCommands, runsHosts} {
		for _, o := range m {
			known[o.Key] = o.Name
		}
	}
	letters, hues := map[string]string{}, map[string]string{}
	for key, name := range known {
		v := (runsOn{key, name}).view()
		if v.Logo == "unknown" || (v.Logo == "") == (v.Tile == "") {
			t.Errorf("%s: %+v", name, v)
		}
		if v.Tile == "" {
			continue
		}
		if was := letters[strings.ToLower(v.Tile)]; was != "" || len(v.Tile) != 2 {
			t.Errorf("%s and %s are both %q", name, was, v.Tile)
		}
		letters[strings.ToLower(v.Tile)] = name
		m := regexp.MustCompile(`\[data-tile=` + v.Tile + `\]\{--h:(\d+)\}`).FindSubmatch(css)
		if m == nil {
			t.Errorf("%s has no colour", name)
			continue
		}
		if was := hues[string(m[1])]; was != "" {
			t.Errorf("%s and %s have one colour", name, was)
		}
		hues[string(m[1])] = name
		h, _ := strconv.ParseFloat(string(m[1]), 64)
		for _, l := range [][2]float64{{.88, .24}, {.27, .88}} { // .tile in app.css
			if c := contrast(luminance(h, .35, l[0]), luminance(h, .45, l[1])); c < 4.5 {
				t.Errorf("%s: contrast %.1f", name, c)
			}
		}
		if !strings.Contains(string(record), "| "+v.Tile+" | "+name+" |") {
			t.Errorf("%s is not in chat_logos.md", name)
		}
	}
	if !strings.Contains(string(css), "color:hsl(var(--h) 45% var(--tf))!important") {
		t.Error("a list the tile stands in can give it another colour than was checked")
	}
	if len(letters) != len(runsTiles) || !strings.Contains(string(css), "--tb:88%;--tf:24%") || !strings.Contains(string(css), "--tb:27%;--tf:88%") {
		t.Errorf("%d of %d tiles are used, or the shades are others than were checked", len(letters), len(runsTiles))
	}
}

func contrast(a, b float64) float64 { return (max(a, b) + .05) / (min(a, b) + .05) }

// luminance is the WCAG relative luminance of an hsl colour.
func luminance(h, s, l float64) float64 {
	part := func(n float64) float64 {
		k := math.Mod(n+h/30, 12)
		c := l - s*min(l, 1-l)*max(-1, min(k-3, 9-k, 1))
		if c <= .04045 {
			return c / 12.92
		}
		return math.Pow((c+.055)/1.055, 2.4)
	}
	return .2126*part(0) + .7152*part(8) + .0722*part(4)
}

// A logo is a picture and nothing else, and each has a file for a light and a dark page and a line
// on where it comes from.
func TestRuns_LogoFiles(t *testing.T) {
	record, err := os.ReadFile("chat_logos.md")
	if err != nil {
		t.Fatal(err)
	}
	sh, err := chatShell()
	if err != nil {
		t.Fatal(err)
	}
	active := regexp.MustCompile(`(?i)<(script|foreignObject|image|use|style|a)\b|\son\w+=|href=|url\(\s*['"]?[^#'")]|<!`)
	name := map[string]string{"unknown": "logo-unknown"}
	for _, o := range runsProviders {
		name[o.Key] = o.Name
	}
	for _, o := range runsHosts {
		name[o.Key] = o.Name
	}
	n := 0
	for f, s := range sh {
		if !strings.HasPrefix(f, "logo-") {
			continue
		}
		n++
		key, theme, _ := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(f, "logo-"), ".svg"), "-")
		other := logoFile(key, map[string]string{"light": "dark", "dark": "light"}[theme])
		if _, ok := sh[other]; !ok || s.mime != "image/svg+xml" || active.Match(s.data) || len(s.data) > 8000 {
			t.Errorf("%s: %s, %d bytes, with %s: %v", f, s.mime, len(s.data), other, ok)
		}
		if name[key] == "" || key != "unknown" && !strings.Contains(string(record), "\n| "+name[key]+" | `") {
			t.Errorf("%s has no row in chat_logos.md or no product", f)
		}
		if !strings.Contains(string(sh["sw.js"].data), "'/chat/"+f+"'") {
			t.Errorf("the service worker does not keep %s", f)
		}
	}
	if n < 2 {
		t.Error("no logos")
	}
}

// An answer says what gave it: the fallback when that answered, and the same after the profile was edited.
func TestChat_AnAnswerKeepsWhatItRanOn(t *testing.T) {
	needsShell(t)
	e := newEnv(t)
	bin := filepath.Join(t.TempDir(), "codex")
	os.WriteFile(bin, []byte("#!/bin/sh\ncat >/dev/null; echo '<openai_response>{\"role\":\"assistant\",\"content\":\"HI\"}</openai_response>'\n"), 0o755)
	e.mockOpts("claude", testkit.OpenAI, "fallback: [b]", testkit.Turn{Status: 401, Error: "bad key"})
	e.profile("b", fmt.Sprintf("{does: text, provider: cli, tools: none, command: %s}", bin))
	p := e.chat().signIn()
	id := p.start("profile", "claude", "q")
	v := p.until(id, turnDone)
	if r := v.end().Runs; r == nil || r.Name != "Codex" {
		t.Fatalf("the fallback answered: %+v", r)
	}
	if v.Runs == nil || v.Runs.Name != "Local server" || v.Runs.Logo != "unknown" { // who is asked next, whatever its name says
		t.Errorf("%+v", v.Runs)
	}
	e.profile("b", "{does: text, provider: opencode-cli}")
	p.must("chats/"+id+"/rename", map[string]any{"title": "x"})
	if r := p.until(id, turnDone).end().Runs; r.Name != "Codex" {
		t.Errorf("an edited profile changed an old answer: %+v", r)
	}
	b, _ := os.ReadFile(filepath.Join(chatDir(e.home, id), "chat.json"))
	var rec chatRecord
	if err := json.Unmarshal(b, &rec); err != nil || rec.Turns[0].Runs != onCodex {
		t.Errorf("%v %+v", err, rec.Turns[0].Runs)
	}
	var st struct{ Choices []chatChoice }
	json.Unmarshal([]byte(p.do("GET", "/chat/api/state", nil, nil).body), &st)
	for _, c := range st.Choices {
		if want := map[string]string{"claude": "Local server", "b": "OpenCode"}[c.Name]; c.Runs == nil || c.Runs.Name != want {
			t.Errorf("%s: %+v, want %s", c.Name, c.Runs, want)
		}
	}
}

func TestChat_CouncilMembersSayWhatTheyRanOn(t *testing.T) {
	needsShell(t)
	e := newEnv(t)
	bin := filepath.Join(t.TempDir(), "muse")
	os.WriteFile(bin, []byte("#!/bin/sh\ncat >/dev/null; echo '<openai_response>{\"role\":\"assistant\",\"content\":\"M\"}</openai_response>'\n"), 0o755)
	e.mock("m", testkit.OpenAI, say("ONE"), say("SETTLED"))
	e.profile("x", fmt.Sprintf("{does: text, provider: cli, tools: none, command: %s}", bin))
	e.globalAgent("board", "---\ndoes: text\ndescription: two\nprofile: m\nask: [m, x]\n---\n")
	p := e.chat().signIn()
	tv := p.until(p.start("agent", "board", "q"), turnDone).end()
	if len(tv.Council) != 2 || tv.Council[0].Runs == nil || tv.Council[0].Runs.Name != "Local server" || tv.Council[1].Runs == nil || *tv.Council[1].Runs != (runsView{Logo: "unknown", Name: "muse"}) {
		t.Errorf("%+v", tv.Council)
	}
}
