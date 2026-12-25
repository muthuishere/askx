package askx

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"
)

// The gemini decision provider: Google's Decisions API (Gemini Decision 2). It answers the same
// typed questions as the ToolNexus classifier backends, about text, images, audio, video and PDFs.
// ToolNexus v0.32.0 has no backend for it, so askx speaks its wire here, behind the classifier's
// custom style. Wire: ai.google.dev/gemini-api/docs/decisions-api, read 2026-12-25.
const (
	providerGemini  = "gemini"
	geminiBaseURL   = "https://generativelanguage.googleapis.com/v1beta"
	geminiModel     = "gemini-decision-2"
	geminiKeyEnv    = "GEMINI_API_KEY"
	geminiTimeout   = 60 * time.Second // one request, which may carry a video
	geminiAttempts  = 3
	geminiMaxAnswer = 8 << 20
)

// decisionKeyEnv is the variable that holds the key of a decision profile, or "" when the profile
// names none. The gemini provider's own variable goes to its own endpoint only: a key is never sent
// to a host the profile did not pair it with.
func decisionKeyEnv(p *Profile) string {
	if p.KeyEnv == "" && p.Provider == providerGemini && p.URL == "" {
		return geminiKeyEnv
	}
	return p.KeyEnv
}

type geminiClient struct {
	url, model, keyEnv string
	timeout            time.Duration
	retryWait          time.Duration // before the second attempt; doubled after
}

func newGeminiClient(p *Profile, baseURL, model string) *geminiClient {
	g := &geminiClient{
		url:   strings.TrimRight(firstNonEmpty(baseURL, geminiBaseURL), "/") + "/decisions",
		model: firstNonEmpty(model, geminiModel), keyEnv: decisionKeyEnv(p), timeout: geminiTimeout, retryWait: 500 * time.Millisecond,
	}
	if d, err := parseDuration(p.Timeout); err == nil && d > 0 {
		g.timeout = d
	}
	return g
}

// evaluate is the Evaluate of a ToolNexus classifier in custom style.
func (g *geminiClient) evaluate(ctx context.Context, state any, qs map[string]tn.Question) (tn.Decision, error) {
	questions, names := geminiQuestions(qs)
	input, err := geminiInput(state)
	if err != nil {
		return tn.Decision{}, err
	}
	body, err := json.Marshal(map[string]any{"model": g.model, "input": input, "questions": questions})
	if err != nil {
		return tn.Decision{}, err
	}
	raw, err := g.post(ctx, body)
	if err != nil {
		return tn.Decision{}, err
	}
	return geminiDecision(raw, g.model, names)
}

// geminiInput is the shared input of a request: the state as JSON, then each file under the name
// the state calls it by.
func geminiInput(state any) (any, error) {
	var files []*decideMedia
	text, err := json.Marshal(walkMedia(state, func(m *decideMedia) any {
		files = append(files, m)
		return "the attached " + m.kind() + " " + m.key
	}))
	if err != nil {
		return nil, fmt.Errorf("the state of the question cannot be written: %v", err)
	}
	if len(files) == 0 {
		return string(text), nil
	}
	sort.Slice(files, func(i, j int) bool { return files[i].key < files[j].key }) // the order they were given in
	blocks := []any{map[string]any{"type": "text", "text": string(text)}}
	size := 0
	for _, m := range files {
		b := map[string]any{"type": m.kind(), "mime_type": m.MIME}
		if m.URL != "" {
			b["uri"] = m.URL
		} else {
			data := base64.StdEncoding.EncodeToString(m.Data)
			if size += len(data); size > maxDecideInline {
				return nil, usageErr("the files are over the %d MB a request can carry: put them behind URLs, or ask about fewer", maxDecideInline>>20)
			}
			b["data"] = data
		}
		blocks = append(blocks, map[string]any{"type": "text", "text": "\n" + m.key + ":\n"}, b)
	}
	return blocks, nil
}

