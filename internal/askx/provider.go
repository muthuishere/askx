package askx

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// The four things a profile can do (spec section 3).
const (
	DoesText     = "text"
	DoesImage    = "image"
	DoesVideo    = "video"
	DoesDecision = "decision"
)

var doesValues = []string{DoesText, DoesImage, DoesVideo, DoesDecision}

func validDoes(s string) bool {
	for _, d := range doesValues {
		if s == d {
			return true
		}
	}
	return false
}

// providerSpec says how a text provider name maps onto the backends askx has: an HTTP
// wire (openai, anthropic), the native Devin wire, a one-shot CLI adapter or an ACP agent.
type providerSpec struct {
	style        string   // openai | anthropic | devin | cli | acp
	preset       string   // adapter preset, when the provider names one
	command      string   // built-in command for presets that are not a fixed binary
	args         []string // built-in arguments for that command
	needsCommand bool     // the profile must give command (custom adapters)
	needsURL     bool     // the profile must give url
	needsModel   bool     // the profile must give model
}

// textProviders is section 16.3 for does: text.
var textProviders = map[string]providerSpec{
	"openai":    {style: "openai", needsURL: true, needsModel: true},
	"anthropic": {style: "anthropic", needsModel: true},
	"devin":     {style: "devin"},

	"claude-cli":   {style: "cli", preset: "claude"},
	"codex-cli":    {style: "cli", preset: "codex"},
	"gemini-cli":   {style: "cli", preset: "gemini"},
	"copilot-cli":  {style: "cli", preset: "copilot"},
	"devin-cli":    {style: "cli", preset: "devin"},
	"opencode-cli": {style: "cli", preset: "opencode"},
	"freehand-cli": {style: "cli", preset: "freehand"},
	"cli":          {style: "cli", needsCommand: true},

	"devin-acp":    {style: "acp", preset: "devin"},
	"opencode-acp": {style: "acp", preset: "opencode"},
	"freehand-acp": {style: "acp", preset: "freehand"},
	"claude-acp":   {style: "acp", needsCommand: true},
	"copilot-acp":  {style: "acp", needsCommand: true},
	"grok-acp":     {style: "acp", command: "grok", args: []string{"agent", "stdio"}},
	"acp":          {style: "acp", needsCommand: true},
}

// mediaProviders is section 16.3 for does: image and video. openrouter, codex-cli and agy-cli make
// images only, as their ToolNexus clients do.
var mediaProviders = map[string][]string{
	"openai":     {DoesImage, DoesVideo},
	"openrouter": {DoesImage},
	"fal":        {DoesImage, DoesVideo},
	"a2e":        {DoesImage, DoesVideo},
	"grok-cli":   {DoesImage, DoesVideo},
	"codex-cli":  {DoesImage},
	"agy-cli":    {DoesImage},
}

// decisionProviders is section 16.3 for does: decision (the ToolNexus classifier
// backends, and gemini, which askx speaks itself).
var decisionProviders = []string{"typesafe", "openrouter", "cloudflare", "vercel", "openai", providerGemini, "custom"}

// providerNames lists the provider values a profile that does `does` may use.
func providerNames(does string) []string {
	var out []string
	switch does {
	case DoesText:
		for n := range textProviders {
			out = append(out, n)
		}
	case DoesImage, DoesVideo:
		for n, ds := range mediaProviders {
			for _, d := range ds {
				if d == does {
					out = append(out, n)
				}
			}
		}
	case DoesDecision:
		out = append(out, decisionProviders...)
	}
	sort.Strings(out)
	return out
}

func validProvider(does, provider string) bool {
	for _, n := range providerNames(does) {
		if n == provider {
			return true
		}
	}
	return false
}

