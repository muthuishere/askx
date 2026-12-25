package askx

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	tn "github.com/muthuishere/toolnexus/golang"
)

// A decision about an image, an audio clip, a video or a PDF (spec section 3). A file stands in the
// state of the question where its text would; what carries it to the model depends on the provider:
// ToolNexus lifts the images of a state into the request of the backends that take them, and the
// gemini provider (gemini.go) sends every type. A provider that cannot take a file is an error
// before anything is sent, never an answer about a file the model did not see.

// decideMedia is one such file: its bytes, or a URL that the provider fetches.
type decideMedia struct {
	Name string `json:"name"`
	MIME string `json:"type"`
	URL  string `json:"-"`
	Data []byte `json:"-"`
	// key names the file in the state. TypeSafe puts the image wherever its reference occurs in the
	// request's text, so the name must be one that no question contains by accident.
	key string
}

// What a request can carry inline (ai.google.dev/gemini-api/docs/decisions-api, 2026-12-25).
const (
	maxDecideInline = 100 << 20 // base64 bytes of all files
	maxDecidePDF    = 50 << 20
)

// kind is image, audio, video or document.
func (m *decideMedia) kind() string { return mediaKindOfMIME(m.MIME) }

func mediaKindOfMIME(mime string) string {
	if mime == "application/pdf" {
		return "document"
	}
	switch k, _, _ := strings.Cut(mime, "/"); k {
	case "image", "audio", "video":
		return k
	}
	return ""
}

var decideMIMEByExt = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".gif": "image/gif",
	".bmp": "image/bmp", ".tif": "image/tiff", ".tiff": "image/tiff", ".heic": "image/heic", ".heif": "image/heif",
	".wav": "audio/wav", ".mp3": "audio/mp3", ".aif": "audio/aiff", ".aiff": "audio/aiff", ".aac": "audio/aac",
	".ogg": "audio/ogg", ".oga": "audio/ogg", ".flac": "audio/flac", ".m4a": "audio/m4a", ".opus": "audio/opus",
	".mp4": "video/mp4", ".m4v": "video/mp4", ".mpeg": "video/mpeg", ".mpg": "video/mpeg", ".mov": "video/mov",
	".avi": "video/avi", ".webm": "video/webm", ".wmv": "video/wmv", ".flv": "video/x-flv", ".3gp": "video/3gpp",
	".pdf": "application/pdf",
}

// decideMIMEBySniff maps what http.DetectContentType calls a type to the name the API takes.
var decideMIMEBySniff = map[string]string{
	"image/png": "image/png", "image/jpeg": "image/jpeg", "image/webp": "image/webp", "image/gif": "image/gif",
	"image/bmp": "image/bmp", "application/pdf": "application/pdf", "audio/wave": "audio/wav", "audio/aiff": "audio/aiff",
	"audio/mpeg": "audio/mp3", "application/ogg": "audio/ogg", "video/mp4": "video/mp4", "video/webm": "video/webm",
	"video/avi": "video/avi",
}

func isWebURL(s string) bool {
	return strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")
}

// decideURL reads src as a URL, or as TYPE:URL for one whose path has no file extension. ok is
// false when it is neither.
func decideURL(src string) (m *decideMedia, ok bool, err error) {
	declared, link := "", src
	if t, u, cut := strings.Cut(src, ":"); cut && mediaKindOfMIME(t) != "" && isWebURL(u) {
		declared, link = t, u
	}
	if !isWebURL(link) {
		return nil, false, nil
	}
	u, err := url.Parse(link)
	if err != nil || u.Host == "" {
		return nil, true, usageErr("-f: not a usable URL")
	}
	if u.User != nil {
		return nil, true, usageErr("-f: the URL must not contain credentials (user:pass@host)")
	}
	mime := declared
	if h := strings.ToLower(u.Hostname()); mime == "" && (h == "youtu.be" || h == "youtube.com" || strings.HasSuffix(h, ".youtube.com")) {
		mime = "video/mp4"
	}
	if mime == "" {
		mime = decideMIMEByExt[strings.ToLower(path.Ext(u.Path))]
	}
	if mime == "" {
		return nil, true, usageErr("-f %s: the URL has no known file extension; put its type first, for example -f video/mp4:https://...", redactURL(link))
	}
	return &decideMedia{Name: redactURL(link), MIME: mime, URL: link}, true, nil
}

// decideMediaFrom tells what bytes are: a file for the model to look at, or nil for text. name may
// be a path; its extension decides only what the bytes do not say.
func decideMediaFrom(name string, b []byte) (*decideMedia, error) {
	det, _, _ := strings.Cut(http.DetectContentType(b), ";")
	byExt, bySniff := decideMIMEByExt[strings.ToLower(filepath.Ext(name))], decideMIMEBySniff[det]
	mime := byExt
	switch {
	case byExt != "" && strings.HasPrefix(det, "text/"):
		return nil, usageErr("%s is named like %s but its content is text", name, byExt)
	case byExt == "" || mediaKindOfMIME(bySniff) == "image" || mediaKindOfMIME(bySniff) == "document":
		mime = bySniff // a PNG saved as .jpg is a PNG
	}
	if byExt == "" && isText(b) && sniffMIME(b[:min(len(b), 16)]) == "" {
		mime = "" // a text that starts with BM or ID3 is not a bitmap or an MP3
	}
	if mime == "" {
		if isText(b) {
			return nil, nil
		}
		return nil, usageErr("%s is not text, and not an image, audio, video or PDF type that askx knows", name)
	}
	if mime == "application/pdf" && len(b) > maxDecidePDF {
		return nil, usageErr("%s: a PDF can be at most %d MB; put a larger one behind a URL", name, maxDecidePDF>>20)
	}
	return &decideMedia{Name: name, MIME: mime, Data: b}, nil
}

