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
type Profile struct {
	BaseURL      string       `json:"base_url" yaml:"base_url"`
	Style        string       `json:"style,omitempty" yaml:"style,omitempty"` // openai (default) | anthropic
	Model        string       `json:"model" yaml:"model"`
	Token        string       `json:"token,omitempty" yaml:"token,omitempty"`     // raw or ${VAR}; redacted in output
	KeyEnv       string       `json:"key_env,omitempty" yaml:"key_env,omitempty"` // NAME of the env var holding the key
	SystemPrompt string       `json:"system_prompt,omitempty" yaml:"system_prompt,omitempty"`
	MaxTurns     int          `json:"max_turns,omitempty" yaml:"max_turns,omitempty"`
	MaxTokens    int          `json:"max_tokens,omitempty" yaml:"max_tokens,omitempty"`
	TimeoutMs    int          `json:"timeout_ms,omitempty" yaml:"timeout_ms,omitempty"`
	Tools        *bool        `json:"tools,omitempty" yaml:"tools,omitempty"`                         // nil = on
	DisableTools []string     `json:"disable_tools,omitempty" yaml:"disable_tools,omitempty"`         // final tool names to drop
	AllowOutside bool         `json:"allow_outside_cwd,omitempty" yaml:"allow_outside_cwd,omitempty"` // write/edit outside cwd
	McpConfig    string       `json:"mcp_config,omitempty" yaml:"mcp_config,omitempty"`               // path to a ToolNexus/agent mcp.json
	SkillsDirs   []string     `json:"skills_dirs,omitempty" yaml:"skills_dirs,omitempty"`
	Audit        *Audit       `json:"audit,omitempty" yaml:"audit,omitempty"`
	Permissions  *Permissions `json:"permissions,omitempty" yaml:"permissions,omitempty"`
	Note         string       `json:"note,omitempty" yaml:"note,omitempty"`
}

// Audit holds the auditor settings of a profile.
type Audit struct {
	Disabled      bool `json:"disabled,omitempty" yaml:"disabled,omitempty"`
	LogContent    bool `json:"log_content,omitempty" yaml:"log_content,omitempty"`
	RetentionDays int  `json:"retention_days,omitempty" yaml:"retention_days,omitempty"`
}

func (p Profile) toolsOn() bool { return p.Tools == nil || *p.Tools }

// Permissions is copied from policy.go; yaml tags live on the type there.

// Config is the whole askx config file.
type Config struct {
	DefaultProfile string              `json:"default_profile" yaml:"default_profile"`
	Profiles       map[string]*Profile `json:"profiles" yaml:"profiles"`
}

// endpointAlias lets profiles.yaml say endpoint: or base_url:.
type endpointAlias Profile

func (p *Profile) UnmarshalYAML(unmarshal func(any) error) error {
	var a struct {
		endpointAlias `yaml:",inline"`
		Endpoint      string `yaml:"endpoint"`
	}
	a.endpointAlias = endpointAlias(*p)
	if err := unmarshal(&a); err != nil {
		return err
	}
	if a.Endpoint != "" && a.BaseURL == "" {
		a.BaseURL = a.Endpoint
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
		"devin": {Style: "openai", Model: "",
			Note: "template for a Devin-compatible setup: set --base-url, --model, --key-env, --mcp-config, --skills-dir"},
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
