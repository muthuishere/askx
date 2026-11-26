package askx

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// Profile is one named completion setup. Credentials are env var NAMES only.
type Profile struct {
	BaseURL      string       `json:"base_url"`
	Style        string       `json:"style,omitempty"` // openai (default) | anthropic
	Model        string       `json:"model"`
	KeyEnv       string       `json:"key_env,omitempty"` // NAME of the env var holding the key
	SystemPrompt string       `json:"system_prompt,omitempty"`
	MaxTurns     int          `json:"max_turns,omitempty"`
	MaxTokens    int          `json:"max_tokens,omitempty"`
	TimeoutMs    int          `json:"timeout_ms,omitempty"`
	Tools        *bool        `json:"tools,omitempty"`             // nil = on
	DisableTools []string     `json:"disable_tools,omitempty"`     // final tool names to drop
	AllowOutside bool         `json:"allow_outside_cwd,omitempty"` // write/edit outside cwd
	McpConfig    string       `json:"mcp_config,omitempty"`        // path to a ToolNexus/agent mcp.json
	SkillsDirs   []string     `json:"skills_dirs,omitempty"`
	Audit        *Audit       `json:"audit,omitempty"`
	Permissions  *Permissions `json:"permissions,omitempty"`
	Note         string       `json:"note,omitempty"`
}

// Audit holds the auditor settings of a profile.
type Audit struct {
	Disabled      bool `json:"disabled,omitempty"`
	LogContent    bool `json:"log_content,omitempty"`
	RetentionDays int  `json:"retention_days,omitempty"`
}

func (p Profile) toolsOn() bool { return p.Tools == nil || *p.Tools }

// Config is the whole askx config file.
type Config struct {
	DefaultProfile string              `json:"default_profile"`
	Profiles       map[string]*Profile `json:"profiles"`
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
	b, _ := json.MarshalIndent(c, "", "  ")
	tmp := filepath.Join(dir, "config.json.tmp")
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "config.json"))
}

func (c *Config) names() []string {
	var n []string
	for k := range c.Profiles {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}
