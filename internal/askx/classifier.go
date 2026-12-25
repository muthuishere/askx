package askx

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"

	tn "github.com/muthuishere/toolnexus/golang"
)

// The decision backend (spec section 3). A call that has to rate or decide something, the risk
// guard and askx decide, asks a ToolNexus classifier. The classifier is one of two things:
//
//   - a profile that does: decision. Its provider names a ToolNexus classifier backend, and the
//     answers are as calibrated as that backend makes them;
//   - a text profile named by defaults.decision. askx then asks the model for the answer in the
//     shape of the question, through a call of its own, and says the probabilities are not
//     calibrated.
type decisionSource struct {
	name       string
	profile    *Profile
	calibrated bool   // false for the text-profile fallback
	model      string // what the profile calls
	override   string // the model asked for in place of the profile's, if any
	rates      Rates  // what a call to it costs
	source     string // where the rates came from
	// reportsTokens is true where the classifier says what a call cost. The text fallback is a call
	// of its own and counts itself: the guard leaves it a record of its own, a decide call adopts
	// what it spent (inner), so nothing more is charged here.
	reportsTokens bool
	inner         bool // the text fallback's call is made for a decide call, which adopts it
	build         func(onMetric func(tn.MetricEvent)) (*tn.Classifier, error)
}

// decisionSource resolves a profile to a classifier source. A profile that cannot be used is an
// error before anything is spent. model replaces the profile's model when it is not empty; inner
// says that a decide call, not the guard, is the one that asks.
func (r *run) decisionSource(ctx context.Context, name, model string, inner bool) (*decisionSource, error) {
	p := r.cfg.Profiles[name]
	if p == nil {
		return nil, fmt.Errorf("no profile %q", name)
	}
	ds := &decisionSource{name: name, profile: p, model: firstNonEmpty(r.expand(model), r.expand(p.Model)), override: model, inner: inner}
	switch p.Does {
	case DoesDecision:
		// ToolNexus reads a classifier's key from the process environment at call time, so a
		// key that is only in an .env file would be sent as no key at all: say so now.
		if key := decisionKeyEnv(p); key != "" && os.Getenv(key) == "" {
			return nil, fmt.Errorf("env var %s (profile %q key_env) is not set in the process environment; run under: sec run %s -- askx ...", key, name, key)
		}
		if p.Provider == providerGemini {
			g := newGeminiClient(p, r.expand(p.URL), ds.model)
			ds.model, ds.calibrated, ds.reportsTokens = g.model, true, true
			ds.build = func(onMetric func(tn.MetricEvent)) (*tn.Classifier, error) {
				return tn.CreateClassifier(tn.ClassifierOptions{Style: tn.StyleCustom, Model: g.model, Evaluate: g.evaluate, OnMetric: onMetric})
			}
			break
		}
		opts := tn.ClassifierOptions{
			Style: tn.StyleSystemOne, Backend: tn.ClassifierBackend(p.Provider),
			BaseURL: r.expand(p.URL), Model: ds.model, APIKeyEnv: p.KeyEnv,
		}
		if d, err := parseDuration(p.Timeout); err == nil && d > 0 {
			opts.Timeout = d
		}
		if p.Provider == string(tn.BackendCustom) {
			opts.Supports = &tn.ClassifierSupports{}
		}
		ds.calibrated, ds.reportsTokens = true, true
		ds.build = func(onMetric func(tn.MetricEvent)) (*tn.Classifier, error) {
			o := opts
			o.OnMetric = onMetric
			return tn.CreateClassifier(o)
		}
		if _, err := ds.build(nil); err != nil { // a profile ToolNexus refuses fails before the first check
			return nil, fmt.Errorf("profile %q: %v", name, err)
		}
	case DoesText:
		ds.build = func(func(tn.MetricEvent)) (*tn.Classifier, error) {
			return tn.CreateClassifier(tn.ClassifierOptions{
				Style: tn.StyleCustom,
				Evaluate: func(ctx context.Context, state any, qs map[string]tn.Question) (tn.Decision, error) {
					return r.textDecision(ctx, ds, state, qs)
				},
			})
		}
	default:
		return nil, fmt.Errorf("profile %q does %s, which cannot decide", name, p.Does)
	}
	ds.rates, ds.source = r.pricer.resolve(ctx, Model{Provider: p.Provider, Model: ds.model, Does: p.Does, Profile: name, URL: r.expand(p.URL)}, p)
	return ds, nil
}

// tokenCount is what a classifier reported for the checks that ran on it.
type tokenCount struct {
	mu       sync.Mutex
	in, out  int64
	reported bool
}