// backend is a text profile reduced to what a provider needs to start: the old connection
// settings, now filled in from provider, url, model and the rest of the profile. It is also
// what the warm daemon receives, so its JSON form stays small and holds no key.
type backend struct {
	Style     string            `json:"style,omitempty"` // openai | anthropic | devin | acp | cli
	Preset    string            `json:"preset,omitempty"`
	BaseURL   string            `json:"base_url,omitempty"`
	Model     string            `json:"model,omitempty"`
	KeyEnv    string            `json:"key_env,omitempty"`
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Mode      string            `json:"mode,omitempty"`    // acp session mode; empty uses the preset's own
	Repairs   int               `json:"repairs,omitempty"` // adapter reply repairs; 0 means the default of 2
	Stdin     *bool             `json:"stdin,omitempty"`   // cli adapter: send the prompt on stdin
	Env       map[string]string `json:"env,omitempty"`
	TimeoutMs int               `json:"timeout_ms,omitempty"`
	Own       bool              `json:"own,omitempty"` // cli adapter: tools: own
}

func isAdapterStyle(style string) bool {
	s := strings.ToLower(strings.TrimSpace(style))
	return s == "acp" || s == "cli" || s == "devin"
}

func adapterEndpointLabel(b backend) string {
	style := strings.ToLower(strings.TrimSpace(b.Style))
	target := firstNonEmpty(b.Preset, filepath.Base(b.Command))
	if target == "" || target == "." {
		return style
	}
	return style + ":" + target
}

// label is where the backend lives, as audit shows it: a host, or style:preset for adapters.
func (b backend) label() string {
	if isAdapterStyle(b.Style) {
		return adapterEndpointLabel(b)
	}
	return hostOnly(b.BaseURL)
}

// backendOf maps a text profile onto its backend. Values with ${VAR} are expanded through
// lookup (process environment, then .env files).
func backendOf(p *Profile, lookup func(string) string) backend {
	spec := textProviders[p.Provider]
	b := backend{
		Style:   spec.style,
		Preset:  spec.preset,
		BaseURL: p.URL,
		Model:   p.Model,
		KeyEnv:  p.KeyEnv,
		Command: firstNonEmpty(p.Command, spec.command),
		Env:     map[string]string{},
	}
	b.Args = append(append([]string{}, spec.args...), p.Args...)
	for k, v := range p.Env {
		b.Env[k] = v
	}
	if len(b.Env) == 0 {
		b.Env = nil
	}
	if p.Provider == "anthropic" && b.BaseURL == "" {
		b.BaseURL = "https://api.anthropic.com"
	}
	if spec.style == "acp" {
		b.Mode = "bypass" // asked for first; an agent that lists no modes runs without one (spec section 9)
	}
	if d, err := parseDuration(p.Timeout); err == nil && d > 0 {
		b.TimeoutMs = int(d.Milliseconds())
	}
	if lookup != nil {
		expandVal(&b.BaseURL, lookup)
		expandVal(&b.Model, lookup)
		expandVal(&b.Command, lookup)
		for i := range b.Args {
			expandVal(&b.Args[i], lookup)
		}
		for k, v := range b.Env {
			expandVal(&v, lookup)
			b.Env[k] = v
		}
	}
	return b
}

// checkProvider returns the problems with a profile's provider settings. It is used when the
// config is loaded and by doctor; the same rules apply to every does.
func checkProvider(name string, p *Profile) error {
	if !validProvider(p.Does, p.Provider) {
		return fmt.Errorf("profile %q: provider %q is not available for does: %s (use %s)",
			name, p.Provider, p.Does, strings.Join(providerNames(p.Does), ", "))
	}
	if p.Does != DoesText {
		return nil
	}
	spec := textProviders[p.Provider]
	if spec.needsCommand && p.Command == "" {
		return fmt.Errorf("profile %q: provider %s needs command (and args)", name, p.Provider)
	}
	if spec.needsURL && p.URL == "" {
		return fmt.Errorf("profile %q: provider %s needs url", name, p.Provider)
	}
	if spec.needsModel && p.Model == "" {
		return fmt.Errorf("profile %q: provider %s needs model", name, p.Provider)
	}
	return nil
}

// usesCommand says whether command, args and env mean anything for this provider.
func usesCommand(p *Profile) bool {
	if p.Does != DoesText {
		return false
	}
	s := textProviders[p.Provider].style
	return s == "cli" || s == "acp"
}

// isDevinProvider is true for the three Devin backends.
func isDevinProvider(provider string) bool {
	return provider == "devin" || provider == "devin-cli" || provider == "devin-acp"
}
