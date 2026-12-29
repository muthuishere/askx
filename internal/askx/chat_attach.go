package askx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	tn "github.com/muthuishere/toolnexus/golang"
)

// The files a person gives a message. The page uploads each one first, to chats/.uploads/ID; the message
// names the IDs, and the files then belong to the conversation, as in-N.EXT beside chat.json. The
// person's own file is never touched, and nothing is put into the working folder.

const (
	maxUpload      = 100 << 20
	maxAttached    = 10
	maxInlineText  = 200 << 10 // a longer text is given as a path
	uploadsKeptFor = 24 * time.Hour
)

var (
	attachedRe  = regexp.MustCompile(`^in-[0-9]+\.[a-z0-9]{1,5}$`)
	attachExtRe = regexp.MustCompile(`^\.[a-z0-9]{1,5}$`)
	extOfType   = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp", "application/pdf": ".pdf"}
)

func uploadsDir(h string) string { return filepath.Join(chatsDir(h), ".uploads") }

type upload struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	Mime string `json:"mime,omitempty"`
	Size int64  `json:"size"`
}

// sweepUploads removes what was uploaded and never sent.
func sweepUploads(h string, before time.Time) {
	ents, _ := os.ReadDir(uploadsDir(h))
	for _, e := range ents {
		if st, err := e.Info(); err == nil && chatIDRe.MatchString(e.Name()) && st.ModTime().Before(before) {
			os.RemoveAll(filepath.Join(uploadsDir(h), e.Name()))
		}
	}
}

