package askx

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The files an answer made. A conversation serves only the files it recorded, each by an ID, never
// by a path. What is in a file is not trusted: its type comes from its first bytes, only the types
// named here are shown, and everything else can only be downloaded.

const (
	maxFileCopy = 64 << 20  // a larger file is not copied into the conversation but referred to
	maxRunCopy  = 200 << 20 // nor is what one run made beyond this
	maxShown    = 25 << 20  // a larger picture is not drawn by the page
	maxRunFiles = 40        // how many files of one run the page shows
	fileHead    = 64 << 10  // how much of a file is read to know what it is
	previewSize = 2000
)

// What the page does with a file. The other kind, "file", is only a download.
const (
	fileImage = "image"
	fileVideo = "video"
	fileAudio = "audio"
	filePDF   = "pdf"
	fileText  = "text"
	fileOther = "file"
)

type chatFile struct {
	Name    string `json:"name"` // its ID: the file beside chat.json, unless Path is set
	Caption string `json:"caption"`
	From    string `json:"from,omitempty"` // the path in the result of the run
	Kind    string `json:"kind,omitempty"`
	Mime    string `json:"mime,omitempty"`
	Size    int64  `json:"size,omitempty"`
	Text    string `json:"text,omitempty"` // the start of a text
	Cut     bool   `json:"cut,omitempty"`  // there is more of it
	Secret  bool   `json:"secret,omitempty"`
	Unsure  bool   `json:"unsure,omitempty"` // something else may have made it

	// a file that was not copied: where it is, the folder it must be in, and when it was last changed
	Path string `json:"path,omitempty"`
	Root string `json:"root,omitempty"`
	Mod  int64  `json:"mod,omitempty"`
}

var chatFileRe = regexp.MustCompile(`^(img-[0-9]+\.(png|jpg|gif|webp)|file-[0-9]+|in-[0-9]+\.[a-z0-9]{1,5})$`)

// secretName is the name of a file that usually holds a key or a password.
var secretName = regexp.MustCompile(`(?i)(^\.env|\.env$|^\.(npmrc|netrc|pgpass|git-credentials|htpasswd)$|^id_(rsa|dsa|ecdsa|ed25519)|\.(pem|key|p8|p12|pfx|jks|keystore|kdbx|ppk)$|credential|secret|passw(or)?d|(^|[-_.])tokens?([-_.]|$)|^kubeconfig|service[-_]?account)`)

var secretDirs = map[string]bool{".ssh": true, ".aws": true, ".gnupg": true, ".kube": true, ".docker": true}

func looksSecret(p string, head []byte) bool {
	if secretName.MatchString(filepath.Base(p)) {
		return true
	}
	for _, d := range strings.Split(filepath.ToSlash(filepath.Dir(p)), "/") {
		if secretDirs[d] {
			return true
		}
	}
	return bytes.Contains(head, []byte("PRIVATE KEY-----")) || tokenLike.Match(head)
}

