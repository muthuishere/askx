package askx

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// samplePNGBytes is a small non-UTF-8 binary payload with a valid PNG signature.
var samplePNGBytes = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
	0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53,
	0xde, 0xff, 0xfe, 0x80,
}

var samplePDFBytes = []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\n%%EOF\n")

func findLastUserMessage(t *testing.T, req map[string]any) map[string]any {
	t.Helper()
	msgs, ok := req["messages"].([]any)
	if !ok || len(msgs) == 0 {
		t.Fatalf("expected non-empty messages array, got %#v", req["messages"])
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		m, ok := msgs[i].(map[string]any)
		if ok && m["role"] == "user" {
			return m
		}
	}
	t.Fatalf("no user message found in %#v", msgs)
	return nil
}

func TestMultimodalImageOpenAI(t *testing.T) {
	e := newEnv(t, text("a red pixel"))
	imgPath := filepath.Join(e.work, "sample.png")
	if err := os.WriteFile(imgPath, samplePNGBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	out, code := e.run("", "describe this image", "-f", imgPath)
	if code != ExitOK || out["answer"] != "a red pixel" {
		t.Fatalf("code=%d out=%v", code, out)
	}
	if len(e.llm.reqs) != 1 {
		t.Fatalf("expected 1 request, got %d", len(e.llm.reqs))
	}

	userMsg := findLastUserMessage(t, e.llm.reqs[0])
	parts, ok := userMsg["content"].([]any)
	if !ok {
		t.Fatalf("expected multimodal content array, got %T (%#v)", userMsg["content"], userMsg["content"])
	}
	if len(parts) != 2 {
		t.Fatalf("expected 2 content parts [text, image_url], got %d: %#v", len(parts), parts)
	}

	p0, _ := parts[0].(map[string]any)
	if p0["type"] != "text" || p0["text"] != "describe this image" {
		t.Fatalf("part[0] mismatch: %#v", p0)
	}

	p1, _ := parts[1].(map[string]any)
	if p1["type"] != "image_url" {
		t.Fatalf("part[1] expected type=image_url, got %#v", p1)
	}
	imgObj, _ := p1["image_url"].(map[string]any)
	wantURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(samplePNGBytes)
	if imgObj["url"] != wantURL {
		t.Fatalf("image_url.url mismatch:\ngot:  %v\nwant: %v", imgObj["url"], wantURL)
	}
}

func TestMultimodalImageExtensions(t *testing.T) {
	cases := []struct {
		filename string
		wantMime string
	}{
		{"a.png", "image/png"},
		{"b.jpg", "image/jpeg"},
		{"c.jpeg", "image/jpeg"},
		{"d.webp", "image/webp"},
		{"e.gif", "image/gif"},
		{"UPPER.PNG", "image/png"},
		{"Photo.JPEG", "image/jpeg"},
	}

	for _, tc := range cases {
		t.Run(tc.filename, func(t *testing.T) {
			e := newEnv(t, text("ok"))
			p := filepath.Join(e.work, tc.filename)
			raw := []byte{0x01, 0x02, 0x03, 0xff, 0xfe}
			if err := os.WriteFile(p, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			_, code := e.run("", "inspect", "-f", p)
			if code != ExitOK {
				t.Fatalf("exit=%d, want 0", code)
			}
			userMsg := findLastUserMessage(t, e.llm.reqs[0])
			parts, ok := userMsg["content"].([]any)
			if !ok || len(parts) != 2 {
				t.Fatalf("unexpected parts: %#v", userMsg["content"])
			}
			imgPart, _ := parts[1].(map[string]any)
			imgObj, _ := imgPart["image_url"].(map[string]any)
			wantPrefix := "data:" + tc.wantMime + ";base64,"
			gotURL, _ := imgObj["url"].(string)
			if !strings.HasPrefix(gotURL, wantPrefix) {
				t.Fatalf("url=%q, want prefix %q", gotURL, wantPrefix)
			}
		})
	}
}

func TestMultimodalPDFOpenAI(t *testing.T) {
	e := newEnv(t, text("pdf summary"))
	pdfPath := filepath.Join(e.work, "doc.pdf")
	if err := os.WriteFile(pdfPath, samplePDFBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	out, code := e.run("", "summarize this document", "-f", pdfPath)
	if code != ExitOK || out["answer"] != "pdf summary" {
		t.Fatalf("code=%d out=%v", code, out)
	}

	userMsg := findLastUserMessage(t, e.llm.reqs[0])
	parts, ok := userMsg["content"].([]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("expected 2 content parts [text, file], got %#v", userMsg["content"])
	}
	p0, _ := parts[0].(map[string]any)
	if p0["type"] != "text" || p0["text"] != "summarize this document" {
		t.Fatalf("part[0] mismatch: %#v", p0)
	}
	p1, _ := parts[1].(map[string]any)
	if p1["type"] != "file" {
		t.Fatalf("part[1] expected type=file, got %#v", p1)
	}
	fileObj, _ := p1["file"].(map[string]any)
	if fileObj["filename"] != "doc.pdf" {
		t.Fatalf("filename=%v, want doc.pdf", fileObj["filename"])
	}
	wantData := "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(samplePDFBytes)
	if fileObj["file_data"] != wantData {
		t.Fatalf("file_data mismatch:\ngot:  %v\nwant: %v", fileObj["file_data"], wantData)
	}
}

func TestMultimodalMixedTextAndImagePreservesOrder(t *testing.T) {
	e := newEnv(t, text("mixed ok"))
	notesPath := filepath.Join(e.work, "notes.txt")
	imgPath := filepath.Join(e.work, "sample.png")
	afterPath := filepath.Join(e.work, "after.md")

	if err := os.WriteFile(notesPath, []byte("first text file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imgPath, samplePNGBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(afterPath, []byte("second text file"), 0o600); err != nil {
		t.Fatal(err)
	}

	out, code := e.run("", "compare these", "-f", notesPath, "-f", imgPath, "-f", afterPath)
	if code != ExitOK || out["answer"] != "mixed ok" {
		t.Fatalf("code=%d out=%v", code, out)
	}

	userMsg := findLastUserMessage(t, e.llm.reqs[0])
	parts, ok := userMsg["content"].([]any)
	if !ok || len(parts) != 3 {
		t.Fatalf("expected 3 ordered parts [text, image_url, text], got %#v", userMsg["content"])
	}

	p0, _ := parts[0].(map[string]any)
	t0, _ := p0["text"].(string)
	if p0["type"] != "text" || !strings.Contains(t0, "compare these") || !strings.Contains(t0, "first text file") || strings.Contains(t0, "second text file") {
		t.Fatalf("part[0] unexpected: %#v", p0)
	}

	p1, _ := parts[1].(map[string]any)
	if p1["type"] != "image_url" {
		t.Fatalf("part[1] expected image_url, got %#v", p1)
	}

	p2, _ := parts[2].(map[string]any)
	t2, _ := p2["text"].(string)
	if p2["type"] != "text" || !strings.Contains(t2, "second text file") || strings.Contains(t2, "first text file") {
		t.Fatalf("part[2] unexpected: %#v", p2)
	}
}

func TestMultimodalAttachmentWithoutPromptText(t *testing.T) {
	e := newEnv(t, text("saw image"))
	imgPath := filepath.Join(e.work, "only.png")
	if err := os.WriteFile(imgPath, samplePNGBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	out, code := e.run("", "-f", imgPath)
	if code != ExitOK || out["answer"] != "saw image" {
		t.Fatalf("code=%d out=%v", code, out)
	}
	userMsg := findLastUserMessage(t, e.llm.reqs[0])
	parts, ok := userMsg["content"].([]any)
	if !ok || len(parts) != 1 {
		t.Fatalf("expected 1 image part, got %#v", userMsg["content"])
	}
	if p0, _ := parts[0].(map[string]any); p0["type"] != "image_url" {
		t.Fatalf("part[0] expected image_url, got %#v", p0)
	}
}

func TestMultimodalMissingFileReturnsExitIOAndAuditHasNoBase64(t *testing.T) {
	e := newEnv(t, text("ok"))
	if _, code := e.run("", "profile", "edit", "default", "--audit-content", "true"); code != ExitOK {
		t.Fatalf("enable audit content failed: %d", code)
	}

	// 1. Missing image file returns ExitIO with actionable error.
	missingPath := filepath.Join(e.work, "missing.png")
	out, code := e.run("", "describe", "-f", missingPath)
	if code != ExitIO {
		t.Fatalf("missing image exit=%d, want ExitIO (%d); out=%v", code, ExitIO, out)
	}
	errMsg, _ := out["error"].(string)
	if !strings.Contains(errMsg, "missing.png") {
		t.Fatalf("expected actionable error mentioning missing.png, got %q", errMsg)
	}

	// 2. Empty image file returns ExitIO.
	emptyPath := filepath.Join(e.work, "empty.png")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, code := e.run("", "describe", "-f", emptyPath); code != ExitIO {
		t.Fatalf("empty image exit=%d, want ExitIO (%d)", code, ExitIO)
	}

	// 3. Successful image + PDF request with audit.log_content=true must NEVER dump base64 into audit log.
	imgPath := filepath.Join(e.work, "sample.png")
	pdfPath := filepath.Join(e.work, "doc.pdf")
	if err := os.WriteFile(imgPath, samplePNGBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pdfPath, samplePDFBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	imgB64 := base64.StdEncoding.EncodeToString(samplePNGBytes)
	pdfB64 := base64.StdEncoding.EncodeToString(samplePDFBytes)

	if _, code := e.run("", "check both", "-f", imgPath, "-f", pdfPath); code != ExitOK {
		t.Fatalf("multimodal request failed: %d", code)
	}

	recs, err := readAudit(e.home)
	if err != nil {
		t.Fatalf("readAudit: %v", err)
	}
	if len(recs) == 0 {
		t.Fatalf("expected at least 1 audit record")
	}
	rawAudit, _ := json.Marshal(recs)
	auditStr := string(rawAudit)
	if strings.Contains(auditStr, imgB64) || strings.Contains(auditStr, pdfB64) || strings.Contains(auditStr, "base64,") {
		t.Fatalf("audit log must never contain base64 payload, got: %s", auditStr)
	}
	last := recs[len(recs)-1]
	if !strings.Contains(last.Prompt, "sample.png") || !strings.Contains(last.Prompt, "image/png") || !strings.Contains(last.Prompt, "doc.pdf") || !strings.Contains(last.Prompt, "application/pdf") {
		t.Fatalf("expected audit prompt metadata for attachments, got: %q", last.Prompt)
	}
}

func TestMultimodalWithSession(t *testing.T) {
	e := newEnv(t, text("first answer"), text("second answer"))
	imgPath := filepath.Join(e.work, "chart.png")
	if err := os.WriteFile(imgPath, samplePNGBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	out1, code1 := e.run("", "--session", "s-mm", "analyze chart", "-f", imgPath)
	if code1 != ExitOK || out1["answer"] != "first answer" || out1["session"] != "s-mm" {
		t.Fatalf("turn 1: code=%d out=%v", code1, out1)
	}
	out2, code2 := e.run("", "--session", "s-mm", "what trend?")
	if code2 != ExitOK || out2["answer"] != "second answer" {
		t.Fatalf("turn 2: code=%d out=%v", code2, out2)
	}
	if len(e.llm.reqs) != 2 {
		t.Fatalf("expected 2 LLM requests, got %d", len(e.llm.reqs))
	}
	msgs, _ := e.llm.reqs[1]["messages"].([]any)
	if len(msgs) < 4 {
		t.Fatalf("expected session history in turn 2, got %d messages", len(msgs))
	}
}

func TestExtractMediaFromBodyForACP(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString(samplePNGBytes)
	orig := map[string]any{
		"model": "mock",
		"messages": []any{
			map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{"type": "text", "text": "describe"},
					map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64," + b64}},
				},
			},
		},
	}

	sanitized, media := extractMediaFromBody(orig)
	if len(media) != 1 {
		t.Fatalf("expected 1 media block, got %d", len(media))
	}
	sanitizedJSON, _ := json.Marshal(sanitized)
	if strings.Contains(string(sanitizedJSON), b64) {
		t.Fatalf("sanitized body must not contain base64: %s", string(sanitizedJSON))
	}
	// Original body must remain untouched.
	origJSON, _ := json.Marshal(orig)
	if !strings.Contains(string(origJSON), b64) {
		t.Fatalf("original body was mutated")
	}
}