// uploadName is the name of a file as a person knows it, without a folder or anything that hides.
func uploadName(s string) string {
	s = s[strings.LastIndexAny(s, `/\`)+1:]
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s))
	if r := []rune(s); len(r) > 120 {
		s = string(r[len(r)-120:])
	}
	return firstNonEmpty(strings.TrimLeft(s, "."), "file")
}

func (c *chatServer) handleUpload(w http.ResponseWriter, r *http.Request) {
	sweepUploads(c.s.home, time.Now().Add(-uploadsKeptFor))
	u := upload{ID: newID(), Name: uploadName(r.URL.Query().Get("name"))}
	dir := filepath.Join(uploadsDir(c.s.home), u.ID)
	err := os.MkdirAll(dir, 0o700)
	if err == nil {
		err = copyInto(filepath.Join(dir, "data"), http.MaxBytesReader(w, r.Body, maxUpload))
	}
	if err == nil {
		var f *os.File
		if f, err = os.Open(filepath.Join(dir, "data")); err == nil {
			head, _ := io.ReadAll(io.LimitReader(f, fileHead))
			u.Kind, u.Mime = fileType(head)
			st, _ := f.Stat()
			u.Size = st.Size()
			f.Close()
		}
	}
	if err == nil && u.Size == 0 {
		err = errors.New("the file is empty")
	}
	if err == nil {
		b, _ := json.Marshal(u)
		err = writeAtomic(filepath.Join(dir, "upload.json"), b, 0o600)
	}
	if err != nil {
		os.RemoveAll(dir)
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			writeError(w, http.StatusRequestEntityTooLarge, "%s is larger than %d MB", u.Name, maxUpload>>20)
			return
		}
		writeError(w, http.StatusBadRequest, "%s was not attached: %v", u.Name, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func readUpload(h, id string) (*upload, error) {
	var u upload
	if !chatIDRe.MatchString(id) {
		return nil, errors.New("that is not an attached file")
	}
	b, err := os.ReadFile(filepath.Join(uploadsDir(h), id, "upload.json"))
	if err == nil {
		err = json.Unmarshal(b, &u)
	}
	if err != nil {
		return nil, errors.New("an attached file is not there any more: attach it again")
	}
	return &u, nil
}

// handleUploaded shows the picture of a file that is attached and not sent yet.
func (c *chatServer) handleUploaded(w http.ResponseWriter, r *http.Request) {
	u, err := readUpload(c.s.home, r.PathValue("id"))
	if err != nil || u.Kind != fileImage || u.Mime == "image/svg+xml" {
		writeError(w, http.StatusNotFound, "there is no such picture")
		return
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox")
	w.Header().Set("Content-Type", u.Mime)
	http.ServeFile(w, r, filepath.Join(uploadsDir(c.s.home), u.ID, "data"))
}

// takeFiles gives a conversation the files of a message: uploads by ID, or files an earlier message
// already has, by name. The caller holds v.mu. undo takes them away again.
func (c *chatServer) takeFiles(v *chatConv, refs []string) (out []chatFile, undo func(), err error) {
	undo = func() {}
	if len(refs) == 0 {
		return nil, undo, nil
	}
	if len(refs) > maxAttached {
		return nil, undo, fmt.Errorf("a message takes at most %d files", maxAttached)
	}
	dir := chatDir(c.s.home, v.rec.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, undo, err
	}
	next := 1
	have := map[string]chatFile{}
	for _, t := range v.rec.Turns {
		for _, f := range t.Files {
			have[f.Name] = f
			if n, _ := strconv.Atoi(strings.TrimPrefix(strings.TrimSuffix(f.Name, filepath.Ext(f.Name)), "in-")); n >= next {
				next = n + 1
			}
		}
	}
	var made []string
	undo = func() {
		for _, p := range made {
			os.Remove(p)
		}
	}
	for _, ref := range refs {
		from, f := "", chatFile{}
		if old, ok := have[ref]; ok {
			from, f = filepath.Join(dir, old.Name), old
		} else {
			u, err := readUpload(c.s.home, ref)
			if err != nil {
				undo()
				return nil, func() {}, err
			}
			from, f = filepath.Join(uploadsDir(c.s.home), u.ID, "data"), chatFile{Caption: u.Name, Kind: u.Kind, Mime: u.Mime, Size: u.Size}
		}
		ext := strings.ToLower(filepath.Ext(f.Caption))
		if !attachExtRe.MatchString(ext) {
			ext = ".bin"
		}
		if _, media := isMultimodalFile("x" + ext); media && extOfType[f.Mime] == "" { // it is not what its name says
			ext = map[bool]string{true: ".txt", false: ".bin"}[f.Kind == fileText]
		}
		f.Name = "in-" + strconv.Itoa(next) + firstNonEmpty(extOfType[f.Mime], ext)
		next++
		to := filepath.Join(dir, f.Name)
		if err := copyFile(from, to); err != nil {
			undo()
			return nil, func() {}, fmt.Errorf("%s could not be attached: %v", f.Caption, err)
		}
		made = append(made, to)
		out = append(out, f)
	}
	return out, undo, nil
}

func (c *chatServer) dropUploads(refs []string) {
	for _, id := range refs {
		if chatIDRe.MatchString(id) {
			os.RemoveAll(filepath.Join(uploadsDir(c.s.home), id))
		}
	}
}

// given is how the files of a message reach whoever answers: the ones that go into the message itself,
// and the rest, which it is only told the paths of.
func (t chatTarget) given(who string, fs []chatFile, path func(chatFile) string) (into []string, note string, err error) {
	if len(fs) == 0 {
		return nil, "", nil
	}
	if t.makes != "" {
		switch {
		case !t.start:
			return nil, "", fmt.Errorf("%s makes %s %s from words only. To use a file, ask an agent whose tool takes one, or remove the file", who, article(t.makes), t.makes)
		case len(fs) > 1 || extOfType[fs[0].Mime] == "" || fs[0].Kind != fileImage:
			return nil, "", fmt.Errorf("%s takes one picture, to start the video with", who)
		}
		return []string{path(fs[0])}, "", nil
	}
	for _, f := range fs {
		seen := f.Kind == fileText && f.Size <= maxInlineText ||
			extOfType[f.Mime] != "" && f.Size <= maxMediaBytes() && (f.Kind == fileImage && t.sees || f.Kind == filePDF && t.reads)
		if seen {
			into = append(into, path(f))
		}
		if t.opens {
			note += "\n- " + path(f) + " (" + f.Caption
			if seen {
				note += ", also part of this message"
			}
			note += ")"
		} else if !seen {
			return nil, "", fmt.Errorf("%s cannot open %s: it has no tools, and its model does not take this kind of file here", who, f.Caption)
		}
	}
	if note != "" {
		note = "\n\nWhere the attached files are, for a command that needs a path:" + note
	}
	return into, note, nil
}

// attachedHere says that a path is a file a person gave to the conversation of this run.
func (r *run) attachedHere(p string) bool {
	return r.o.attachDir != "" && filepath.IsAbs(p) && attachedRe.MatchString(filepath.Base(p)) && inside(realPath(r.o.attachDir), realPath(p))
}

// readGiven reads such a file. The read tool of the run is held to the working directory by ToolNexus
// itself, so this is another one, held to the folder of the conversation.
func (r *run) readGiven(ctx context.Context, args map[string]any) (*tn.ToolOverride, error) {
	tk, err := tn.CreateToolkit(ctx, tn.Options{Builtins: tn.BuiltinsConfig{BaseDir: r.o.attachDir, ConfineToBaseDir: true}})
	if err != nil {
		return nil, err
	}
	defer tk.Close()
	res, err := tk.Execute(ctx, "read", args)
	return &tn.ToolOverride{Result: &res}, err
}

// ---- rewriting a message before it is sent

const rewriteRules = ` Reply with the new text only: no introduction, no quotes, no choices. Write in the language they used. Keep every fact, name, number, quoted word and setting they gave, such as a model, a length, a size, "silent" or "dry run". Do not answer or carry out the request, and do not add wishes they do not have. Do not list the attached files: they go along anyway.`

var rewriteFor = map[string]string{
	"": "A person wrote a message to an assistant. Rewrite it so it is clear and complete: what they want, what it is about, and how the answer should look, as far as they said." + rewriteRules,
	DoesImage: "A person wrote what an image generator should draw. Rewrite it as one good prompt of at most 120 words: the subject and what it does, the place, the composition, the light, the style." +
		" If pictures are attached, say what to take from each and what must stay the same." + rewriteRules,
	DoesVideo: "A person wrote what a video generator should make. Rewrite it as one good prompt of at most 120 words: the subject, what happens from the first moment to the last, how the camera moves, the place, the light, the style, and the sound unless they want silence." +
		" It is one short clip, so keep to one scene. If pictures are attached, say what to take from each and what must stay the same." + rewriteRules,
}

func (c *chatServer) handleRewrite(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind  string   `json:"kind"`
		Name  string   `json:"name"`
		Text  string   `json:"text"`
		Files []string `json:"files"`
	}
	if !c.read(w, r, &req) {
		return
	}
	err := checkChatText(req.Text)
	if err == nil && len(req.Files) > maxAttached {
		err = fmt.Errorf("a message takes at most %d files", maxAttached)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "%v", err)
		return
	}
	text, by, err := c.rewrite(r.Context(), req.Kind, req.Name, req.Text, req.Files)
	if err != nil {
		writeError(w, http.StatusConflict, "%v", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "text": text, "by": by})
}

// rewrite has the model behind the default agent write a better version of a message. It uses that
// agent's profile and not its instructions, which are for other work, and no tools.
func (c *chatServer) rewrite(ctx context.Context, kind, name, text string, files []string) (out, by string, err error) {
	cfg, err := loadConfig(c.s.home)
	if err != nil {
		return "", "", err
	}
	tg, err := c.s.chatTargetFor(kind, name)
	if err != nil {
		return "", "", err
	}
	o, early := c.s.callOptsFor(DoesText, nil, nil, nil)
	if early != nil {
		return "", "", errors.New(early.Error)
	}
	o.profile, o.tools, o.system = cfg.Defaults.Text, ToolsNone, rewriteFor[tg.result]
	dk, dn := cfg.chatDefault(func(k, n string) bool { t, err := c.s.chatTargetFor(k, n); return err == nil && t.makes == "" })
	by = dn
	if dk == "profile" {
		o.profile = dn
	} else {
		cwd, _ := os.Getwd()
		if e, err := findAgent(c.s.home, cwd, dn, c.s.env); err == nil {
			o.profile, o.model = profileOfAgent(cfg, e.Agent), e.Agent.Model
		}
	}
	model := c.s.chatTarget(cfg, &Agent{Does: DoesText, Profile: o.profile, Tools: ToolsNone}, "")
	names := ""
	for _, id := range files {
		u, err := readUpload(c.s.home, id)
		if err != nil {
			continue // one an earlier message has: its name is not known here, and it is not needed
		}
		names += "\n- " + u.Name
		if u.Kind == fileImage && extOfType[u.Mime] != "" && model.sees && u.Size <= maxMediaBytes() {
			if b, err := os.ReadFile(filepath.Join(uploadsDir(c.s.home), u.ID, "data")); err == nil {
				o.media = append(o.media, MemMedia{Name: u.Name, Data: b})
			}
		}
	}
	o.prompt = "<message>\n" + text + "\n</message>"
	if names != "" {
		o.prompt += "\nAttached files:" + names
	}
	res := c.s.run(ctx, &o)
	if res.ExitCode != ExitOK && len(o.media) > 0 && ctx.Err() == nil { // a model that takes no picture after all
		o.media = nil
		res = c.s.run(ctx, &o)
	}
	if res.ExitCode != ExitOK {
		return "", by, fmt.Errorf("%s could not rewrite it: %s", by, firstLine(res.Error, 300))
	}
	if out = strings.TrimSpace(res.Answer); out == "" {
		return "", by, fmt.Errorf("%s gave nothing back", by)
	}
	return out, by, nil
}