// fileType is what a file is, from its first bytes: how the page shows it and the type it is served
// as. HTML, XML and scripts are text, which is only ever a download.
func fileType(head []byte) (kind, typ string) {
	has := func(s string) bool { return bytes.HasPrefix(head, []byte(s)) }
	at := func(i int, s string) bool { return len(head) >= i+len(s) && string(head[i:i+len(s)]) == s }
	switch {
	case has("\x89PNG\r\n\x1a\n"):
		return fileImage, "image/png"
	case has("\xff\xd8\xff"):
		return fileImage, "image/jpeg"
	case has("GIF87a"), has("GIF89a"):
		return fileImage, "image/gif"
	case has("RIFF") && at(8, "WEBP"):
		return fileImage, "image/webp"
	case has("RIFF") && at(8, "WAVE"):
		return fileAudio, "audio/wav"
	case has("%PDF-"):
		return filePDF, "application/pdf"
	case at(4, "ftyp") && len(head) >= 12:
		switch brand := string(head[8:12]); {
		case brand == "avif" || brand == "avis":
			return fileImage, "image/avif"
		case brand == "M4A " || brand == "M4B ":
			return fileAudio, "audio/mp4"
		case brand == "qt  ":
			return fileVideo, "video/quicktime"
		case strings.HasPrefix(brand, "he") || brand == "mif1" || brand == "msf1":
			if n := min(len(head), 64); brand == "mif1" && bytes.Contains(head[:n], []byte("avif")) {
				return fileImage, "image/avif"
			}
			return fileOther, "" // HEIC: most browsers cannot draw it
		}
		return fileVideo, "video/mp4"
	case has("\x1a\x45\xdf\xa3") && bytes.Contains(head[:min(len(head), 64)], []byte("webm")):
		return fileVideo, "video/webm"
	case has("OggS"):
		if bytes.Contains(head[:min(len(head), 256)], []byte("theora")) {
			return fileVideo, "video/ogg"
		}
		return fileAudio, "audio/ogg"
	case has("fLaC"):
		return fileAudio, "audio/flac"
	case has("ID3"), len(head) > 2 && head[0] == 0xff && (head[1]&0xfe == 0xfa || head[1]&0xfe == 0xf2):
		return fileAudio, "audio/mpeg"
	case len(head) > 2 && head[0] == 0xff && head[1]&0xf6 == 0xf0:
		return fileAudio, "audio/aac"
	case !isPlainText(head):
		return fileOther, ""
	case isSVG(head):
		return fileImage, "image/svg+xml"
	}
	return fileText, ""
}

// isPlainText allows for a character that the end of the head cuts in two.
func isPlainText(head []byte) bool {
	if bytes.IndexByte(head, 0) >= 0 {
		return false
	}
	for i := 0; i < utf8.UTFMax && i < len(head); i++ {
		if utf8.Valid(head[:len(head)-i]) {
			return true
		}
	}
	return len(head) == 0
}

// isSVG says whether the first element of a text is svg.
func isSVG(head []byte) bool {
	head = bytes.TrimSpace(bytes.TrimPrefix(head, []byte("\xef\xbb\xbf")))
	if len(head) == 0 || head[0] != '<' {
		return false
	}
	d := xml.NewDecoder(bytes.NewReader(head))
	d.Strict = false
	d.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	for {
		tok, err := d.RawToken()
		if err != nil {
			return false
		}
		switch x := tok.(type) {
		case xml.Directive: // <!DOCTYPE svg …>; an HTML page has another
			if w := strings.Fields(string(x)); len(w) < 2 || w[1] != "svg" {
				return false
			}
		case xml.StartElement:
			return x.Name.Local == "svg"
		}
	}
}

