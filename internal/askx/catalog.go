package askx

import (
	"flag"
	"fmt"
	"sort"
	"strings"
)

// CatalogEntry describes one reusable subagent (profile or template) for
// human or parent-agent routing.
type CatalogEntry struct {
	Kind        string   `json:"kind"` // "profile" | "template"
	Name        string   `json:"name"`
	Category    string   `json:"category"`
	Description string   `json:"description,omitempty"`
	WhenToUse   string   `json:"when_to_use,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Style       string   `json:"style,omitempty"`
	Model       string   `json:"model,omitempty"`
	Default     bool     `json:"default,omitempty"`
	SkillName   string   `json:"skill_name,omitempty"`
}

// SubagentSkillSlug turns a profile name into a safe agent-skill directory
// name ("askx-<slug>"), stripping any unsafe characters.
func SubagentSkillSlug(name string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	slug := strings.TrimRight(b.String(), "-")
	if slug == "" {
		return ""
	}
	return "askx-" + slug
}

// RenderSubagentSkill renders a standard SKILL.md document for a single
// configured askx profile so any coding agent can auto-discover and delegate
// tasks to it.
func RenderSubagentSkill(name string, p *Profile) string {
	slug := SubagentSkillSlug(name)
	if slug == "" {
		slug = "askx-subagent"
	}
	cat := strings.TrimSpace(p.Category)
	if cat == "" {
		cat = "general"
	}
	desc := strings.TrimSpace(p.Description)
	when := strings.TrimSpace(p.WhenToUse)

	var fmDescParts []string
	if desc != "" {
		fmDescParts = append(fmDescParts, strings.TrimRight(desc, "."))
	} else {
		fmDescParts = append(fmDescParts, fmt.Sprintf("Reusable askx subagent profile %q", name))
	}
	fmDescParts = append(fmDescParts, "Category: "+cat)
	if when != "" {
		fmDescParts = append(fmDescParts, "Use when: "+strings.TrimRight(when, "."))
	}
	if len(p.Tags) > 0 {
		fmDescParts = append(fmDescParts, "Tags: "+strings.Join(p.Tags, ", "))
	}
	fmDesc := strings.Join(fmDescParts, ". ") + "."

	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("name: " + slug + "\n")
	b.WriteString("description: " + yamlQuoteInline(fmDesc) + "\n")
	b.WriteString("---\n\n")
	fmt.Fprintf(&b, "# %s (`askx -p %s`)\n\n", slug, name)
	if desc != "" {
		b.WriteString(desc + "\n\n")
	}
	fmt.Fprintf(&b, "- **Category:** `%s`\n", cat)
	if p.Style != "" || p.Model != "" {
		fmt.Fprintf(&b, "- **Backend:** `%s` / `%s`\n", firstNonEmpty(p.Style, "openai"), firstNonEmpty(p.Model, p.Preset, "default"))
	}
	if when != "" {
		fmt.Fprintf(&b, "- **When to use:** %s\n", when)
	}
	if len(p.Tags) > 0 {
		fmt.Fprintf(&b, "- **Tags:** %s\n", strings.Join(p.Tags, ", "))
	}
	b.WriteString("\n## Invoke\n\n")
	fmt.Fprintf(&b, "    askx -p %s \"<task>\" [-f FILE] [--schema FILE|JSON] [--json]\n", name)
	return b.String()
}

func yamlQuoteInline(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

// BuildCatalog lists all configured profiles and named templates with their
// routing metadata (category, description, when_to_use, tags), optionally
// filtered by category (case-insensitive).
func BuildCatalog(homeDir, category string) ([]CatalogEntry, error) {
	if homeDir == "" {
		homeDir = DefaultHome(nil)
	}
	cfg, err := loadConfig(homeDir)
	if err != nil {
		return nil, err
	}
	wantCat := strings.ToLower(strings.TrimSpace(category))
	entries := []CatalogEntry{}

	for _, name := range cfg.names() {
		p := cfg.Profiles[name]
		cat := strings.TrimSpace(p.Category)
		if cat == "" {
			cat = "general"
		}
		if wantCat != "" && strings.ToLower(cat) != wantCat {
			continue
		}
		skillName := ""
		if strings.TrimSpace(p.Description) != "" || strings.TrimSpace(p.WhenToUse) != "" {
			skillName = SubagentSkillSlug(name)
		}
		entries = append(entries, CatalogEntry{
			Kind:        "profile",
			Name:        name,
			Category:    cat,
			Description: p.Description,
			WhenToUse:   p.WhenToUse,
			Tags:        p.Tags,
			Style:       firstNonEmpty(p.Style, "openai"),
			Model:       firstNonEmpty(p.Model, p.Preset),
			Default:     name == cfg.DefaultProfile,
			SkillName:   skillName,
		})
	}

	tpls, err := listTemplates(homeDir)
	if err != nil {
		return nil, err
	}
	for _, t := range tpls {
		cat := strings.TrimSpace(t.Category)
		if cat == "" {
			cat = "general"
		}
		if wantCat != "" && strings.ToLower(cat) != wantCat {
			continue
		}
		entries = append(entries, CatalogEntry{
			Kind:        "template",
			Name:        t.Name,
			Category:    cat,
			Description: t.Description,
			WhenToUse:   t.WhenToUse,
			Tags:        t.Tags,
			Model:       t.Profile,
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		ci, cj := strings.ToLower(entries[i].Category), strings.ToLower(entries[j].Category)
		if ci != cj {
			return ci < cj
		}
		if entries[i].Kind != entries[j].Kind {
			return entries[i].Kind < entries[j].Kind
		}
		return entries[i].Name < entries[j].Name
	})
	return entries, nil
}

// catalogCmd: askx catalog [--category CAT]
func catalogCmd(args []string, o IO) int {
	fs := flag.NewFlagSet("catalog", flag.ContinueOnError)
	fs.SetOutput(o.Stderr)
	cat := fs.String("category", "", "filter by category (case-insensitive)")
	if err := fs.Parse(args); err != nil {
		return fail(o, ExitUsage, "%v", err)
	}
	h := home(o.Env)
	entries, err := BuildCatalog(h, *cat)
	if err != nil {
		return fail(o, ExitConfig, "%v", err)
	}
	return out(o, map[string]any{
		"status":   "ok",
		"category": strings.TrimSpace(*cat),
		"entries":  entries,
	})
}

// skillCmd: askx skill [--profile NAME]
func skillCmd(args []string, o IO) int {
	fs := flag.NewFlagSet("skill", flag.ContinueOnError)
	fs.SetOutput(o.Stderr)
	prof := fs.String("profile", "", "render an agent SKILL.md for this configured profile")
	fs.StringVar(prof, "p", "", "short for --profile")
	if err := fs.Parse(args); err != nil {
		return fail(o, ExitUsage, "%v", err)
	}
	if *prof == "" {
		fmt.Fprint(o.Stdout, skillText)
		return ExitOK
	}
	h := home(o.Env)
	cfg, err := loadConfig(h)
	if err != nil {
		return fail(o, ExitConfig, "%v", err)
	}
	p, ok := cfg.Profiles[*prof]
	if !ok {
		return fail(o, ExitConfig, "no profile %q (askx profile list)", *prof)
	}
	fmt.Fprint(o.Stdout, RenderSubagentSkill(*prof, p))
	return ExitOK
}