// readDecideFile reads a file a decision is about: its text, or the file itself.
func readDecideFile(p string) (string, *decideMedia, error) {
	st, err := os.Stat(p)
	if err != nil {
		return "", nil, ioErr("read input %s: %v", p, err)
	}
	media := decideMIMEByExt[strings.ToLower(filepath.Ext(p))] != ""
	if media && st.Size() == 0 {
		return "", nil, ioErr("read input %s: file is empty", p)
	}
	if st.Size() > maxDecideInline {
		return "", nil, usageErr("%s: %d MB is too large to send; put it behind a URL", p, st.Size()>>20)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return "", nil, ioErr("read input %s: %v", p, err)
	}
	m, err := decideMediaFrom(p, b)
	if err != nil || m != nil {
		return "", m, err
	}
	return string(b), nil, nil
}

// readAttached reads an Attach source or a Media of the library, which are never text.
func (r *run) readAttached(ref string) (*decideMedia, error) {
	if src := strings.TrimPrefix(ref, attachPrefix); src != ref {
		if m, ok, err := decideURL(src); ok {
			return m, err
		}
		if src != "-" && !strings.HasPrefix(src, "data:") && !strings.HasPrefix(src, "b64:") {
			_, m, err := readDecideFile(src)
			if err == nil && m == nil {
				err = usageErr("attach %s: this is a text file; give it with File", src)
			}
			return m, err
		}
	} else {
		for i, m := range r.o.media {
			if ref != fmt.Sprintf("%s%d", memPrefix, i) || m.MIME == "" || attachAllowedMIME[m.MIME] {
				continue
			}
			if mediaKindOfMIME(m.MIME) == "" || len(m.Data) == 0 { // audio, video: the caller says what it is
				return nil, usageErr("%s: needs bytes and an image, audio, video or PDF type", firstNonEmpty(m.Name, "media"))
			}
			return &decideMedia{Name: firstNonEmpty(m.Name, "media"), MIME: m.MIME, Data: m.Data}, nil
		}
	}
	part, label, err := resolveRef(ref, IO{Stdin: r.o.stdin, media: r.o.media})
	if err != nil {
		return nil, ioErr("%v", err)
	}
	b, err := base64.StdEncoding.DecodeString(part.Data)
	if err != nil {
		return nil, ioErr("%s: %v", label, err)
	}
	return &decideMedia{Name: label, MIME: part.MimeType, Data: b}, nil
}

// files are the images, audio, videos and PDFs of a call.
func (c *decideCall) files() []*decideMedia {
	var out []*decideMedia
	for _, e := range c.evidence {
		if e.Media != nil {
			out = append(out, e.Media)
		}
	}
	for _, it := range c.items {
		if it.media != nil {
			out = append(out, it.media)
		}
	}
	return out
}

// takes says whether the source can carry every file of a call.
func (ds *decisionSource) takes(files []*decideMedia) error {
	if len(files) == 0 {
		return nil
	}
	p := ds.profile
	no := func(m *decideMedia, why string) error {
		return fmt.Errorf("profile %q cannot decide about %s (%s): %s; nothing was sent. Use a decision profile with provider: gemini, which takes images, audio, video and PDFs", ds.name, m.Name, m.MIME, why)
	}
	if p.Does != DoesDecision {
		return no(files[0], "a text profile decides about text only")
	}
	if p.Provider == providerGemini {
		return nil
	}
	backend := tn.ClassifierBackends[tn.ClassifierBackend(p.Provider)]
	images := backend.Supports != nil && backend.Supports(firstNonEmpty(ds.model, backend.Model)).Images
	for _, m := range files {
		switch {
		case !images:
			return no(m, "provider "+p.Provider+" takes text only")
		case m.MIME != "image/png" && m.MIME != "image/jpeg":
			return no(m, "provider "+p.Provider+" takes text, PNG and JPEG")
		case m.URL != "":
			return no(m, "provider "+p.Provider+" does not fetch a URL, so give the file")
		}
	}
	return nil
}

// withImages puts the images of a state in the form ToolNexus lifts into the request. The gemini
// provider reads the files as they are.
func (ds *decisionSource) withImages(state map[string]any) map[string]any {
	if ds.profile.Provider == providerGemini {
		return state
	}
	out, _ := walkMedia(state, func(m *decideMedia) any { return tn.Bytes(m.Data, m.MIME) }).(map[string]any)
	return out
}

// walkMedia copies a state with every file in it replaced.
func walkMedia(v any, f func(*decideMedia) any) any {
	switch x := v.(type) {
	case *decideMedia:
		return f(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = walkMedia(e, f)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = walkMedia(e, f)
		}
		return out
	}
	return v
}
