package askx

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// Files given to -f that are images or PDFs travel to the model as media, not as text.

// samplePNG is a small binary payload with a valid PNG signature.
var samplePNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
	0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53,
	0xde, 0xff, 0xfe, 0x80,
}

var samplePDF = []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\n%%EOF\n")

// lastUserParts is the content blocks of the last user message that is not a tool result.
func lastUserParts(t *testing.T, r testkit.Request) []map[string]any {
	t.Helper()
	msgs := r.Messages()
	for i := len(msgs) - 1; i >= 0; i-- {
		m, _ := msgs[i].(map[string]any)
		if m["role"] != "user" {
			continue
		}
		blocks, ok := m["content"].([]any)
		if !ok {
			t.Fatalf("the user message has no content blocks: %#v", m["content"])
		}
		var out []map[string]any
		for _, b := range blocks {
			bb, _ := b.(map[string]any)
			out = append(out, bb)
		}
		return out
	}
	t.Fatalf("no user message in %#v", msgs)
	return nil
}

func TestS16_0_Media_AnImageGoesToTheModelAsAnImageOnBothWires(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString(samplePNG)
	for _, w := range testkit.Wires {
		t.Run(string(w), func(t *testing.T) {
			e := newEnv(t)
			llm := e.mock("m", w, say("a red pixel"))
			e.writeFile("sample.png", string(samplePNG))
			r, o := e.ask("", "describe this image", "-f", "sample.png")
			if o.code != 0 || r.Answer != "a red pixel" || llm.Hits() != 1 {
				t.Fatalf("%+v %+v", r, o)
			}
			parts := lastUserParts(t, llm.Last())
			if len(parts) != 2 || parts[0]["type"] != "text" || parts[0]["text"] != "describe this image" {
				t.Fatalf("parts = %#v", parts)
			}
			switch w {
			case testkit.OpenAI:
				img, _ := parts[1]["image_url"].(map[string]any)
				if parts[1]["type"] != "image_url" || img["url"] != "data:image/png;base64,"+b64 {
					t.Fatalf("part 1 = %#v", parts[1])
				}
			case testkit.Anthropic:
				src, _ := parts[1]["source"].(map[string]any)
				if parts[1]["type"] != "image" || src["type"] != "base64" || src["media_type"] != "image/png" || src["data"] != b64 {
					t.Fatalf("part 1 = %#v", parts[1])
				}
			}
		})
	}
}

func TestS16_0_Media_TheExtensionPicksTheMimeType(t *testing.T) {
	for file, mime := range map[string]string{
		"a.png": "image/png", "b.jpg": "image/jpeg", "c.jpeg": "image/jpeg", "d.webp": "image/webp", "e.gif": "image/gif",
		"UPPER.PNG": "image/png", "Photo.JPEG": "image/jpeg",
	} {
		t.Run(file, func(t *testing.T) {
			e := newEnv(t)
			llm := e.mock("m", testkit.OpenAI, say("ok"))
			e.writeFile(file, string(magicFor(mime)))
			if o := e.run("", "inspect", "-f", file); o.code != 0 {
				t.Fatalf("%+v", o)
			}
			parts := lastUserParts(t, llm.Last())
			img, _ := parts[len(parts)-1]["image_url"].(map[string]any)
			if url, _ := img["url"].(string); !strings.HasPrefix(url, "data:"+mime+";base64,") {
				t.Fatalf("url = %q", url)
			}
		})
	}
}

func TestS16_0_Media_APdfGoesAsAFile(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("pdf summary"))
	e.writeFile("doc.pdf", string(samplePDF))
	if o := e.run("", "summarize this document", "-f", "doc.pdf"); o.code != 0 || o.stdout != "pdf summary\n" {
		t.Fatalf("%+v", o)
	}
	parts := lastUserParts(t, llm.Last())
	file, _ := parts[1]["file"].(map[string]any)
	if len(parts) != 2 || parts[1]["type"] != "file" || file["filename"] != "doc.pdf" ||
		file["file_data"] != "data:application/pdf;base64,"+base64.StdEncoding.EncodeToString(samplePDF) {
		t.Fatalf("parts = %#v", parts)
	}
}