// geminiQuestions writes the questions in the wire's form. It differs from System One's in two ways:
// the criteria of a noul have other names, and an option's name is at most 128 characters, so the
// options go as short ids. What an option stands for is in its criterion. names turns the ids back.
func geminiQuestions(qs map[string]tn.Question) (questions map[string]any, names map[string]map[string]string) {
	questions, names = make(map[string]any, len(qs)), map[string]map[string]string{}
	for k, q := range qs {
		w := tn.QuestionWire(q)
		switch x := q.(type) {
		case tn.NoulQuestion:
			if x.Criteria != nil {
				w["criteria"] = map[string]any{"true_description": x.Criteria.True, "false_description": x.Criteria.False}
			}
		case tn.ChoiceQuestion:
			opts := make([]string, 0, len(x.Criteria))
			for o := range x.Criteria {
				opts = append(opts, o)
			}
			sort.Strings(opts)
			crit, back := make(map[string]any, len(opts)), make(map[string]string, len(opts))
			for i, o := range opts {
				id := fmt.Sprintf("option_%03d", i+1)
				crit[id], back[id] = x.Criteria[o], o
			}
			w["criteria"], names[k] = crit, back
		}
		questions[k] = w
	}
	return questions, names
}

// geminiDecision reads a reply. An answer or an option that was not asked for is left in place for
// ValidateDecision to refuse.
func geminiDecision(raw []byte, model string, names map[string]map[string]string) (tn.Decision, error) {
	var d tn.Decision
	if err := json.Unmarshal(raw, &d); err != nil {
		return tn.Decision{}, fmt.Errorf("gemini: unreadable reply: %v", err)
	}
	var u struct {
		Usage struct {
			In  int `json:"total_input_tokens"`
			Out int `json:"total_output_tokens"`
		} `json:"usage"`
	}
	_ = json.Unmarshal(raw, &u)
	d.Usage.InputTokens, d.Usage.OutputTokens = u.Usage.In, u.Usage.Out
	d.Model = firstNonEmpty(d.Model, model) // the wire does not say
	for k, back := range names {
		a, ok := d.Answers[k].(tn.ChoiceAnswer)
		if !ok {
			continue
		}
		if n, ok := back[a.Choice]; ok {
			a.Choice = n
		}
		probs := make(map[string]float64, len(a.Probabilities))
		for id, p := range a.Probabilities {
			if n, ok := back[id]; ok {
				id = n
			}
			probs[id] = p
		}
		a.Probabilities = probs
		d.Answers[k] = a
	}
	return d, nil
}

// post sends one request and tries again after a network failure, a 429 or a 5xx.
func (g *geminiClient) post(ctx context.Context, body []byte) ([]byte, error) {
	wait := g.retryWait
	for try := 1; ; try++ {
		raw, again, err := g.once(ctx, body)
		if err == nil || !again || try == geminiAttempts || ctx.Err() != nil {
			return raw, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
		wait *= 2
	}
}

func (g *geminiClient) once(ctx context.Context, body []byte) (raw []byte, again bool, err error) {
	rctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodPost, g.url, bytes.NewReader(body))
	if err != nil {
		return nil, false, fmt.Errorf("gemini: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if g.keyEnv != "" {
		req.Header.Set("x-goog-api-key", os.Getenv(g.keyEnv))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, false, fmt.Errorf("gemini: no answer within %s (raise timeout in the profile)", g.timeout)
		}
		return nil, true, fmt.Errorf("gemini: %v", err)
	}
	defer resp.Body.Close()
	raw, err = io.ReadAll(io.LimitReader(resp.Body, geminiMaxAnswer))
	if err != nil {
		return nil, true, fmt.Errorf("gemini: %v", err)
	}
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		return nil, resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500,
			fmt.Errorf("gemini: HTTP %d: %s", resp.StatusCode, firstLine(firstNonEmpty(e.Error.Message, string(raw)), 300))
	}
	return raw, false, nil
}