// openIn opens a regular file by its real path, only when it is inside root, and at every step of
// the path: a link put there in between is not followed out of it.
func openIn(root, real string) (*os.File, os.FileInfo, error) {
	rel, err := filepath.Rel(root, real)
	if err != nil {
		return nil, nil, err
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, nil, err
	}
	defer dir.Close()
	if st, err := dir.Lstat(rel); err != nil {
		return nil, nil, err
	} else if !st.Mode().IsRegular() {
		return nil, nil, errors.New("not a regular file")
	}
	f, err := dir.Open(rel)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err == nil && !st.Mode().IsRegular() {
		err = errors.New("not a regular file")
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, st, nil
}

// keepFiles records the files a run made. A file is copied into the conversation, so it shows what
// was made then; one that is large, may hold a secret or may not be the run's own is only referred
// to. A file that is gone, or outside the working folder and askx's own media directory once links
// are resolved, is left out. next is the number of the first file. more is how many were too many.
func keepFiles(h, id string, sure, unsure []string, next int) (out []chatFile, more int) {
	cwd, _ := os.Getwd()
	work, media := realPath(cwd), realPath(filepath.Join(h, "media"))
	own := realPath(h)
	left := int64(maxRunCopy)
	for i, f := range append(append([]string(nil), sure...), unsure...) {
		if strings.HasPrefix(f, "~") {
			continue
		}
		p := f
		if !filepath.IsAbs(p) {
			p = filepath.Join(cwd, p)
		}
		real, root := realPath(p), ""
		switch {
		case inside(media, real):
			root = media
		case inside(work, real) && (!inside(own, real) || inside(own, work)):
			root = work
		default:
			continue
		}
		c := chatFile{Name: "file-" + strconv.Itoa(next), Caption: filepath.Base(p), Unsure: i >= len(sure)}
		if root == work {
			c.From = f
		}
		in, st, err := openIn(root, real)
		if err != nil {
			continue
		}
		if len(out) >= maxRunFiles {
			in.Close()
			more++
			continue
		}
		if keepFile(h, id, &c, in, st, root, real, &left) {
			out = append(out, c)
			next++
		}
		in.Close()
	}
	return out, more
}

func keepFile(h, id string, c *chatFile, in *os.File, st os.FileInfo, root, real string, left *int64) bool {
	head, err := io.ReadAll(io.LimitReader(in, fileHead))
	if err != nil {
		return false
	}
	c.Kind, c.Mime = fileType(head)
	c.Size = st.Size()
	c.Secret = (c.Kind == fileText || c.Kind == fileOther) && looksSecret(real, head)
	if c.Kind == fileText && !c.Secret && !c.Unsure {
		c.Text, c.Cut = preview(head)
	}
	if dir := filepath.Dir(real); strings.HasPrefix(filepath.Base(dir), chatMedia) && filepath.Base(root) == "media" && filepath.Dir(dir) == root { // made for this message only
		if os.Rename(real, filepath.Join(chatDir(h, id), c.Name)) == nil {
			os.Remove(dir)
			return true
		}
	}
	if !c.Secret && !c.Unsure && c.Size <= maxFileCopy && c.Size <= *left {
		if _, err := in.Seek(0, io.SeekStart); err == nil && copyInto(filepath.Join(chatDir(h, id), c.Name), in) == nil {
			*left -= c.Size
			return true
		}
	}
	c.Path, c.Root, c.Mod = real, root, st.ModTime().UnixNano()
	return true
}

func preview(head []byte) (string, bool) {
	s := string(head)
	cut := false
	if len(s) > previewSize {
		s, cut = strings.ToValidUTF8(s[:previewSize], ""), true
	}
	if l := strings.SplitAfterN(s, "\n", 21); len(l) > 20 {
		s, cut = strings.Join(l[:20], ""), true
	}
	return s, cut
}

// copyInto writes a file whole or not at all.
func copyInto(to string, in io.Reader) error {
	tmp, err := os.CreateTemp(filepath.Dir(to), ".askx-*")
	if err != nil {
		return err
	}
	_, err = io.Copy(tmp, in)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), to)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

