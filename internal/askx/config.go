package askx

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"gopkg.in/yaml.v3"
)

// Profile is one named completion setup. token may hold a raw value or a
// ${VAR} reference; key_env names an env var. Never both required.
// Style may be "openai" (default), "anthropic", "devin" (native Devin backend), "acp" (ToolNexus ACP child
// process), or "cli" (one-shot custom CLI adapter).
type Profile struct {
	BaseURL         string            `json:"base_url,omitempty" yaml:"base_url,omitempty"`
	Style           string            `json:"style,omitempty" yaml:"style,omitempty"` // openai (default) | anthropic | acp | cli
	Type            string            `json:"type,omitempty" yaml:"type,omitempty"`   // "" (completion profile) | jev (judgement endpoint: use askx jev)
	Model           string            `json:"model,omitempty" yaml:"model,omitempty"`
	Token           string            `json:"token,omitempty" yaml:"token,omitempty"`     // raw or ${VAR}; redacted in output
	KeyEnv          string            `json:"key_env,omitempty" yaml:"key_env,omitempty"` // NAME of the env var holding the key
	Preset          string            `json:"preset,omitempty" yaml:"preset,omitempty"`   // acp: devin|opencode|freehand; cli: claude|devin|opencode|copilot|gemini|freehand
	Command         string            `json:"command,omitempty" yaml:"command,omitempty"` // custom executable (overrides preset binary)
	Args            []string          `json:"args,omitempty" yaml:"args,omitempty"`       // argv template ({{file}}, {{prompt}}) or extra args
	Mode            string            `json:"mode,omitempty" yaml:"mode,omitempty"`       // acp session mode (e.g. bypass) or cli permission mode
	Repairs         int               `json:"repairs,omitempty" yaml:"repairs,omitempty"` // cli adapter repair budget (0 = 2, <0 = off)
	Stdin           *bool             `json:"stdin,omitempty" yaml:"stdin,omitempty"`     // cli adapter: feed prompt on stdin
	Env             map[string]string `json:"env,omitempty" yaml:"env,omitempty"`         // extra env vars for acp/cli child process
	SystemPrompt    string            `json:"system_prompt,omitempty" yaml:"system_prompt,omitempty"`
	MaxTurns        int               `json:"max_turns,omitempty" yaml:"max_turns,omitempty"`
	MaxTokens       int               `json:"max_tokens,omitempty" yaml:"max_tokens,omitempty"`
	MaxTokensBudget int               `json:"max_tokens_budget,omitempty" yaml:"max_tokens_budget,omitempty"`
	MaxCost         float64           `json:"max_cost,omitempty" yaml:"max_cost,omitempty"`
	CostPer1MIn     float64           `json:"cost_per_1m_in,omitempty" yaml:"cost_per_1m_in,omitempty"`
	CostPer1MOut    float64           `json:"cost_per_1m_out,omitempty" yaml:"cost_per_1m_out,omitempty"`
	TimeoutMs       int               `json:"timeout_ms,omitempty" yaml:"timeout_ms,omitempty"`
	Managed         string            `json:"managed,omitempty" yaml:"managed,omitempty"`                     // "auto": created by init or profile sync; sync may prune it
	Soul            string            `json:"soul,omitempty" yaml:"soul,omitempty"`                           // path to a markdown system prompt (relative to askx home)
	CoreTools       string            `json:"coretools,omitempty" yaml:"coretools,omitempty"`                 // toolnexus (default) | freehand | codemode | raw | native
	Tools           *bool             `json:"tools,omitempty" yaml:"tools,omitempty"`                         // nil = on
	Commands        []ToolCommand     `json:"commands,omitempty" yaml:"commands,omitempty"`                   // tools askx serves to a native muse agent
	DisableTools    []string          `json:"disable_tools,omitempty" yaml:"disable_tools,omitempty"`         // final tool names to drop
	AllowOutside    bool              `json:"allow_outside_cwd,omitempty" yaml:"allow_outside_cwd,omitempty"` // write/edit outside cwd
	McpConfig       string            `json:"mcp_config,omitempty" yaml:"mcp_config,omitempty"`               // path to a ToolNexus/agent mcp.json
	SkillsDirs      []string          `json:"skills_dirs,omitempty" yaml:"skills_dirs,omitempty"`
	Audit           *Audit            `json:"audit,omitempty" yaml:"audit,omitempty"`
	Permissions     *Permissions      `json:"permissions,omitempty" yaml:"permissions,omitempty"`
	Fallback        []string          `json:"fallback,omitempty" yaml:"fallback,omitempty"` // ordered fallback profile names
	Description     string            `json:"description,omitempty" yaml:"description,omitempty"`
	WhenToUse       string            `json:"when_to_use,omitempty" yaml:"when_to_use,omitempty"`
	Category        string            `json:"category,omitempty" yaml:"category,omitempty"`
	Tags            []string          `json:"tags,omitempty" yaml:"tags,omitempty"`
	Note            string            `json:"note,omitempty" yaml:"note,omitempty"`
}

