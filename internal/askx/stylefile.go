package askx

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// StyleFile is a user connection file: ~/.config/askx/styles/NAME.yaml. It describes a
// command-line model connection that askx drives through the cli adapter. Style files load
// only from the askx home, never from a repo or the working directory.
type StyleFile struct {
	Name      string   `yaml:"name"`
	Command   string   `yaml:"command"`
	Args      []string `yaml:"args"`   // {{prompt}}, {{file}}, {{model}} placeholders
	Stdin     bool     `yaml:"stdin"`  // prompt on stdin
	Output    string   `yaml:"output"` // text (default) | json
	JSONPath  string   `yaml:"json_path"`
	Tools     string   `yaml:"tools"` // native | contract | none: can this connection carry tool calls?
	Env       []string `yaml:"env"`   // the only env var NAMES passed to the child
	TimeoutMs int      `yaml:"timeout_ms"`
}

var styleNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

func builtinStyle(name string) bool {
	switch name {
	case "openai", "anthropic", "acp", "cli", "devin", "":
		return true
	}
	_, ok := styleAliases[name]
	return ok
}

// LoadStyleFile reads the user style called name, or (nil, nil) when none exists.
func LoadStyleFile(homeDir, name string) (*StyleFile, error) {
	if !styleNameRe.MatchString(name) {
		return nil, nil
	}
	if builtinStyle(name) {
		return nil, fmt.Errorf("style file %q reuses a built-in style name", name)
	}
	b, err := os.ReadFile(filepath.Join(homeDir, "styles", name+".yaml"))
	if err != nil {
		return nil, nil
	}
	var sf StyleFile
	if err := yaml.Unmarshal(b, &sf); err != nil {
		return nil, fmt.Errorf("style file %q: %v", name, err)
	}
	if sf.Name == "" {
		sf.Name = name
	}
	if builtinStyle(sf.Name) || sf.Name != name {
		return nil, fmt.Errorf("style file %q: name must equal the file name and not be a built-in style", name)
	}
	if sf.Command == "" {
		return nil, fmt.Errorf("style file %q needs a command", name)
	}
	switch sf.Output {
	case "", "text", "json":
	default:
		return nil, fmt.Errorf("style file %q: output must be text or json", name)
	}
	switch sf.Tools {
	case "", "native", "contract", "none":
	default:
		return nil, fmt.Errorf("style file %q: tools must be native, contract or none", name)
	}
	return &sf, nil
}

// expandStyleFile turns a profile whose style names a user style file into a cli profile.
func expandStyleFile(homeDir string, p *Profile) error {
	if builtinStyle(p.Style) {
		return nil
	}
	sf, err := LoadStyleFile(homeDir, p.Style)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	if sf == nil {
		return nil
	}
	if sf.Tools == "none" && (normCore(*p) == CoreToolNexus && p.CoreTools != "" || normCore(*p) == CoreFreehand || normCore(*p) == CoreCodeMode) {
		return fmt.Errorf("%w: style %q carries no tool calls (tools: none); use coretools raw", ErrConfig, sf.Name)
	}
	if sf.Tools == "none" {
		p.CoreTools = CoreRaw
	}
	model := p.Model
	args := make([]string, len(sf.Args))
	for i, a := range sf.Args {
		args[i] = strings.ReplaceAll(a, "{{model}}", model)
	}
	p.Style, p.Preset = "cli", ""
	p.Command, p.Args = sf.Command, args
	st := sf.Stdin
	p.Stdin = &st
	if sf.TimeoutMs > 0 && p.TimeoutMs == 0 {
		p.TimeoutMs = sf.TimeoutMs
	}
	// env allow-list: only the named vars from the askx process reach the child
	env := map[string]string{}
	for _, n := range sf.Env {
		if v := os.Getenv(n); v != "" {
			env[n] = v
		}
	}
	for k, v := range p.Env {
		env[k] = v
	}
	if len(env) > 0 {
		p.Env = env
	}
	return nil
}