// copyFile gives a branch a file. A kept file is never written again, so both names may be one file.
func copyFile(from, to string) error {
	if os.Link(from, to) == nil {
		return nil
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	return copyInto(to, in)
}

// outsideMedia is the files a run changed but for those in askx's own media directory, whose names
// say nothing to a person.
func outsideMedia(h string, files []string) []string {
	cwd, _ := os.Getwd()
	media := realPath(filepath.Join(h, "media"))
	var out []string
	for _, f := range files {
		if !insideReal(media, cwd, f) {
			out = append(out, f)
		}
	}
	return out
}

// open opens a file of a conversation, if it is still what was recorded.
func (f *chatFile) open(h, id string) (*os.File, os.FileInfo, error) {
	if f.Path == "" {
		return openIn(chatDir(h, id), filepath.Join(chatDir(h, id), f.Name))
	}
	real := realPath(f.Path)
	if !inside(f.Root, real) {
		return nil, nil, errFileGone
	}
	in, st, err := openIn(f.Root, real)
	if err == nil && (st.Size() != f.Size || st.ModTime().UnixNano() != f.Mod) {
		in.Close()
		return nil, nil, errFileChanged
	}
	return in, st, err
}

var (
	errFileGone    = errors.New("the file is gone")
	errFileChanged = errors.New("the file has changed since this answer")
)

// fileView is a file as the page draws it: nothing in it says where the file is on the disk.
type fileView struct {
	Name    string `json:"name"`
	Caption string `json:"caption"`
	From    string `json:"from,omitempty"`
	Kind    string `json:"kind"`
	Type    string `json:"type"` // PNG, PDF, GO
	Size    int64  `json:"size"`
	Text    string `json:"text,omitempty"`
	Cut     bool   `json:"cut,omitempty"`
	Secret  bool   `json:"secret,omitempty"`
	Unsure  bool   `json:"unsure,omitempty"`
	Big     bool   `json:"big,omitempty"`
	Gone    string `json:"gone,omitempty"` // why it cannot be had any more
}

func (f *chatFile) view(h, id string) fileView {
	v := fileView{Name: f.Name, Caption: f.Caption, From: f.From, Kind: firstNonEmpty(f.Kind, fileImage), Size: f.Size, Text: f.Text, Cut: f.Cut, Secret: f.Secret, Unsure: f.Unsure,
		Type: strings.ToUpper(strings.TrimPrefix(filepath.Ext(f.Caption), "."))}
	in, st, err := f.open(h, id)
	switch {
	case errors.Is(err, errFileChanged):
		v.Gone = "It has changed since this answer."
	case err != nil:
		v.Gone = "The file is gone."
	default:
		v.Size = st.Size()
		in.Close()
	}
	v.Big = v.Kind == fileImage && v.Size > maxShown
	return v
}

// handleFile serves a file the conversation lists, or a part of it.
func (c *chatServer) handleFile(w http.ResponseWriter, r *http.Request) {
	id, name := r.PathValue("id"), r.PathValue("name")
	var f *chatFile
	if v := c.conv(id); v != nil && chatFileRe.MatchString(name) {
		v.mu.Lock()
		for _, t := range v.rec.Turns {
			for i := range t.Files {
				if t.Files[i].Name == name {
					one := t.Files[i]
					f = &one
				}
			}
			for _, l := range t.Legs {
				for i := range l.Files {
					if l.Files[i].Name == name {
						one := l.Files[i]
						f = &one
					}
				}
			}
		}
		v.mu.Unlock()
	}
	if f == nil {
		writeError(w, http.StatusNotFound, "there is no such file")
		return
	}
	in, st, err := f.open(c.s.home, id)
	if err != nil {
		if !errors.Is(err, errFileChanged) {
			err = errFileGone
		}
		writeError(w, http.StatusNotFound, "%v", err)
		return
	}
	defer in.Close()
	head, err := io.ReadAll(io.LimitReader(in, fileHead))
	if err == nil {
		_, err = in.Seek(0, io.SeekStart)
	}
	kind, typ := fileType(head)
	if err != nil || kind != firstNonEmpty(f.Kind, fileImage) || typ != f.Mime && (f.Kind != "" || typ == "image/svg+xml") {
		writeError(w, http.StatusNotFound, "%v", errFileChanged)
		return
	}
	hd := w.Header()
	// a file opened by its address is a page of this origin, so it may run and load nothing
	csp := "default-src 'none'; frame-ancestors 'none'; sandbox"
	if kind == filePDF {
		csp = pdfPolicy
	}
	hd.Set("Content-Security-Policy", csp)
	// an SVG can hold a script: an <img> runs none and does not mind the word attachment, and opening
	// the address saves the file instead of showing it
	if typ == "" || typ == "image/svg+xml" || f.Secret || r.URL.Query().Has("download") {
		n := mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(filepath.ToSlash(f.Caption))})
		hd.Set("Content-Disposition", firstNonEmpty(n, "attachment"))
	}
	if typ == "" {
		typ = "application/octet-stream"
	}
	hd.Set("Content-Type", typ)
	http.ServeContent(w, r, "", st.ModTime(), in)
}

// pdfPolicy is that of a PDF. The browser shows it in a viewer of its own, which a sandbox or a stricter
// policy can stop.
const pdfPolicy = "script-src 'none'; frame-ancestors 'none'"