// Audit holds the auditor settings of a profile.
type Audit struct {
	Disabled      bool `json:"disabled,omitempty" yaml:"disabled,omitempty"`
	LogContent    bool `json:"log_content,omitempty" yaml:"log_content,omitempty"`
	RetentionDays int  `json:"retention_days,omitempty" yaml:"retention_days,omitempty"`
}

func (p Profile) toolsOn() bool {
	if c := normCore(p); c == CoreRaw || c == CoreNative {
		return false
	}
	return p.Tools == nil || *p.Tools
}

// Permissions is copied from policy.go; yaml tags live on the type there.

// Config is the whole askx config file.
type Config struct {
	DefaultProfile string              `json:"default_profile" yaml:"default_profile"`
	Profiles       map[string]*Profile `json:"profiles" yaml:"profiles"`
}

// endpointAlias lets profiles.yaml accept endpoint: (for base_url:),
// kind: (for style:), and permission_mode:/permissionMode: (for mode:).
type endpointAlias Profile

func (p *Profile) UnmarshalYAML(unmarshal func(any) error) error {
	var a struct {
		endpointAlias  `yaml:",inline"`
		Endpoint       string `yaml:"endpoint"`
		Kind           string `yaml:"kind"`
		PermissionMode string `yaml:"permission_mode"`
		PermModeCamel  string `yaml:"permissionMode"`
	}
	a.endpointAlias = endpointAlias(*p)
	if err := unmarshal(&a); err != nil {
		return err
	}
	if a.Endpoint != "" && a.BaseURL == "" {
		a.BaseURL = a.Endpoint
	}
	if a.Kind != "" && a.Style == "" {
		a.Style = a.Kind
	}
	if a.Mode == "" {
		a.Mode = firstNonEmpty(a.PermissionMode, a.PermModeCamel)
	}
	*p = Profile(a.endpointAlias)
	return nil
}

func home(env func(string) string) string {
	if h := env("ASKX_HOME"); h != "" {
		return h
	}
	if x := env("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "askx")
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".config", "askx")
}

func seedConfig() *Config {
	return &Config{DefaultProfile: "default", Profiles: map[string]*Profile{
		"default": {BaseURL: "http://127.0.0.1:8080/v1", Style: "openai", Model: "local",
			Note: "local OpenAI-compatible server (llama.cpp / vLLM / ollama). Edit with: askx profile edit default --base-url ... --model ..."},
		"devin-cli-grpc": {Style: "devin", Model: "swe-2-1-medium", Fallback: []string{"devin-cli-acp"},
			Note: "Devin native wire (Connect RPC, no CLI process); askx owns tools. Falls back to devin-cli-acp. List models: askx models devin-cli-grpc"},
		"devin-cli-acp": {Style: "acp", Preset: "devin", Mode: "bypass",
			Note: "Devin CLI over ACP; askx keeps MCP/skills/policy. List models: askx models devin-cli-acp"},
		"devin-cli": {Style: "cli", Preset: "devin", Fallback: []string{"devin-cli-acp"},
			Note: "Devin CLI one-shot (devin runs its own tools); falls back to devin-cli-acp. List models: askx models devin-cli"},
	}}
}

func loadConfig(dir string) (*Config, error) {
	y := filepath.Join(dir, "profiles.yaml")
	if _, err := os.Stat(y); err == nil {
		b, err := os.ReadFile(y)
		if err != nil {
			return nil, err
		}
		var c Config
		if err := yaml.Unmarshal(b, &c); err != nil {
			return nil, fmt.Errorf("config %s: %w", y, err)
		}
		if c.Profiles == nil {
			c.Profiles = map[string]*Profile{}
		}
		return &c, nil
	}
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return seedConfig(), nil
	}
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("config %s: %w", filepath.Join(dir, "config.json"), err)
	}
	if c.Profiles == nil {
		c.Profiles = map[string]*Profile{}
	}
	return &c, nil
}

func saveConfig(dir string, c *Config) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	y := filepath.Join(dir, "profiles.yaml")
	tmp := filepath.Join(dir, "profiles.yaml.tmp")
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, y); err != nil {
		return err
	}
	// profiles.yaml is now the store of record; retire the old json file.
	old := filepath.Join(dir, "config.json")
	if _, err := os.Stat(old); err == nil {
		os.Rename(old, old+".migrated")
	}
	return nil
}

func (c *Config) names() []string {
	var n []string
	for k := range c.Profiles {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}
