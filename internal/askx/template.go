package askx

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Template is a named prompt template loaded from $ASKX_HOME/templates/<name>.md.
type Template struct {
	Name        string   `json:"name" yaml:"-"`
	Path        string   `json:"path,omitempty" yaml:"-"`
	Description string   `json:"description,omitempty" yaml:"description,omitempty"`
	WhenToUse   string   `json:"when_to_use,omitempty" yaml:"when_to_use,omitempty"`
	Category    string   `json:"category,omitempty" yaml:"category,omitempty"`
	Tags        []string `json:"tags,omitempty" yaml:"tags,omitempty"`
	Profile     string   `json:"profile,omitempty" yaml:"profile,omitempty"`
	Schema      string   `json:"schema,omitempty" yaml:"schema,omitempty"`
	Tools       *bool    `json:"tools,omitempty" yaml:"tools,omitempty"`
	System      string   `json:"system,omitempty" yaml:"system,omitempty"`
	MaxTurns    int      `json:"max_turns,omitempty" yaml:"max_turns,omitempty"`
	Body        string   `json:"body" yaml:"-"`
}

// TemplateInfo is the summary returned by template list.
type TemplateInfo struct {
	Name        string   `json:"name"`
	Path        string   `json:"path"`
	Description string   `json:"description,omitempty"`
	WhenToUse   string   `json:"when_to_use,omitempty"`
	Category    string   `json:"category,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Profile     string   `json:"profile,omitempty"`
	Schema      string   `json:"schema,omitempty"`
	Tools       *bool    `json:"tools,omitempty"`
	System      string   `json:"system,omitempty"`
	MaxTurns    int      `json:"max_turns,omitempty"`
}

// templatesDir is where named templates live, under $ASKX_HOME.
func templatesDir(h string) string { return filepath.Join(h, "templates") }

// validateTemplateName rejects empty names, path separators, drive prefixes,
// hidden names, and traversal sequences across Windows, Linux, and macOS.
func validateTemplateName(name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("template name is required")
	}
	if name != strings.TrimSpace(name) {
		return fmt.Errorf("invalid template name %q: leading or trailing whitespace", name)
	}
	if strings.HasPrefix(name, ".") {
		return fmt.Errorf("invalid template name %q: must not start with '.'", name)
	}
	if strings.Contains(name, "..") {
		return fmt.Errorf("invalid template name %q: path traversal is not allowed", name)
	}
	if strings.ContainsAny(name, `/\:`+"\x00") {
		return fmt.Errorf("invalid template name %q: path separators are not allowed", name)
	}
	if filepath.IsAbs(name) || filepath.Base(name) != name {
		return fmt.Errorf("invalid template name %q: path traversal is not allowed", name)
	}
	return nil
}

// templatePath resolves and confines $ASKX_HOME/templates/<name>.md.
func templatePath(homeDir, name string) (string, error) {
	if err := validateTemplateName(name); err != nil {
		return "", err
	}
	dir := filepath.Clean(templatesDir(homeDir))
	full := filepath.Clean(filepath.Join(dir, name+".md"))
	rel, err := filepath.Rel(dir, full)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.ContainsRune(rel, filepath.Separator) {
		return "", fmt.Errorf("invalid template name %q: path traversal is not allowed", name)
	}
	return full, nil
}

type templateFrontmatter struct {
	Description string    `yaml:"description"`
	WhenToUse   string    `yaml:"when_to_use"`
	Category    string    `yaml:"category"`
	Tags        []string  `yaml:"tags"`
	Profile     string    `yaml:"profile"`
	Schema      yamlValue `yaml:"schema"`
	Tools       *bool     `yaml:"tools"`
	System      string    `yaml:"system"`
	MaxTurns    int       `yaml:"max_turns"`
}

// yamlValue accepts either a YAML scalar string or an inline YAML mapping/sequence
// (encoded to compact JSON), so frontmatter `schema:` can be a file path, an
// inline JSON string, or a native YAML JSON-Schema object.
type yamlValue string

func (v *yamlValue) UnmarshalYAML(node *yaml.Node) error {
	if node == nil || node.Tag == "!!null" {
		*v = ""
		return nil
	}
	if node.Kind == yaml.ScalarNode {
		var s string
		if err := node.Decode(&s); err != nil {
			return err
		}
		*v = yamlValue(s)
		return nil
	}
	var raw any
	if err := node.Decode(&raw); err != nil {
		return err
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	*v = yamlValue(b)
	return nil
}

// parseTemplate parses optional YAML frontmatter (delimited by --- lines) and
// the markdown body. Both LF and CRLF line endings are supported.
func parseTemplate(name, path string, data []byte) (*Template, error) {
	// Strip optional UTF-8 BOM.
	s := strings.TrimPrefix(string(data), "\xef\xbb\xbf")
	// Normalize CRLF and CR to LF.
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")

	tpl := &Template{
		Name: name,
		Path: path,
	}

	if s == "---" || strings.HasPrefix(s, "---\n") {
		rest := ""
		if strings.HasPrefix(s, "---\n") {
			rest = s[len("---\n"):]
		}
		lines := strings.Split(rest, "\n")
		endIdx := -1
		for i, line := range lines {
			if strings.TrimRight(line, " \t") == "---" {
				endIdx = i
				break
			}
		}
		if endIdx < 0 {
			return nil, fmt.Errorf("template %q: unterminated YAML frontmatter", name)
		}
		fmText := strings.Join(lines[:endIdx], "\n")
		bodyText := strings.Join(lines[endIdx+1:], "\n")

		var fm templateFrontmatter
		if strings.TrimSpace(fmText) != "" {
			if err := yaml.Unmarshal([]byte(fmText), &fm); err != nil {
				return nil, fmt.Errorf("template %q: invalid frontmatter: %w", name, err)
			}
		}
		if fm.MaxTurns < 0 {
			return nil, fmt.Errorf("template %q: invalid frontmatter: max_turns must be >= 0", name)
		}
		tpl.Description = strings.TrimSpace(fm.Description)
		tpl.WhenToUse = strings.TrimSpace(fm.WhenToUse)
		tpl.Category = strings.TrimSpace(fm.Category)
		tpl.Tags = fm.Tags
		tpl.Profile = strings.TrimSpace(fm.Profile)
		tpl.Schema = strings.TrimSpace(string(fm.Schema))
		tpl.Tools = fm.Tools
		tpl.System = strings.TrimSpace(fm.System)
		tpl.MaxTurns = fm.MaxTurns
		tpl.Body = strings.TrimSpace(bodyText)
		return tpl, nil
	}

	tpl.Body = strings.TrimSpace(s)
	return tpl, nil
}

// loadTemplate loads and parses $ASKX_HOME/templates/<name>.md.
func loadTemplate(homeDir, name string) (*Template, error) {
	p, err := templatePath(homeDir, name)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("template %q not found (%s)", name, p)
		}
		return nil, fmt.Errorf("read template %q: %w", name, err)
	}
	return parseTemplate(name, p, b)
}

// listTemplates returns metadata for all valid *.md templates in $ASKX_HOME/templates/.
func listTemplates(homeDir string) ([]TemplateInfo, error) {
	dir := templatesDir(homeDir)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []TemplateInfo{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read templates dir %s: %w", dir, err)
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if !strings.HasSuffix(n, ".md") || strings.HasPrefix(n, ".") {
			continue
		}
		base := strings.TrimSuffix(n, ".md")
		if err := validateTemplateName(base); err != nil {
			continue
		}
		names = append(names, base)
	}
	sort.Strings(names)
	res := make([]TemplateInfo, 0, len(names))
	for _, name := range names {
		tpl, err := loadTemplate(homeDir, name)
		if err != nil {
			return nil, err
		}
		res = append(res, TemplateInfo{
			Name:        tpl.Name,
			Path:        tpl.Path,
			Description: tpl.Description,
			WhenToUse:   tpl.WhenToUse,
			Category:    tpl.Category,
			Tags:        tpl.Tags,
			Profile:     tpl.Profile,
			Schema:      tpl.Schema,
			Tools:       tpl.Tools,
			System:      tpl.System,
			MaxTurns:    tpl.MaxTurns,
		})
	}
	return res, nil
}

// templateCmd manages named prompt templates: list | show NAME | path.
func templateCmd(args []string, o IO) int {
	h := home(o.Env)
	if len(args) == 0 {
		args = []string{"list"}
	}
	verb, rest := args[0], args[1:]
	switch verb {
	case "list", "ls":
		if len(rest) > 0 {
			return fail(o, ExitUsage, "usage: askx template list")
		}
		items, err := listTemplates(h)
		if err != nil {
			return fail(o, ExitConfig, "%v", err)
		}
		return out(o, map[string]any{"status": "ok", "templates": items})
	case "show", "get":
		if len(rest) != 1 {
			return fail(o, ExitUsage, "usage: askx template show NAME")
		}
		tpl, err := loadTemplate(h, rest[0])
		if err != nil {
			return fail(o, ExitConfig, "%v", err)
		}
		return out(o, map[string]any{"status": "ok", "name": tpl.Name, "template": tpl})
	case "path":
		return out(o, map[string]any{"status": "ok", "dir": templatesDir(h)})
	}
	return fail(o, ExitUsage, "unknown: askx template %s (list|show|path)", verb)
}