func (t *tokenCount) add(ev tn.MetricEvent) {
	if ev.Event != tn.MetricClassifierEvaluate || ev.Status != "ok" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.in += int64(ev.PromptTokens)
	t.out += int64(ev.CompletionTokens)
	t.reported = true
}

func (t *tokenCount) get() (in, out int64, reported bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.in, t.out, t.reported
}

// decisionSystem is the system prompt of the call that answers questions for a text profile.
const decisionSystem = "You answer questions about the situation you are given. Answer every question, exactly in the shape asked, and with nothing else."

// textDecision answers a classifier's questions with a text profile: a call of its own with no
// tools and a schema in the shape of the answers. It joins the run tree of the call that needs
// the answer, so what it costs is counted in the same budget. A check of the guard leaves a record
// of its own in the audit log; a decide call adopts what the call spent, and the call writes none.
func (r *run) textDecision(ctx context.Context, ds *decisionSource, state any, qs map[string]tn.Question) (tn.Decision, error) {
	system, prompt, schema, err := questionPrompt(state, qs)
	if err != nil {
		return tn.Decision{}, err
	}
	vars := r.callVars()
	outer := r.o.env
	env := func(k string) string {
		for _, kv := range vars {
			if key, v, _ := strings.Cut(kv, "="); key == k {
				return v
			}
		}
		return outer(k)
	}
	o := callOpts{
		home: r.o.home, env: env, workdir: r.o.workdir, profile: ds.name, model: ds.override, tools: ToolsNone,
		schema: schema, system: system, prompt: prompt, price: r.o.price, stderr: r.o.stderr, inner: ds.inner,
	}
	res := (&Client{cfg: r.cfg}).ask(ctx, &o)
	if ds.inner {
		r.meter.adopt(res) // what a call spent is spent, whether it answered or not
	}
	if res.ExitCode != ExitOK {
		return tn.Decision{}, &callError{code: res.ExitCode, msg: fmt.Sprintf("profile %q could not answer: %s", ds.name, firstLine(res.Error, 200))}
	}
	return decisionFromData(res.Data, qs, res.Model)
}

