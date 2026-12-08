package askx

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAttachSourcesAllResolveToTheSameImage(t *testing.T) {
	d := t.TempDir()
	path := filepath.Join(d, "a.png")
	os.WriteFile(path, pngHead, 0o644)
	b64 := base64.StdEncoding.EncodeToString(pngHead)
	b64file := filepath.Join(d, "a.b64")
	os.WriteFile(b64file, []byte("data:image/png;base64,"+b64+"\n"), 0o644)
	srcs := map[string]IO{
		path:                           {},
		"data:image/png;base64," + b64: {},
		"b64:" + b64file:               {},
		"-":                            {Stdin: strings.NewReader(b64)},
	}
	for src, o := range srcs {
		p, _, err := resolveAttachment(src, o)
		if err != nil || p.MimeType != "image/png" {
			t.Errorf("%.30s: %v %q", src, err, p.MimeType)
		}
	}
	// raw bytes on stdin
	if p, _, err := resolveAttachment("-", IO{Stdin: strings.NewReader(string(pngHead))}); err != nil || p.MimeType != "image/png" {
		t.Errorf("raw stdin: %v", err)
	}
	// declared type must match content
	if _, _, err := resolveAttachment("data:image/jpeg;base64,"+b64, IO{}); err == nil {
		t.Error("declared jpeg with png content must fail")
	}
	if _, _, err := resolveAttachment("data:image/png;base64,AAAA", IO{}); err == nil {
		t.Error("non-image bytes must fail")
	}
	if _, _, err := resolveAttachment(filepath.Join(d, "notes.txt"), IO{}); err == nil || !strings.Contains(err.Error(), "-f") {
		t.Errorf("text path via --attach should point at -f: %v", err)
	}
}

func TestFetchMediaIsBoundedAndPrivateByDefault(t *testing.T) {
	var gotAuth, gotCookie string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotCookie = r.Header.Get("Authorization"), r.Header.Get("Cookie")
		switch r.URL.Path {
		case "/ok.png":
			w.Write(pngHead)
		case "/big.png":
			w.Write(append(pngHead, make([]byte, 2<<20)...))
		case "/redir":
			http.Redirect(w, r, "file:///etc/passwd", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	// loopback is refused by default
	if _, err := fetchMedia(nil2(), srv.URL+"/ok.png"); err == nil || !strings.Contains(err.Error(), "private or local") {
		t.Fatalf("loopback must be refused by default: %v", err)
	}
	t.Setenv("ASKX_ALLOW_PRIVATE_URLS", "1")
	b, err := fetchMedia(nil2(), srv.URL+"/ok.png")
	if err != nil || string(b) != string(pngHead) {
		t.Fatalf("%v", err)
	}
	if gotAuth != "" || gotCookie != "" {
		t.Error("no credentials may be sent")
	}
	t.Setenv("ASKX_MAX_IMAGE_MB", "1")
	if _, err := fetchMedia(nil2(), srv.URL+"/big.png"); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Errorf("size bound: %v", err)
	}
	if _, err := fetchMedia(nil2(), srv.URL+"/missing"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("status: %v", err)
	}
	if _, err := fetchMedia(nil2(), srv.URL+"/redir"); err == nil {
		t.Error("redirect to file:// must be refused")
	}
	if _, err := fetchMedia(nil2(), "http://user:pw@example.com/x.png"); err == nil || strings.Contains(err.Error(), "pw") {
		t.Errorf("credentials in URL: %v", err)
	}
	if _, err := fetchMedia(nil2(), "ftp://example.com/x.png"); err == nil {
		t.Error("ftp must be refused")
	}
	if got := redactURL("https://h/p.png?token=SECRET#f"); strings.Contains(got, "SECRET") {
		t.Errorf("query must not be logged: %s", got)
	}
}

func TestLibraryMediaAndAttachments(t *testing.T) {
	d := t.TempDir()
	path := filepath.Join(d, "a.png")
	os.WriteFile(path, pngHead, 0o644)
	files := withAttach([]string{}, []string{path})
	inp, err := buildInputWithTemplate("", []string{"describe"}, append(files, memPrefix+"0"), IO{media: []MemMedia{{Name: "mem.png", Data: pngHead}}})
	if err != nil || !inp.hasMedia || len(inp.parts) != 3 {
		t.Fatalf("%v parts=%d", err, len(inp.parts))
	}
	if _, err := buildInputWithTemplate("", nil, []string{memPrefix + "9"}, IO{}); err == nil {
		t.Error("bad mem ref must error")
	}
}

func nil2() context.Context { return context.Background() }