func TestS16_0_Media_TextAndImageKeepTheirOrder(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("mixed ok"))
	e.writeFile("notes.txt", "first text file")
	e.writeFile("sample.png", string(samplePNG))
	e.writeFile("after.md", "second text file")
	if o := e.run("", "compare these", "-f", "notes.txt", "-f", "sample.png", "-f", "after.md"); o.code != 0 {
		t.Fatalf("%+v", o)
	}
	parts := lastUserParts(t, llm.Last())
	if len(parts) != 3 {
		t.Fatalf("parts = %#v", parts)
	}
	t0, _ := parts[0]["text"].(string)
	t2, _ := parts[2]["text"].(string)
	if !strings.Contains(t0, "compare these") || !strings.Contains(t0, "first text file") || strings.Contains(t0, "second text file") ||
		parts[1]["type"] != "image_url" || !strings.Contains(t2, "second text file") || strings.Contains(t2, "first text file") {
		t.Fatalf("parts = %#v", parts)
	}
}

func TestS16_0_Media_AnImageAloneNeedsNoPrompt(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("saw image"))
	e.writeFile("only.png", string(samplePNG))
	if o := e.run("", "-f", "only.png"); o.code != 0 || o.stdout != "saw image\n" {
		t.Fatalf("%+v", o)
	}
	if parts := lastUserParts(t, llm.Last()); len(parts) != 1 || parts[0]["type"] != "image_url" {
		t.Fatalf("parts = %#v", parts)
	}
}

func TestS12_Exit_AMissingOrEmptyImageIsExit5AndTheAuditNeverHoldsBase64(t *testing.T) {
	e := newEnv(t)
	e.set("audit: {content: true}")
	llm := e.mock("m", testkit.OpenAI, say("ok"))

	r, o := e.ask("", "describe", "-f", "missing.png")
	if o.code != ExitIO || !strings.Contains(r.Error, "missing.png") {
		t.Fatalf("a missing file names itself: %+v %+v", r, o)
	}
	e.writeFile("empty.png", "")
	if o := e.run("", "describe", "-f", "empty.png"); o.code != ExitIO {
		t.Fatalf("an empty image: %+v", o)
	}
	if llm.Hits() != 0 {
		t.Fatalf("nothing may be sent when an input cannot be read (%d hits)", llm.Hits())
	}

	e.writeFile("sample.png", string(samplePNG))
	e.writeFile("doc.pdf", string(samplePDF))
	if o := e.run("", "check both", "-f", "sample.png", "-f", "doc.pdf"); o.code != 0 {
		t.Fatalf("%+v", o)
	}
	raw, _ := json.Marshal(e.auditRecords())
	for _, bad := range []string{base64.StdEncoding.EncodeToString(samplePNG), base64.StdEncoding.EncodeToString(samplePDF), "base64,"} {
		if strings.Contains(string(raw), bad) {
			t.Fatalf("the audit log must never hold a media payload: %s", raw)
		}
	}
	last := e.lastAudit()
	for _, want := range []string{"sample.png", "image/png", "doc.pdf", "application/pdf"} {
		if !strings.Contains(last.Prompt, want) {
			t.Fatalf("the audit prompt names each attachment (%q missing): %q", want, last.Prompt)
		}
	}
}

func TestS16_0_Media_AnImageInASessionStaysInTheHistory(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("first answer"), say("second answer"))
	e.writeFile("chart.png", string(samplePNG))
	r1, _ := e.ask("", "--session", "s-mm", "analyze chart", "-f", "chart.png")
	r2, _ := e.ask("", "--session", "s-mm", "what trend?")
	if r1.Answer != "first answer" || r1.Session != "s-mm" || r2.Answer != "second answer" || llm.Hits() != 2 {
		t.Fatalf("%+v %+v", r1, r2)
	}
	if n := len(llm.Last().Messages()); n < 4 {
		t.Fatalf("the second call must carry the first exchange, got %d messages", n)
	}
}

func TestS16_3_Media_TheBodyForAnAcpAgentCarriesNoBase64AndTheOriginalIsKept(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString(samplePNG)
	orig := map[string]any{"model": "mock", "messages": []any{map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "text", "text": "describe"},
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64," + b64}},
	}}}}
	sanitized, media := extractMediaFromBody(orig)
	if len(media) != 1 {
		t.Fatalf("%d media blocks", len(media))
	}
	if s, _ := json.Marshal(sanitized); strings.Contains(string(s), b64) {
		t.Fatalf("the body for the agent must not hold the payload: %s", s)
	}
	if o, _ := json.Marshal(orig); !strings.Contains(string(o), b64) {
		t.Fatal("the original body was changed")
	}
}
