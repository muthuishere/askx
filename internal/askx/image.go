package askx

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Image input: validation, and handing images to backends that cannot take an inline
// OpenAI image_url part. askx never drops an image silently and never sends it to another
// service: a backend that cannot take images returns an explicit error.

const defaultMaxMediaBytes = 20 << 20 // 20 MiB per file

func maxMediaBytes() int64 {
	if v := os.Getenv("ASKX_MAX_IMAGE_MB"); v != "" {
		var mb int64
		if _, err := fmt.Sscan(v, &mb); err == nil && mb > 0 {
			return mb << 20
		}
	}
	return defaultMaxMediaBytes
}

// sniffMIME identifies the real type from magic bytes (PNG, JPEG, WebP, GIF, PDF).
func sniffMIME(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(b, []byte("\xff\xd8\xff")):
		return "image/jpeg"
	case len(b) > 12 && bytes.Equal(b[0:4], []byte("RIFF")) && bytes.Equal(b[8:12], []byte("WEBP")):
		return "image/webp"
	case bytes.HasPrefix(b, []byte("GIF87a")) || bytes.HasPrefix(b, []byte("GIF89a")):
		return "image/gif"
	case bytes.HasPrefix(b, []byte("%PDF-")):
		return "application/pdf"
	}
	return ""
}

// validateMediaFile checks size and that the content matches the extension.
func validateMediaFile(path string) error {
	ext := strings.ToLower(filepath.Ext(path))
	want, ok := multimodalExtensions[ext]
	if !ok {
		return fmt.Errorf("%s: unsupported attachment type %q (images: png, jpg, jpeg, webp, gif; documents: pdf)", path, ext)
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Size() > maxMediaBytes() {
		return fmt.Errorf("%s: %d MB exceeds the %d MB limit (set ASKX_MAX_IMAGE_MB to raise it)", path, info.Size()>>20, maxMediaBytes()>>20)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 16)
	n, _ := f.Read(head)
	if got := sniffMIME(head[:n]); got != want {
		return fmt.Errorf("%s: extension says %s but the content is %s", path, want, firstNonEmpty(got, "not a recognised image/PDF"))
	}
	return nil
}

func bodyHasMedia(body map[string]any) bool {
	_, m := extractMediaFromBody(body)
	return len(m) > 0
}

// errNoMedia is returned by backends that cannot take images or documents.
func errNoMedia(backend string) error {
	return fmt.Errorf("%w: the %s backend cannot take image or PDF input; the attachment was not sent anywhere. Use an openai/anthropic profile, claude-cli, codex-cli (images only), or an ACP profile whose agent supports images", ErrConfig, backend)
}

// mediaData is the type and the base64 data of an attached block.
func mediaData(m any, pdf bool) (typ, data string, err error) {
	blk, _ := m.(map[string]any)
	t, _ := blk["type"].(string)
	var url string
	if doc, ok := blk["file"].(map[string]any); ok && t == "file" && pdf {
		url, _ = doc["file_data"].(string)
	} else if t != "image_url" {
		return "", "", fmt.Errorf("%w: only images can be passed to this CLI, not %q", ErrConfig, t)
	}
	switch iu := blk["image_url"].(type) {
	case map[string]any:
		url, _ = iu["url"].(string)
	case string:
		url = iu
	}
	if !strings.HasPrefix(url, "data:") {
		return "", "", fmt.Errorf("%w: only local image files can be passed to this CLI", ErrConfig)
	}
	semi := strings.Index(url, ";base64,")
	if semi < 0 {
		return "", "", fmt.Errorf("%w: unreadable image data", ErrConfig)
	}
	return url[5:semi], url[semi+len(";base64,"):], nil
}

// materializeImages writes image blocks to temp files (for CLIs that take file paths).
// The caller must call cleanup.
func materializeImages(media []any, dir string, pdf bool) (paths []string, cleanup func(), err error) {
	cleanup = func() {
		for _, p := range paths {
			os.Remove(p)
		}
	}
	for _, m := range media {
		typ, data, err := mediaData(m, pdf)
		if err != nil {
			return paths, cleanup, err
		}
		raw, derr := base64.StdEncoding.DecodeString(data)
		if derr != nil {
			return paths, cleanup, fmt.Errorf("%w: unreadable image data", ErrConfig)
		}
		ext := map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif"}[typ]
		if pdf && typ == "application/pdf" {
			ext = ".pdf"
		}
		if ext == "" {
			return paths, cleanup, fmt.Errorf("%w: unsupported image type %q", ErrConfig, typ)
		}
		f, cerr := os.CreateTemp(dir, "askx-img-*"+ext)
		if cerr != nil {
			return paths, cleanup, cerr
		}
		paths = append(paths, f.Name())
		_, werr := f.Write(raw)
		f.Close()
		if werr != nil {
			return paths, cleanup, werr
		}
	}
	return paths, cleanup, nil
}

// describeImagePart is the log/show text for a media part: type and size, never the data.
func describeImagePart(url string) string {
	if strings.HasPrefix(url, "data:") {
		if semi := strings.Index(url, ";base64,"); semi > 0 {
			return fmt.Sprintf("[image %s ~%dKB]", url[5:semi], (len(url)-semi)*3/4/1024)
		}
	}
	return "[image]"
}
