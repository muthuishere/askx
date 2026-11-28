package askx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTemplateFile(t *testing.T, homeDir, name, content string) string {
	t.Helper()
	dir := filepath.Join(homeDir, "templates")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name+".md")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func lastMessages(t *testing.T, llm *mockLLM) (sysMsg, userMsg string, hasTools bool) {
	t.Helper()
	if len(llm.reqs) == 0 {
		t.Fatalf("expected at least 1 LLM request")
	}
	req := llm.reqs[len(llm.reqs)-1]
	if tools, ok := req["tools"].([]any); ok && len(tools) > 0 {
		hasTools = true
	}
	msgs, _ := req["messages"].([]any)
	for _, m := range msgs {
		mm, _ := m.(map[string]any)
		role, _ := mm["role"].(string)
		content, _ := mm["content"].(string)
		switch role {
		case "system":
			sysMsg = content
		case "user":
			userMsg = content
		}
	}
	return sysMsg, userMsg, hasTools
}

func TestTemplateFrontmatterDefaultsAndPromptCombine(t *testing.T) {
	e := newEnv(t, text(`{"summary":"short","ok":true}`))

	// Create a second profile referenced by the template.
	if _, code := e.run("", "profile", "create", "fast", "--base-url", e.srv.URL+"/v1", "--model", "mock-fast"); code != ExitOK {
		t.Fatalf("create fast profile failed: %d", code)
	}

	writeTemplateFile(t, e.home, "summarize", `---
description: Summarize inputs into structured JSON
profile: fast
schema: '{"type":"object","properties":{"summary":{"type":"string"},"ok":{"type":"boolean"}},"required":["summary","ok"]}'
tools: false
system: Respond in crisp engineering English.
max_turns: 3
---
Summarize the provided input in one sentence.
`)

	inFile := filepath.Join(e.work, "notes.txt")
	if err := os.WriteFile(inFile, []byte("file-body-content"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, code := e.run("piped-stdin-content", "-t", "summarize", "--full", "Focus on risks.", "-f", inFile)
	if code != ExitOK {
		t.Fatalf("expected ExitOK, got %d: %v", code, res)
	}
	if res["profile"] != "fast" || res["model"] != "mock-fast" {
		t.Fatalf("expected template profile=fast model=mock-fast, got %v", res)
	}
	data, ok := res["data"].(map[string]any)
	if !ok || data["summary"] != "short" || data["ok"] != true {
		t.Fatalf("expected validated schema data, got %#v", res["data"])
	}

	sysMsg, userMsg, hasTools := lastMessages(t, e.llm)
	if hasTools {
		t.Fatalf("expected tools: false from template frontmatter to disable tools")
	}
	if !strings.Contains(sysMsg, "Respond in crisp engineering English.") {
		t.Fatalf("expected template system instruction in system message, got %q", sysMsg)
	}
	for _, want := range []string{
		"Summarize the provided input in one sentence.",
		"Focus on risks.",
		"file-body-content",
		"piped-stdin-content",
	} {
		if !strings.Contains(userMsg, want) {
			t.Fatalf("expected %q in combined user prompt, got %q", want, userMsg)
		}
	}
}

func TestTemplateCLIFlagsOverrideFrontmatter(t *testing.T) {
	e := newEnv(t, text(`{"override":true}`))

	if _, code := e.run("", "profile", "create", "fast", "--base-url", e.srv.URL+"/v1", "--model", "mock-fast"); code != ExitOK {
		t.Fatalf("create fast profile failed: %d", code)
	}
	if _, code := e.run("", "profile", "create", "smart", "--base-url", e.srv.URL+"/v1", "--model", "mock-smart"); code != ExitOK {
		t.Fatalf("create smart profile failed: %d", code)
	}

	writeTemplateFile(t, e.home, "review", `---
profile: fast
schema: '{"type":"object","properties":{"from_template":{"type":"string"}},"required":["from_template"]}'
tools: true
system: TEMPLATE_SYSTEM_ONLY
max_turns: 1
---
Review this code.
`)

	overrideSchema := `{"type":"object","properties":{"override":{"type":"boolean"}},"required":["override"]}`
	res, code := e.run("",
		"--template", "review",
		"-p", "smart",
		"--schema", overrideSchema,
		"--no-tools",
		"--system", "CLI_SYSTEM_OVERRIDE",
		"--max-turns", "5",
		"--full",
	)
	if code != ExitOK {
		t.Fatalf("expected ExitOK, got %d: %v", code, res)
	}
	if res["profile"] != "smart" || res["model"] != "mock-smart" {
		t.Fatalf("expected CLI -p smart to override template profile, got %v", res)
	}
	data, ok := res["data"].(map[string]any)
	if !ok || data["override"] != true {
		t.Fatalf("expected CLI --schema to override template schema, got %#v", res["data"])
	}

	sysMsg, userMsg, hasTools := lastMessages(t, e.llm)
	if hasTools {
		t.Fatalf("expected --no-tools to override template tools: true")
	}
	if !strings.Contains(sysMsg, "CLI_SYSTEM_OVERRIDE") {
		t.Fatalf("expected CLI --system in system prompt, got %q", sysMsg)
	}
	if strings.Contains(sysMsg, "TEMPLATE_SYSTEM_ONLY") {
		t.Fatalf("expected CLI --system to override template system, got %q", sysMsg)
	}
	if userMsg != "Review this code." {
		t.Fatalf("expected template body alone as prompt, got %q", userMsg)
	}
}

func TestTemplateMaxTurnsAndOverride(t *testing.T) {
	// Return a tool call on turn 1, then a final text answer on turn 2.
	e := newEnv(t,
		toolCall("read", map[string]any{"path": "hello.txt"}),
		text("done after tool"),
	)
	if err := os.WriteFile(filepath.Join(e.work, "hello.txt"), []byte("hi\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeTemplateFile(t, e.home, "capped", `---
tools: true
max_turns: 1
---
Read hello.txt and answer.
`)

	// With template max_turns: 1, the 2-turn interaction hits ExitIncomplete.
	res, code := e.run("", "-t", "capped")
	if code != ExitIncomplete {
		t.Fatalf("expected ExitIncomplete with template max_turns=1, got %d: %v", code, res)
	}

	// Reset mock replies and override with --max-turns 4: succeeds.
	e.llm.mu.Lock()
	e.llm.reqs = nil
	e.llm.mu.Unlock()
	res2, code2 := e.run("", "-t", "capped", "--max-turns", "4")
	if code2 != ExitOK || res2["answer"] != "done after tool" {
		t.Fatalf("expected ExitOK with --max-turns 4 override, got %d: %v", code2, res2)
	}
}

func TestTemplatePlainMarkdownAndCRLF(t *testing.T) {
	e := newEnv(t, text("plain-ok"))
	// Plain template with no frontmatter and Windows CRLF + UTF-8 BOM.
	writeTemplateFile(t, e.home, "plain", "\xef\xbb\xbfLine one.\r\nLine two.\r\n")

	res, code := e.run("", "-t", "plain")
	if code != ExitOK || res["answer"] != "plain-ok" {
		t.Fatalf("expected ExitOK for plain template, got %d: %v", code, res)
	}
	_, userMsg, _ := lastMessages(t, e.llm)
	if userMsg != "Line one.\nLine two." {
		t.Fatalf("expected normalized prompt body, got %q", userMsg)
	}

	// CRLF frontmatter + YAML-native schema object.
	e.llm.mu.Lock()
	e.llm.replies = []map[string]any{text(`{"count":2}`)}
	e.llm.reqs = nil
	e.llm.mu.Unlock()
	writeTemplateFile(t, e.home, "crlf-yaml", "---\r\ntools: false\r\nschema:\r\n  type: object\r\n  properties:\r\n    count:\r\n      type: integer\r\n  required:\r\n    - count\r\n---\r\nCount items.\r\n")

	res2, code2 := e.run("", "-t", "crlf-yaml")
	if code2 != ExitOK {
		t.Fatalf("expected ExitOK for CRLF YAML template, got %d: %v", code2, res2)
	}
	data, ok := res2["data"].(map[string]any)
	if !ok || data["count"] != float64(2) {
		t.Fatalf("expected validated count=2, got %#v", res2["data"])
	}
}

func TestTemplateListAndShowCommands(t *testing.T) {
	e := newEnv(t, text("ok"))

	// Empty / nonexistent templates dir returns empty array.
	resEmpty, code := e.run("", "template", "list")
	if code != ExitOK || resEmpty["status"] != "ok" {
		t.Fatalf("expected ExitOK on empty template list, got %d: %v", code, resEmpty)
	}
	arr, ok := resEmpty["templates"].([]any)
	if !ok || len(arr) != 0 {
		t.Fatalf("expected empty templates array, got %#v", resEmpty["templates"])
	}

	// Add two templates + one non-md file + one subdirectory (both ignored).
	writeTemplateFile(t, e.home, "zeta", "Just a body.")
	writeTemplateFile(t, e.home, "alpha", `---
profile: fast
tools: false
system: Be brief.
max_turns: 2
---
Alpha body.
`)
	_ = os.WriteFile(filepath.Join(e.home, "templates", "README.txt"), []byte("ignore me"), 0o600)
	_ = os.MkdirAll(filepath.Join(e.home, "templates", "nested"), 0o755)

	resList, code := e.run("", "template", "list")
	if code != ExitOK {
		t.Fatalf("template list failed: %d %v", code, resList)
	}
	items, ok := resList["templates"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("expected 2 templates, got %#v", resList["templates"])
	}
	first := items[0].(map[string]any)
	second := items[1].(map[string]any)
	if first["name"] != "alpha" || second["name"] != "zeta" {
		t.Fatalf("expected sorted [alpha, zeta], got %v, %v", first["name"], second["name"])
	}
	if first["profile"] != "fast" || first["tools"] != false || first["system"] != "Be brief." || first["max_turns"] != float64(2) {
		t.Fatalf("unexpected alpha metadata: %#v", first)
	}

	// template show NAME
	resShow, code := e.run("", "template", "show", "alpha")
	if code != ExitOK || resShow["name"] != "alpha" {
		t.Fatalf("template show failed: %d %v", code, resShow)
	}
	tplObj, ok := resShow["template"].(map[string]any)
	if !ok || tplObj["body"] != "Alpha body." || tplObj["profile"] != "fast" {
		t.Fatalf("unexpected template show payload: %#v", resShow)
	}

	// template path
	resPath, code := e.run("", "template", "path")
	if code != ExitOK || resPath["dir"] != filepath.Join(e.home, "templates") {
		t.Fatalf("unexpected template path: %d %v", code, resPath)
	}

	// template show without name -> ExitUsage
	if _, code := e.run("", "template", "show"); code != ExitUsage {
		t.Fatalf("expected ExitUsage for missing name, got %d", code)
	}
}

func TestTemplateErrorsAndPathTraversal(t *testing.T) {
	e := newEnv(t, text("ok"))

	// Missing template -> ExitConfig
	if res, code := e.run("", "-t", "nonexistent", "hi"); code != ExitConfig {
		t.Fatalf("expected ExitConfig for missing template, got %d: %v", code, res)
	}
	if res, code := e.run("", "template", "show", "nonexistent"); code != ExitConfig {
		t.Fatalf("expected ExitConfig for template show missing, got %d: %v", code, res)
	}

	// Path traversal attempts -> ExitConfig
	badNames := []string{
		"../../etc/passwd",
		"../secret",
		`..\secret`,
		`C:\Windows\win.ini`,
		"foo/bar",
		".hidden",
		"..",
	}
	for _, bad := range badNames {
		if res, code := e.run("", "-t", bad, "hi"); code != ExitConfig {
			t.Fatalf("expected ExitConfig for traversal name %q via -t, got %d: %v", bad, code, res)
		}
		if res, code := e.run("", "template", "show", bad); code != ExitConfig {
			t.Fatalf("expected ExitConfig for traversal name %q via template show, got %d: %v", bad, code, res)
		}
	}

	// Invalid frontmatter -> ExitConfig
	writeTemplateFile(t, e.home, "unterminated", "---\nprofile: fast\nno closing delimiter")
	if res, code := e.run("", "-t", "unterminated", "hi"); code != ExitConfig {
		t.Fatalf("expected ExitConfig for unterminated frontmatter, got %d: %v", code, res)
	}

	writeTemplateFile(t, e.home, "bad-yaml", "---\ntools: not-a-bool\n---\nBody")
	if res, code := e.run("", "-t", "bad-yaml", "hi"); code != ExitConfig {
		t.Fatalf("expected ExitConfig for invalid YAML type, got %d: %v", code, res)
	}

	writeTemplateFile(t, e.home, "neg-turns", "---\nmax_turns: -2\n---\nBody")
	if res, code := e.run("", "-t", "neg-turns", "hi"); code != ExitConfig {
		t.Fatalf("expected ExitConfig for negative max_turns, got %d: %v", code, res)
	}

	// Ensure help topic "templates" works.
	s, ok := helpTopic("templates")
	if !ok || !strings.Contains(s, "TEMPLATES") {
		t.Fatalf("expected templates help topic, got ok=%v text=%q", ok, s)
	}
}