// questionPrompt writes the questions of a classifier as a prompt and the schema of the answer.
// The state is what is being asked about; its role sentence, if it has one, becomes the system
// prompt.
func questionPrompt(state any, qs map[string]tn.Question) (system, prompt, schema string, err error) {
	system = decisionSystem
	if m, ok := state.(map[string]any); ok {
		cp := make(map[string]any, len(m))
		for k, v := range m {
			cp[k] = v
		}
		if role, ok := cp["role"].(string); ok && role != "" {
			system = role + " " + decisionSystem
			delete(cp, "role")
		}
		state = cp
	}
	sb, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return "", "", "", fmt.Errorf("the state of the question cannot be written: %v", err)
	}
	keys := make([]string, 0, len(qs))
	for k := range qs {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	b.WriteString("Here is the situation, as JSON:\n")
	b.Write(sb)
	b.WriteString("\n\nAnswer each question below. Reply with one JSON object that has one key per question, named as the question is, with the answer in the shape given.\n")
	props := map[string]any{}
	for i, k := range keys {
		fmt.Fprintf(&b, "\n%d. Question %q: ", i+1, k)
		var one map[string]any
		switch q := qs[k].(type) {
		case tn.NoulQuestion:
			b.WriteString(q.Instructions)
			b.WriteString("\n   Answer {\"noul\": the probability that the statement holds, a number from 0 to 1}.\n")
			if q.Criteria != nil {
				fmt.Fprintf(&b, "   It holds when: %s. It does not hold when: %s.\n", q.Criteria.True, q.Criteria.False)
			}
			one = shape(map[string]any{"noul": map[string]any{"type": "number", "minimum": 0, "maximum": 1}})
		case tn.ChoiceQuestion:
			b.WriteString(q.Instructions)
			ids := make([]string, 0, len(q.Criteria))
			for id := range q.Criteria {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			b.WriteString("\n   Choose exactly one option:\n")
			opts := make([]any, 0, len(ids))
			for _, id := range ids {
				fmt.Fprintf(&b, "   - %s: %s\n", id, q.Criteria[id])
				opts = append(opts, id)
			}
			b.WriteString("   Answer {\"choice\": the option, \"confidence\": how sure you are, a number from 0 to 1}.\n")
			one = shape(map[string]any{
				"choice":     map[string]any{"type": "string", "enum": opts},
				"confidence": map[string]any{"type": "number", "minimum": 0, "maximum": 1},
			})
		case tn.ScoreQuestion:
			b.WriteString(q.Instructions)
			b.WriteString("\n   Rate it on this scale:\n")
			for i, l := range q.Criteria {
				fmt.Fprintf(&b, "   %d = %s\n", i, l)
			}
			fmt.Fprintf(&b, "   Answer {\"score\": a number from 0 to %d, \"confidence\": how sure you are, a number from 0 to 1}.\n", len(q.Criteria)-1)
			one = shape(map[string]any{
				"score":      map[string]any{"type": "number", "minimum": 0, "maximum": len(q.Criteria) - 1},
				"confidence": map[string]any{"type": "number", "minimum": 0, "maximum": 1},
			})
		default:
			return "", "", "", fmt.Errorf("question %q is of a kind a text profile cannot answer", k)
		}
		props[k] = one
	}
	sch := map[string]any{"type": "object", "additionalProperties": false, "properties": props, "required": keys}
	raw, err := json.Marshal(sch)
	if err != nil {
		return "", "", "", err
	}
	return system, b.String(), string(raw), nil
}

// shape is an object schema that needs every property it lists and allows no others.
func shape(props map[string]any) map[string]any {
	req := make([]string, 0, len(props))
	for k := range props {
		req = append(req, k)
	}
	sort.Strings(req)
	return map[string]any{"type": "object", "additionalProperties": false, "properties": props, "required": req}
}

// decisionFromData turns the answer of a text profile into a ToolNexus decision. The model gives
// one answer and how sure it is; the probabilities of a choice or a score are made from that, so
// they are not real, and the decision says it is not calibrated.
func decisionFromData(data any, qs map[string]tn.Question, model string) (tn.Decision, error) {
	obj, _ := data.(map[string]any)
	d := tn.Decision{Model: model, Answers: make(map[string]tn.DecisionAnswer, len(qs)), Calibrated: false}
	bad := func(format string, a ...any) (tn.Decision, error) {
		return tn.Decision{}, fmt.Errorf("the answer is not usable: "+format, a...)
	}
	for k, q := range qs {
		raw, _ := obj[k].(map[string]any)
		if raw == nil {
			return bad("no answer for %q", k)
		}
		switch qq := q.(type) {
		case tn.NoulQuestion:
			p, ok := number(raw["noul"])
			if !ok || p < 0 || p > 1 {
				return bad("%q has no probability between 0 and 1", k)
			}
			d.Answers[k] = tn.NoulAnswer{Noul: p}
		case tn.ChoiceQuestion:
			choice, _ := raw["choice"].(string)
			conf, ok := number(raw["confidence"])
			if _, offered := qq.Criteria[choice]; !offered || !ok || conf < 0 || conf > 1 {
				return bad("%q is not one of the options with a confidence between 0 and 1", k)
			}
			ids := make([]string, 0, len(qq.Criteria))
			for id := range qq.Criteria {
				ids = append(ids, id)
			}
			probs := spread(ids, choice, conf)
			d.Answers[k] = tn.ChoiceAnswer{Choice: choice, Probabilities: probs, Confidence: conf, NearUniform: nearUniform(probs)}
		case tn.ScoreQuestion:
			score, ok1 := number(raw["score"])
			conf, ok2 := number(raw["confidence"])
			n := len(qq.Criteria)
			if !ok1 || !ok2 || n == 0 || score < 0 || score > float64(n-1) || conf < 0 || conf > 1 {
				return bad("%q has no score on the scale with a confidence between 0 and 1", k)
			}
			ids := make([]string, n)
			legend := make(map[string]string, n)
			for i := range qq.Criteria {
				ids[i] = strconv.Itoa(i)
				legend[ids[i]] = qq.Criteria[i]
			}
			d.Answers[k] = tn.ScoreAnswer{Score: score, Legend: legend, Probabilities: spread(ids, ids[int(math.Round(score))], conf), Confidence: conf}
		default:
			return bad("%q is of a kind a text profile cannot answer", k)
		}
	}
	return d, nil
}

func number(v any) (float64, bool) {
	f, ok := v.(float64)
	return f, ok && !math.IsNaN(f)
}

// spread gives the chosen option the confidence and shares the rest between the others, so the
// probabilities add up to 1.
func spread(ids []string, chosen string, conf float64) map[string]float64 {
	out := make(map[string]float64, len(ids))
	if len(ids) == 1 {
		out[ids[0]] = 1
		return out
	}
	rest := (1 - conf) / float64(len(ids)-1)
	for _, id := range ids {
		if id == chosen {
			out[id] = conf
		} else {
			out[id] = rest
		}
	}
	return out
}

// nearUniform is ToolNexus's own test of a choice that gave nothing to pick on: no probability
// further than 0.05 from an even share.
func nearUniform(probs map[string]float64) bool {
	if len(probs) == 0 {
		return false
	}
	even := 1 / float64(len(probs))
	for _, p := range probs {
		if math.Abs(p-even) > 0.05 {
			return false
		}
	}
	return true
}
