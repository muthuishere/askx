package askx

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tn "github.com/muthuishere/toolnexus/golang"
)

var pngHead = []byte("\x89PNG\r\n\x1a\n0000000000")

func TestValidateMediaFile(t *testing.T) {
	d := t.TempDir()
	ok := filepath.Join(d, "a.png")
	os.WriteFile(ok, pngHead, 0o644)
	if err := validateMediaFile(ok); err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(d, "b.png")
	os.WriteFile(fake, []byte("not a png at all"), 0o644)
	if err := validateMediaFile(fake); err == nil || !strings.Contains(err.Error(), "content is") {
		t.Errorf("fake png: %v", err)
	}
	jpgAsPng := filepath.Join(d, "c.png")
	os.WriteFile(jpgAsPng, []byte("\xff\xd8\xff\xe0aaaaaaaaaaaa"), 0o644)
	if validateMediaFile(jpgAsPng) == nil {
		t.Error("mismatched type must fail")
	}
	t.Setenv("ASKX_MAX_IMAGE_MB", "1")
	big := filepath.Join(d, "big.png")
	os.WriteFile(big, append(pngHead, make([]byte, 2<<20)...), 0o644)
	if err := validateMediaFile(big); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Errorf("size: %v", err)
	}
	if validateMediaFile(filepath.Join(d, "x.bmp")) == nil {
		t.Error("unsupported type")
	}
	if sniffMIME([]byte("RIFF\x00\x00\x00\x00WEBPVP8 ")) != "image/webp" {
		t.Error("webp sniff")
	}
}

func imgBody() map[string]any {
	url := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngHead)
	return map[string]any{"messages": []any{map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "text", "text": "what?"},
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": url}},
	}}}}
}

func TestBackendsWithoutImageSupportFailExplicitly(t *testing.T) {
	ca := &cliAdapter{bin: "claude", args: []string{"-p"}, stdin: true}
	if _, err := ca.Generate(tn.InProcessRequest{Body: imgBody()}); err == nil || !errors.Is(err, ErrConfig) || !strings.Contains(err.Error(), "not sent anywhere") {
		t.Errorf("cli without images: %v", err)
	}
	d := &devinClient{}
	if _, err := d.GenerateStream(nil, tn.InProcessRequest{Body: imgBody()}, nil); err == nil || !strings.Contains(err.Error(), "native devin") {
		t.Errorf("devin: %v", err)
	}
}

func TestMaterializeImagesAndNoBase64InPrompt(t *testing.T) {
	san, media := extractMediaFromBody(imgBody())
	if len(media) != 1 {
		t.Fatal("media not extracted")
	}
	paths, cleanup, err := materializeImages(media, "", false)
	if err != nil || len(paths) != 1 || !strings.HasSuffix(paths[0], ".png") {
		t.Fatalf("%v %v", err, paths)
	}
	b, _ := os.ReadFile(paths[0])
	if string(b) != string(pngHead) {
		t.Error("file content must match the image")
	}
	cleanup()
	if _, err := os.Stat(paths[0]); err == nil {
		t.Error("temp image must be removed")
	}
	if strings.Contains(strings.ToLower(describeAny(san)), "ivbor") {
		t.Error("sanitized body still carries base64")
	}
	if _, _, err := materializeImages([]any{map[string]any{"type": "file"}}, "", false); err == nil {
		t.Error("non-image must be refused")
	}
}

func describeAny(v any) string {
	return strings.TrimSpace(strings.Join(strings.Fields(sprint(v)), " "))
}
func sprint(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestSessionShowDescribesImagesWithoutData(t *testing.T) {
	h := t.TempDir()
	st, _ := tn.NewFileConversationStore(sessionDir(h))
	st.Save("im", []any{
		map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "text", "text": "look"},
			map[string]any{"type": "image", "mimeType": "image/png", "data": strings.Repeat("A", 4096)},
		}},
		map[string]any{"role": "assistant", "content": "a picture"},
	})
	m, _, err := SessionMessages(h, "im")
	if err != nil || !strings.Contains(m[0].Text, "[image image/png ~3KB]") || strings.Contains(m[0].Text, "AAAA") {
		t.Fatalf("%v %q", err, m[0].Text)
	}
	if _, err := SessionRewind(h, "im", "1", true); err != nil {
		t.Fatal(err)
	}
}
