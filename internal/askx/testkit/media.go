package testkit

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	tn "github.com/muthuishere/toolnexus/golang"
)

// Shape is how a mock media client hands back the file it made. Real clients
// do all three, depending on the provider and its configuration.
type Shape string

const (
	// Inline returns the bytes as base64 in MediaFile.Data.
	Inline Shape = "inline"
	// OnDisk writes the file under Dir and returns MediaFile.Path.
	OnDisk Shape = "path"
	// Remote returns MediaFile.URL, which points at nothing real.
	Remote Shape = "url"
)

// TinyPNG is a valid 1x1 PNG, the default image a mock media client returns.
var TinyPNG = mustDecode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==")

// TinyMP4 is a few bytes with an MP4 "ftyp" box: it is not playable, and does
// not need to be.
var TinyMP4 = []byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom")

func mustDecode(s string) []byte {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// MediaCallRecord is one verb call a mock media client served.
type MediaCallRecord struct {
	Verb string
	Args map[string]any
}

// MediaMock is a ToolNexus custom media client that returns a fixed file and
// optional provider-reported usage. It serves the image and video verbs.
type MediaMock struct {
	tn.UnsupportedMedia

	// ClientName is Name(); default "mock-media".
	ClientName string
	// Verbs it supports; default image and video.
	Verbs []string
	// ImageBytes and VideoBytes are the files returned; defaults TinyPNG and
	// TinyMP4.
	ImageBytes, VideoBytes []byte
	// Shape is how the file is returned; default Inline.
	Shape Shape
	// Dir is where OnDisk files are written; default a test temp dir.
	Dir string
	// Usage is reported with every result. Nil: the provider reports none.
	Usage *tn.MediaUsage
	// Unavailable makes every call fail as "unavailable", so a router falls
	// through to the next client.
	Unavailable bool
	// Err, when set, makes every call fail with it (not unavailable).
	Err error

	t     testing.TB
	mu    sync.Mutex
	calls []MediaCallRecord
	seq   int
}

// NewMediaMock returns a mock media client with the defaults.
func NewMediaMock(t testing.TB) *MediaMock { return &MediaMock{t: t} }

// Name implements tn.MediaClient.
func (m *MediaMock) Name() string {
	if m.ClientName == "" {
		return "mock-media"
	}
	return m.ClientName
}

// Supports implements tn.MediaClient.
func (m *MediaMock) Supports(verb string) bool {
	verbs := m.Verbs
	if len(verbs) == 0 {
		verbs = []string{"image", "video"}
	}
	for _, v := range verbs {
		if v == verb {
			return true
		}
	}
	return false
}

// Calls returns every verb call served so far.
func (m *MediaMock) Calls() []MediaCallRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]MediaCallRecord(nil), m.calls...)
}

// Image implements tn.MediaClient.
func (m *MediaMock) Image(_ context.Context, args map[string]any, _ tn.MediaCall) (tn.MediaResult, error) {
	b := m.ImageBytes
	if b == nil {
		b = TinyPNG
	}
	return m.serve("image", args, "image", "image/png", ".png", b)
}

// Video implements tn.MediaClient.
func (m *MediaMock) Video(_ context.Context, args map[string]any, _ tn.MediaCall) (tn.MediaResult, error) {
	b := m.VideoBytes
	if b == nil {
		b = TinyMP4
	}
	return m.serve("video", args, "file", "video/mp4", ".mp4", b)
}

func (m *MediaMock) serve(verb string, args map[string]any, typ, mime, ext string, data []byte) (tn.MediaResult, error) {
	m.mu.Lock()
	m.calls = append(m.calls, MediaCallRecord{Verb: verb, Args: args})
	m.seq++
	n := m.seq
	m.mu.Unlock()

	switch {
	case m.Unavailable:
		return tn.MediaResult{}, tn.MediaUnavailable(m.Name() + ": no credits")
	case m.Err != nil:
		return tn.MediaResult{}, m.Err
	}
	f := tn.MediaFile{Type: typ, MimeType: mime}
	switch m.Shape {
	case OnDisk:
		dir := m.Dir
		if dir == "" {
			dir = m.t.TempDir()
		}
		p := filepath.Join(dir, verb+"-"+strconv.Itoa(n)+ext)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			return tn.MediaResult{}, err
		}
		f.Path = p
	case Remote:
		f.URL = "https://media.invalid/" + verb + ext
	default:
		f.Data = base64.StdEncoding.EncodeToString(data)
	}
	return tn.MediaResult{Files: []tn.MediaFile{f}, Status: "completed", JobID: "mock-job", Usage: m.Usage}, nil
}
