package askx

import (
	"context"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// modelRow is one selectable model id.
type modelRow struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// devinModelLine matches "  swe-2-1-medium     SWE-2.1 Medium  [262K context, Free]".
var devinModelLine = regexp.MustCompile(`^\s{2}([A-Za-z0-9]\S*)\s{2,}(.*?)(?:\s+\[(.*)\])?\s*$`)

func parseDevinModels(text string) []modelRow {
	var rows []modelRow
	for _, ln := range strings.Split(text, "\n") {
		if m := devinModelLine.FindStringSubmatch(ln); m != nil {
			rows = append(rows, modelRow{ID: m[1], Name: strings.TrimSpace(m[2]), Detail: m[3]})
		}
	}
	return rows
}

// modelsCmd is askx profile models NAME: the model ids a text profile can use. Devin profiles
// list `devin models`; an openai profile lists GET {url}/models. Any id works with --model,
// listed or not.
func modelsCmd(name string, p *Profile, o IO) int {
	if p.Does != DoesText {
		return fail(o, ExitUsage, "profile %q does %s; only a text profile lists models", name, p.Does)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var rows []modelRow
	source := ""
	switch {
	case isDevinProvider(p.Provider):
		source = "devin models"
		b, err := exec.CommandContext(ctx, firstNonEmpty(p.Command, "devin"), "models").Output()
		if err != nil {
			return fail(o, ExitIO, "devin models: %v (is the devin CLI installed and logged in?)", err)
		}
		rows = parseDevinModels(string(b))
	case p.Provider == "openai":
		source = strings.TrimRight(p.URL, "/") + "/models"
		ids, err := probeOpenAIModels(ctx, p.URL)
		if err != nil {
			return fail(o, ExitIO, "%s: %v", source, err)
		}
		for _, id := range ids {
			rows = append(rows, modelRow{ID: id})
		}
	default:
		return fail(o, ExitUsage, "profile %q (provider %s) has no model listing; pass any id with --model", name, p.Provider)
	}
	return out(o, map[string]any{"status": "ok", "profile": name, "current": p.Model, "source": source, "count": len(rows), "models": rows})
}
