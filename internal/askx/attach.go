package askx

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"
)

// Attach SRC (library) and -f (command): one repeatable way to attach an image or PDF. SRC is
//
//	a local path               shot.png
//	an http(s) URL             https://host/diagram.webp   (downloaded by askx, bytes embedded)
//	a data: URI                data:image/png;base64,...   (visible in argv and shell history: prefer - or b64:)
//	-                          stdin: raw image bytes, a data: URI, or base64 text
//	b64:PATH                   a file holding a data: URI or base64 text (no argv size limit)
//
// -f FILE stays: the same for media files, plus text files. Everything funnels into the
// same validation (type from magic bytes, size limit) and the same backend capability
// errors as -f.

const (
	attachPrefix = "\x00attach:" // sentinel used inside the files list so order is kept
	memPrefix    = "\x00mem:"
)

// MemMedia is in-memory media for the library API (no file, no URL).
type MemMedia struct {
	Name string // label only
	Data []byte // raw image/PDF bytes
	MIME string // optional; sniffed from the bytes when empty
}

func attachRef(src string) string { return attachPrefix + src }

var attachAllowedMIME = map[string]bool{"image/png": true, "image/jpeg": true, "image/webp": true, "image/gif": true, "application/pdf": true}

// partFromBytes validates raw media bytes (size, real type) and builds the ToolNexus part.
func partFromBytes(raw []byte, label, declared string) (tn.ContentPart, error) {
	if len(raw) == 0 {
		return tn.ContentPart{}, fmt.Errorf("%s: empty", label)
	}
	if int64(len(raw)) > maxMediaBytes() {
		return tn.ContentPart{}, fmt.Errorf("%s: %d MB exceeds the %d MB limit (set ASKX_MAX_IMAGE_MB to raise it)", label, len(raw)>>20, maxMediaBytes()>>20)
	}
	mime := sniffMIME(raw[:min(len(raw), 16)])
	if mime == "" || !attachAllowedMIME[mime] {
		return tn.ContentPart{}, fmt.Errorf("%s: not a supported image or PDF (png, jpeg, webp, gif, pdf)", label)
	}
	if declared != "" && declared != mime {
		return tn.ContentPart{}, fmt.Errorf("%s: declared %s but the content is %s", label, declared, mime)
	}
	part := tn.Bytes(raw, mime)
	if err := part.Validate(0); err != nil {
		return tn.ContentPart{}, fmt.Errorf("%s: %v", label, err)
	}
	return part, nil
}

// decodeInlineMedia accepts a data: URI, base64 text, or raw bytes.
func decodeInlineMedia(b []byte, label string) (tn.ContentPart, error) {
	s := strings.TrimSpace(string(b))
	declared := ""
	if strings.HasPrefix(s, "data:") {
		semi := strings.Index(s, ";base64,")
		if semi < 0 {
			return tn.ContentPart{}, fmt.Errorf("%s: data URI must be base64", label)
		}
		declared = s[5:semi]
		s = s[semi+len(";base64,"):]
	} else if sniffMIME(b[:min(len(b), 16)]) != "" {
		return partFromBytes(b, label, "")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
	if err != nil {
		return tn.ContentPart{}, fmt.Errorf("%s: not an image, a data URI or base64 text", label)
	}
	return partFromBytes(raw, label, declared)
}

// resolveAttachment turns one attachment source into a media part and a display label.
func resolveAttachment(src string, o IO) (tn.ContentPart, string, error) {
	switch {
	case src == "-":
		if o.Stdin == nil {
			return tn.ContentPart{}, "", errors.New("attach -: no stdin available")
		}
		b, err := io.ReadAll(io.LimitReader(o.Stdin, 2*maxMediaBytes()+1))
		if err != nil {
			return tn.ContentPart{}, "", fmt.Errorf("attach -: %v", err)
		}
		p, err := decodeInlineMedia(b, "stdin attachment")
		return p, "stdin", err
	case strings.HasPrefix(src, "data:"):
		p, err := decodeInlineMedia([]byte(src), "data URI attachment")
		return p, "data-uri", err
	case strings.HasPrefix(src, "b64:"):
		path := strings.TrimPrefix(src, "b64:")
		info, err := os.Stat(path)
		if err != nil {
			return tn.ContentPart{}, "", fmt.Errorf("attach %s: %v", src, err)
		}
		if info.Size() > 2*maxMediaBytes() {
			return tn.ContentPart{}, "", fmt.Errorf("attach %s: file is too large", src)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return tn.ContentPart{}, "", err
		}
		p, err := decodeInlineMedia(b, filepath.Base(path))
		return p, filepath.Base(path), err
	case strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://"):
		raw, err := fetchMedia(context.Background(), src)
		if err != nil {
			return tn.ContentPart{}, "", err
		}
		label := redactURL(src)
		p, err := partFromBytes(raw, label, "")
		return p, label, err
	}
	if _, ok := isMultimodalFile(src); !ok {
		return tn.ContentPart{}, "", fmt.Errorf("attach %s: not an image or PDF path (png, jpg, jpeg, webp, gif, pdf); a text file goes with -f", src)
	}
	p, err := loadMediaPart(src)
	return p, filepath.Base(src), err
}

func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "url"
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	return u.String()
}

func blockedIP(ip net.IP) bool {
	return ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast() || ip.Equal(net.IPv4bcast)
}

// fetchMedia downloads one http(s) resource safely: no credentials or cookies are sent or
// kept, redirects are limited and stay http(s), private/loopback/link-local addresses are
// refused at connect time (so DNS rebinding cannot bypass the check) unless
// ASKX_ALLOW_PRIVATE_URLS=1, the response is bounded, and the type comes from the bytes.
func fetchMedia(ctx context.Context, raw string) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("attachment URL must be http(s): %s", redactURL(raw))
	}
	if u.User != nil {
		return nil, errors.New("attachment URL must not contain credentials (user:pass@host)")
	}
	allowPrivate := os.Getenv("ASKX_ALLOW_PRIVATE_URLS") == "1"
	timeout := 20 * time.Second
	if v, err := strconv.Atoi(os.Getenv("ASKX_FETCH_TIMEOUT_S")); err == nil && v > 0 {
		timeout = time.Duration(v) * time.Second
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, _ := net.SplitHostPort(address)
		if !allowPrivate && blockedIP(net.ParseIP(host)) {
			return fmt.Errorf("refusing to connect to a private or local address (%s); set ASKX_ALLOW_PRIVATE_URLS=1 to allow", host)
		}
		return nil
	}}
	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy: nil, DialContext: dialer.DialContext, TLSHandshakeTimeout: 10 * time.Second,
			ResponseHeaderTimeout: 15 * time.Second, DisableKeepAlives: true,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("redirect to a non-http(s) URL refused")
			}
			if req.URL.User != nil {
				return errors.New("redirect carries credentials; refused")
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "askx/"+Version)
	req.Header.Set("Accept", "image/*,application/pdf")
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // drops the URL (and any query token) from the message
		}
		return nil, fmt.Errorf("fetch %s: %v", redactURL(raw), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: HTTP %d", redactURL(raw), resp.StatusCode)
	}
	if resp.ContentLength > maxMediaBytes() {
		return nil, fmt.Errorf("fetch %s: %d MB exceeds the %d MB limit", redactURL(raw), resp.ContentLength>>20, maxMediaBytes()>>20)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxMediaBytes()+1))
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %v", redactURL(raw), err)
	}
	if int64(len(b)) > maxMediaBytes() {
		return nil, fmt.Errorf("fetch %s: larger than the %d MB limit", redactURL(raw), maxMediaBytes()>>20)
	}
	return b, nil
}
