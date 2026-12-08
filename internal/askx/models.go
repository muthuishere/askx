package askx

import (
	"context"
	"flag"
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

func isDevinProfile(p *Profile) bool {
	s := strings.ToLower(p.Style)
	return s == "devin" || strings.ToLower(p.Preset) == "devin"
}

// modelsCmd: askx models [PROFILE] — list the model ids a profile can use.
// Devin profiles (cli, acp, native) list `devin models`; OpenAI-style profiles
// list GET {base_url}/models. Any id works with --model, listed or not.
func modelsCmd(args []string, o IO) int {
	fs := flag.NewFlagSet("models", flag.ContinueOnError)
	fs.SetOutput(o.Stderr)
	if err := fs.Parse(args); err != nil {
		return fail(o, ExitUsage, "%v", err)
	}
	cfg, err := loadConfig(home(o.Env))
	if err != nil {
		return fail(o, ExitConfig, "%v", err)
	}
	name := cfg.DefaultProfile
	if fs.NArg() > 0 {
		name = fs.Arg(0)
	}
	p, ok := cfg.Profiles[name]
	if !ok || p == nil {
		return fail(o, ExitUsage, "unknown profile %q (see: askx profile list)", name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var rows []modelRow
	source := ""
	switch {
	case isDevinProfile(p):
		source = "devin models"
		b, err := exec.CommandContext(ctx, firstNonEmpty(p.Command, "devin"), "models").Output()
		if err != nil {
			return fail(o, ExitIO, "devin models: %v (is the devin CLI installed and logged in?)", err)
		}
		rows = parseDevinModels(string(b))
	case strings.ToLower(p.Style) == "openai" || p.Style == "":
		source = strings.TrimRight(p.BaseURL, "/") + "/models"
		ids, err := probeOpenAIModels(ctx, p.BaseURL)
		if err != nil {
			return fail(o, ExitIO, "%s: %v", source, err)
		}
		for _, id := range ids {
			rows = append(rows, modelRow{ID: id})
		}
	default:
		return fail(o, ExitUsage, "profile %q (style %s) has no model listing; pass any id with --model", name, p.Style)
	}
	return out(o, map[string]any{"status": "ok", "profile": name, "current": p.Model, "source": source, "count": len(rows), "models": rows})
}
