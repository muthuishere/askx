package askx

import (
	"fmt"
	"strings"
	"sync"
	"unicode"

	tn "github.com/muthuishere/toolnexus/golang"
	"gopkg.in/yaml.v3"
)

// The askx skill (spec section 7). Every text run that has tools is given it, as one line in
// the skill list until the model needs it; the model then reads it and calls other models and
// agents through the shell with `askx @agent "..."`. The same file is what askx install writes
// into the hosts, so a model inside Claude Code or Codex learns the same thing.

type skillDoc struct {
	Name        string
	Description string
	Body        string
}

// embeddedSkill reads the name, the description and the text of assets/SKILL.md.
var embeddedSkill = sync.OnceValue(func() skillDoc {
	front, body, err := splitFrontmatter([]byte(skillText))
	if err != nil {
		return skillDoc{Name: "askx", Body: skillText}
	}
	var fm struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}
	_ = yaml.Unmarshal(front, &fm)
	return skillDoc{Name: firstNonEmpty(fm.Name, "askx"), Description: strings.TrimSpace(fm.Description), Body: string(body)}
})

// maxSkillAgents is how many agents the skill lists before it sends the model to askx agent list.
const maxSkillAgents = 30

// skillDefs is the askx skill in the form ToolNexus takes as data. Its text ends with the agents
// the call can see from its working directory, so the model need not ask for the list.
func (r *run) skillDefs(workdir string) []tn.SkillDef {
	doc := embeddedSkill()
	body := doc.Body
	var lines []string
	more := 0
	for _, e := range discoverAgents(r.o.home, workdir, r.o.env) {
		if !e.Active || e.Agent == nil || e.problem(r.cfg) != nil {
			continue
		}
		if len(lines) == maxSkillAgents {
			more++
			continue
		}
		kind := ""
		if e.Agent.Does != DoesText {
			kind = " (" + e.Agent.Does + ")"
		}
		lines = append(lines, fmt.Sprintf("- `@%s`%s: %s", e.Name, kind, oneLine(e.Agent.Description, 200)))
	}
	if more > 0 {
		lines = append(lines, fmt.Sprintf("- and %d more: askx agent list", more))
	}
	if len(lines) > 0 {
		body += "\n\n## Agents you can call from here\n\n" + strings.Join(lines, "\n")
	}
	return []tn.SkillDef{{Name: doc.Name, Description: doc.Description, Content: body}}
}

// oneLine makes s one line of at most n characters with no control characters, for text that
// comes from a file and is shown to a model.
func oneLine(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if rs := []rune(s); len(rs) > n {
		s = string(rs[:n-1]) + "…"
	}
	return s
}

// freehandSkillLine is the askx skill for a freehand run, which has no skill tool: one line that
// names the skill and tells the model how to read the rest with bash.
func freehandSkillLine() string {
	return "- **askx**: " + embeddedSkill().Description +
		" Run `askx help composition` for how, and `askx agent list` for the agents you can call."
}
