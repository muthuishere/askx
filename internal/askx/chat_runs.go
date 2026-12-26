package askx

import (
	"net"
	"net/url"
	"strings"
)

// What a profile runs on, for the logo and the name next to an agent in the chat page. It is read
// from the profile's provider, command and url. The name of an agent or a profile and the text of a
// model say nothing about it.

// runsOn is a product: Key finds its logo, Name is what a person reads. Key is empty for one askx
// does not know. A turn keeps the one that answered it.
type runsOn struct {
	Key  string `json:"key,omitempty"`
	Name string `json:"name"`
}

// runsTiles are the letters askx draws for a product it knows and has no logo of (chat_logos.md). They
// are in no vendor's shape, colour or type. The colour of each is in app.css.
var runsTiles = map[string]string{
	"claude": "Cl", "codex": "Cx", "copilot": "Co", "gemini": "Ge", "antigravity": "Ag", "grok": "Gr", "freehand": "Fr",
	"openai": "OA", "anthropic": "An", "xai": "xA", "cloudflare": "Cf", "groq": "Gq", "vercel": "Ve", "deepseek": "DS", "mistral": "Mi",
	"fal": "fa", "a2e": "A2",
}

// view is what the page is given: the logo there is a file for, else the letters of a product askx
// knows, else the one icon for the rest.
func (o runsOn) view() *runsView {
	if o.Name == "" { // a turn from before askx kept it
		return nil
	}
	if o.Key != "" {
		if _, err := chatWeb.Open("chatweb/" + logoFile(o.Key, "light")); err == nil {
			return &runsView{Logo: o.Key, Name: o.Name}
		}
		if t := runsTiles[o.Key]; t != "" {
			return &runsView{Tile: t, Name: o.Name}
		}
	}
	return &runsView{Logo: "unknown", Name: o.Name}
}

type runsView struct {
	Logo string `json:"logo,omitempty"` // a file, or
	Tile string `json:"tile,omitempty"` // two letters
	Name string `json:"name"`
}

func logoFile(key, theme string) string { return "logo-" + key + "-" + theme + ".svg" }

var (
	onClaude   = runsOn{"claude", "Claude Code"}
	onCodex    = runsOn{"codex", "Codex"}
	onCopilot  = runsOn{"copilot", "GitHub Copilot"}
	onDevin    = runsOn{"devin", "Devin"}
	onOpenCode = runsOn{"opencode", "OpenCode"}
	onGrok     = runsOn{"grok", "Grok"}
	onGemini   = runsOn{"gemini", "Gemini"}
	onAgy      = runsOn{"antigravity", "Antigravity"}
	onFreehand = runsOn{"freehand", "Freehand"}
)

// runsProviders are the providers that name one program.
var runsProviders = map[string]runsOn{
	"claude-cli": onClaude, "claude-acp": onClaude, "codex-cli": onCodex,
	"copilot-cli": onCopilot, "copilot-acp": onCopilot,
	"devin": onDevin, "devin-cli": onDevin, "devin-acp": onDevin,
	"opencode-cli": onOpenCode, "opencode-acp": onOpenCode,
	"grok-cli": onGrok, "grok-acp": onGrok, "gemini-cli": onGemini, "agy-cli": onAgy,
	"freehand-cli": onFreehand, "freehand-acp": onFreehand,
}

// runsCommands are the programs of the providers cli and acp, by the last part of the command.
var runsCommands = map[string]runsOn{
	"claude": onClaude, "claude-code-acp": onClaude, "claude-agent-acp": onClaude,
	"codex": onCodex, "codex-acp": onCodex, "copilot": onCopilot, "devin": onDevin, "opencode": onOpenCode,
	"grok": onGrok, "gemini": onGemini, "agy": onAgy, "freehand": onFreehand,
}

// runsAPIs are the providers that are an API, when the profile names no url.
var runsAPIs = map[string]string{
	"openai": "api.openai.com", "anthropic": "api.anthropic.com", "openrouter": "openrouter.ai",
	"fal": "fal.ai", "a2e": "a2e.ai", providerGemini: "generativelanguage.googleapis.com",
}

// runsHosts are the services behind an address; a name under one of them counts as well.
var runsHosts = map[string]runsOn{
	"openai.com": {"openai", "OpenAI"}, "anthropic.com": {"anthropic", "Anthropic"},
	"openrouter.ai": {"openrouter", "OpenRouter"}, "cloudflare.com": {"cloudflare", "Cloudflare"},
	"generativelanguage.googleapis.com": {"gemini", "Gemini"}, "x.ai": {"xai", "xAI"},
	"groq.com": {"groq", "Groq"}, "mistral.ai": {"mistral", "Mistral"}, "deepseek.com": {"deepseek", "DeepSeek"},
	"ai-gateway.vercel.sh": {"vercel", "Vercel AI Gateway"}, "fal.ai": {"fal", "fal"}, "a2e.ai": {"a2e", "A2E"},
}

// runsOf says what a profile runs on. env gives the variables its url and command may hold.
func runsOf(p *Profile, env func(string) string) runsOn {
	if o, ok := runsProviders[p.Provider]; ok {
		return o
	}
	if p.Provider == "cli" || p.Provider == "acp" {
		cmd := p.Command
		expandVal(&cmd, env)
		cmd = strings.TrimSpace(cmd[strings.LastIndexAny(cmd, "/\\")+1:])
		for _, ext := range []string{".exe", ".cmd", ".bat"} {
			if n := len(cmd) - len(ext); n > 0 && strings.EqualFold(cmd[n:], ext) {
				cmd = cmd[:n]
			}
		}
		if o, ok := runsCommands[strings.ToLower(cmd)]; ok {
			return o
		}
		return runsOn{Name: firstNonEmpty(cmd, "Unknown")}
	}
	host := runsAPIs[p.Provider]
	if p.URL != "" { // it speaks the API of the provider, which does not make it that provider
		addr := p.URL
		expandVal(&addr, env)
		host = ""
		if u, err := url.Parse(strings.TrimSpace(addr)); err == nil {
			host = strings.ToLower(u.Hostname())
		}
	}
	for at := host; at != ""; {
		if o, ok := runsHosts[at]; ok {
			return o
		}
		_, at, _ = strings.Cut(at, ".")
	}
	if ip := net.ParseIP(host); host == "localhost" || ip != nil && ip.IsLoopback() {
		host = "Local server"
	}
	return runsOn{Name: firstNonEmpty(host, "Unknown")}
}
