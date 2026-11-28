package askx

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	tn "github.com/muthuishere/toolnexus/golang"
)

func addUsage(a any, b tn.Usage) tn.Usage {
	cur, _ := a.(tn.Usage)
	return tn.Usage{
		PromptTokens:     cur.PromptTokens + b.PromptTokens,
		CompletionTokens: cur.CompletionTokens + b.CompletionTokens,
		TotalTokens:      cur.TotalTokens + b.TotalTokens,
		CacheReadTokens:  cur.CacheReadTokens + b.CacheReadTokens,
		CacheWriteTokens: cur.CacheWriteTokens + b.CacheWriteTokens,
	}
}

type loadedSchema struct {
	raw      string
	resolved *jsonschema.Resolved
}

// loadSchema loads a JSON Schema from an inline JSON string (starting with '{')
// or from a file path, and resolves it for validation.
func loadSchema(spec string) (*loadedSchema, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, nil
	}
	var data []byte
	if strings.HasPrefix(spec, "{") {
		data = []byte(spec)
	} else {
		b, err := os.ReadFile(spec)
		if err != nil {
			return nil, fmt.Errorf("schema file %s: %w", spec, err)
		}
		data = b
	}
	var sc jsonschema.Schema
	if err := json.Unmarshal(data, &sc); err != nil {
		return nil, fmt.Errorf("invalid JSON schema: %w", err)
	}
	resolved, err := sc.Resolve(nil)
	if err != nil {
		return nil, fmt.Errorf("resolve JSON schema: %w", err)
	}
	// Compact canonical schema text for the system prompt.
	var rawObj any
	if err := json.Unmarshal(data, &rawObj); err != nil {
		return nil, fmt.Errorf("invalid JSON schema: %w", err)
	}
	compact, err := json.Marshal(rawObj)
	if err != nil {
		return nil, fmt.Errorf("encode JSON schema: %w", err)
	}
	return &loadedSchema{raw: string(compact), resolved: resolved}, nil
}

func (s *loadedSchema) systemInstruction() string {
	return "Your final answer MUST be ONLY a single valid JSON value conforming to this JSON Schema, with no markdown fences and no surrounding prose:\n" + s.raw
}

var schemaFenceRe = regexp.MustCompile("(?s)```(?:json)?\\s*(.*?)\\s*```")

// validate extracts a JSON value from reply (unwrapping a single markdown code
// fence if present), validates it against the resolved JSON Schema, and returns
// the canonical compact JSON string plus the parsed Go value.
func (s *loadedSchema) validate(reply string) (string, any, error) {
	candidate := strings.TrimSpace(reply)
	if m := schemaFenceRe.FindStringSubmatch(candidate); m != nil {
		candidate = strings.TrimSpace(m[1])
	}
	if candidate == "" {
		return "", nil, fmt.Errorf("empty reply; expected JSON matching schema")
	}
	var v any
	if err := json.Unmarshal([]byte(candidate), &v); err != nil {
		return "", nil, fmt.Errorf("not valid JSON: %w", err)
	}
	if err := s.resolved.Validate(v); err != nil {
		return "", nil, err
	}
	out, err := json.Marshal(v)
	if err != nil {
		return "", nil, err
	}
	return string(out), v, nil
}

func (s *loadedSchema) repairPrompt(badReply string, cause error) string {
	return fmt.Sprintf(
		"Your previous response did not conform to the required JSON Schema.\n\nValidation error: %s\n\nPrevious response:\n%s\n\nRequired JSON Schema:\n%s\n\nReply with ONLY the corrected valid JSON value conforming to the schema. No markdown fences, no explanation.",
		cause.Error(),
		strings.TrimSpace(badReply),
		s.raw,
	)
}
