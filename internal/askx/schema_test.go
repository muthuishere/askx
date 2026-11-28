package askx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSchemaInlineAndFileValidation(t *testing.T) {
	schemaJSON := `{"type":"object","properties":{"name":{"type":"string"},"count":{"type":"integer"}},"required":["name","count"],"additionalProperties":false}`

	// 1. Inline schema, fenced JSON reply -> unwrapped & canonical JSON in text mode
	e := newEnv(t, text("```json\n{\"name\": \"askx\", \"count\": 3}\n```"))
	stdout, stderr, code := runRaw(e.home, nil, "--schema", schemaJSON, "extract")
	if code != ExitOK {
		t.Fatalf("inline schema text mode: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout)), &got); err != nil {
		t.Fatalf("stdout not valid JSON: %v (%q)", err, stdout)
	}
	if got["name"] != "askx" || got["count"] != float64(3) {
		t.Fatalf("unexpected JSON: %#v", got)
	}

	// 2. Schema from file + --json returns both answer and parsed data
	schemaFile := filepath.Join(t.TempDir(), "out.schema.json")
	if err := os.WriteFile(schemaFile, []byte(schemaJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	e2 := newEnv(t, text(`{"name":"demo","count":7}`))
	resp, code := e2.run("", "--schema", schemaFile, "extract")
	if code != ExitOK || resp["status"] != "ok" {
		t.Fatalf("file schema --json: code=%d resp=%#v", code, resp)
	}
	data, ok := resp["data"].(map[string]any)
	if !ok || data["name"] != "demo" || data["count"] != float64(7) {
		t.Fatalf("expected parsed data field, got %#v", resp["data"])
	}

	// 3. Schema + -o FILE writes validated JSON to file
	outFile := filepath.Join(t.TempDir(), "result.json")
	e3 := newEnv(t, text(`{"name":"fileout","count":1}`))
	resp, code = e3.run("", "--schema", schemaJSON, "-o", outFile, "extract")
	if code != ExitOK {
		t.Fatalf("schema -o: code=%d resp=%#v", code, resp)
	}
	b, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"fileout"`) {
		t.Fatalf("expected validated JSON in outFile, got %q", string(b))
	}
}

func TestSchemaRepairLoopAndFailure(t *testing.T) {
	schemaJSON := `{"type":"object","properties":{"ok":{"type":"boolean"},"score":{"type":"integer"}},"required":["ok","score"]}`

	// 1. First reply violates schema (score is string); repair turn fixes it -> ExitOK
	e := newEnv(t,
		text(`{"ok":true,"score":"not-an-int"}`),
		text(`{"ok":true,"score":42}`),
	)
	resp, code := e.run("", "--full", "--schema", schemaJSON, "rate this")
	if code != ExitOK {
		t.Fatalf("schema repair: expected ExitOK, got %d resp=%#v", code, resp)
	}
	if resp["turns"] != float64(2) {
		t.Fatalf("expected 2 turns (initial + 1 repair), got %#v", resp["turns"])
	}
	data, _ := resp["data"].(map[string]any)
	if data["score"] != float64(42) {
		t.Fatalf("expected repaired score=42, got %#v", data)
	}

	// 2. All repairs fail -> ExitError, never returns unvalidated JSON
	e2 := newEnv(t,
		text(`not json`),
		text(`still not json`),
		text(`{"ok":"wrong-type"}`),
	)
	resp, code = e2.run("", "--schema", schemaJSON, "rate this")
	if code != ExitError {
		t.Fatalf("schema fail: expected ExitError, got %d resp=%#v", code, resp)
	}
	errStr, _ := resp["error"].(string)
	if !strings.Contains(errStr, "schema validation failed") {
		t.Fatalf("expected schema validation failed error, got %q", errStr)
	}

	// 3. Invalid schema spec -> ExitConfig
	e3 := newEnv(t)
	_, code = e3.run("", "--schema", `{"type": 12345}`, "hello")
	if code != ExitConfig {
		t.Fatalf("invalid schema: expected ExitConfig, got %d", code)
	}
	_, code = e3.run("", "--schema", "/nonexistent/path/schema.json", "hello")
	if code != ExitConfig {
		t.Fatalf("missing schema file: expected ExitConfig, got %d", code)
	}
}
