package askx

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"
)

// Media (spec section 3). Image and video go through ToolNexus media. askx adds no provider code:
// it maps a profile to a ToolNexus media client, writes the file to -o and charges the budget.
// A direct call is a profile that does image or video; a text call that has tools gets the same
// profiles, the ones named by defaults.image and defaults.video, as the tools generate_image and
// generate_video.

// the tools ToolNexus makes of the image and video verbs
const (
	toolImage = "generate_image"
	toolVideo = "generate_video"
)

// mediaExts are the file names that say a call makes an image or a video (spec 16.0: the
// extension of -o picks the type).
var mediaExts = map[string]string{
	".png": DoesImage, ".jpg": DoesImage, ".jpeg": DoesImage, ".webp": DoesImage, ".gif": DoesImage,
	".mp4": DoesVideo, ".mov": DoesVideo, ".webm": DoesVideo,
}

// mediaKindOf is image or video for a path with a media extension, else "".
func mediaKindOf(path string) string { return mediaExts[strings.ToLower(filepath.Ext(path))] }

// mediaExtList names the extensions of a media type, for a message.
func mediaExtList(does string) string {
	var out []string
	for _, e := range []string{".png", ".jpg", ".jpeg", ".webp", ".gif", ".mp4", ".mov", ".webm"} {
		if mediaExts[e] == does {
			out = append(out, e)
		}
	}
	return strings.Join(out[:len(out)-1], ", ") + " or " + out[len(out)-1]
}

// mediaFactories build the ToolNexus client of each media provider (spec 16.3). A test replaces
// one, so that a mock stands behind a profile that is checked and resolved as written.
var mediaFactories = map[string]func(tn.MediaConfig) (tn.MediaClient, error){
	"openai":     func(c tn.MediaConfig) (tn.MediaClient, error) { return tn.NewOpenAIMediaClient(c), nil },
	"openrouter": func(c tn.MediaConfig) (tn.MediaClient, error) { return tn.NewOpenRouterMediaClient(c), nil },
	"fal":        func(c tn.MediaConfig) (tn.MediaClient, error) { return tn.NewFalMediaClient(c), nil },
	"a2e":        func(c tn.MediaConfig) (tn.MediaClient, error) { return tn.NewA2EMediaClient(c), nil },
	"grok-cli":   func(c tn.MediaConfig) (tn.MediaClient, error) { return tn.NewGrokMediaClient(c), nil },
	"codex-cli":  func(c tn.MediaConfig) (tn.MediaClient, error) { return tn.NewCodexMediaClient(c), nil },
	"agy-cli": func(c tn.MediaConfig) (tn.MediaClient, error) {
		s, err := tn.LoadMediaStyle(tn.MediaStyleGoogleAgyCli, c)
		return s, err
	},
}

// mediaKeyEnv is the variable each API client reads its key from when the profile names none.
var mediaKeyEnv = map[string]string{
	"openai": "OPENAI_API_KEY", "openrouter": "OPENROUTER_API_KEY", "fal": "FAL_API_KEY", "a2e": "A2E_API_KEY",
}

// mediaKeyEnvOf is the variable a media profile's key is read from, "" for a CLI provider.
func mediaKeyEnvOf(p *Profile) string { return firstNonEmpty(p.KeyEnv, mediaKeyEnv[p.Provider]) }

// mediaConfig is what a media profile gives its ToolNexus client. mode is how files are gathered:
// inline for a call that writes its own -o, download for the tools, whose files stay in dir.
func (r *run) mediaConfig(name string, p *Profile, primary bool, mode, dir string) (tn.MediaConfig, string, error) {
	model := firstNonEmpty(r.expand(r.modelFor(name, primary)), r.expand(p.Model))
	cfg := tn.MediaConfig{Model: model, URL: r.expand(p.URL), Gather: tn.MediaGather{Mode: mode, Dir: dir}}
	if d, err := parseDuration(p.Timeout); err == nil && d > 0 {
		cfg.Loop.TimeoutMs = int(d.Milliseconds())
	}
	if env := mediaKeyEnvOf(p); env != "" {
		key := r.lookup(env)
		if key == "" {
			return cfg, model, errors.New(noKey(p, name, env))
		}
		cfg.Key = key
	}
	return cfg, model, nil
}

// newMediaClient maps a media profile onto its ToolNexus client.
func newMediaClient(p *Profile, cfg tn.MediaConfig) (tn.MediaClient, error) {
	f := mediaFactories[p.Provider]
	if f == nil {
		return nil, fmt.Errorf("provider %s has no media client", p.Provider)
	}
	c, err := f(cfg)
	if err != nil {
		return nil, err
	}
	if !c.Supports(p.Does) {
		return nil, fmt.Errorf("provider %s does not make a %s", p.Provider, p.Does)
	}
	return c, nil
}

// readMediaPrompt reads the prompt of an image or video call. It is text: the body of an agent
// first (an image model has no system prompt, so the instructions of an agent go in front of
// what is asked), then the words, each -f file and the text piped in, with a blank line between.
// What a file or stdin holds is the prompt itself, with no frame round it, so nothing that names
// the local file is sent to a provider. An image or a PDF is exit 2, except one picture for a video,
// which is what the video starts with.
func (r *run) readMediaPrompt() (promptInput, error) {
	o := r.o
	who := article(r.media) + " " + r.media + " call"
	var given []string
	if s := strings.TrimSpace(o.prompt); s != "" {
		given = append(given, s)
	}
	stdinUsed := false
	readStdin := func() (string, error) {
		stdinUsed = true
		if o.stdin == nil {
			return "", ioErr("-f -: no stdin available")
		}
		data, err := io.ReadAll(o.stdin)
		if err != nil {
			return "", ioErr("read stdin: %v", err)
		}
		if sniffMIME(data[:min(len(data), 16)]) != "" || strings.HasPrefix(strings.TrimSpace(string(data[:min(len(data), 8)])), "data:") {
			return "", usageErr("%s reads text: stdin is an image or a PDF", who)
		}
		if !isText(data) {
			return "", usageErr("stdin is not text: %s reads text", who)
		}
		return strings.TrimSpace(string(data)), nil
	}
	for _, f := range o.files {
		p := r.expand(f)
		switch {
		case p == "-":
			if stdinUsed {
				return promptInput{}, usageErr("-f - can be given once")
			}
			text, err := readStdin()
			if err != nil {
				return promptInput{}, err
			}
			if text == "" {
				return promptInput{}, ioErr("read stdin: empty")
			}
			given = append(given, text)
		case strings.HasPrefix(p, attachPrefix) || strings.HasPrefix(p, memPrefix):
			return promptInput{}, usageErr("%s reads text: an image or a PDF cannot be attached", who)
		case r.media == DoesVideo && isPicture(p):
			if r.picture != "" {
				return promptInput{}, usageErr("a video starts with one picture, and two were given")
			}
			part, err := loadMediaPart(p)
			if err != nil {
				return promptInput{}, err
			}
			r.picture = "data:" + part.MimeType + ";base64," + part.Data
		default:
			text, err := readTextFile(p, who)
			if err != nil {
				return promptInput{}, err
			}
			if text = strings.TrimSpace(text); text != "" {
				given = append(given, text)
			}
		}
	}
	if o.stdinPiped && o.stdin != nil && !stdinUsed {
		text, err := readStdin()
		if err != nil {
			return promptInput{}, err
		}
		if text != "" {
			given = append(given, text)
		}
	}
	if len(given) == 0 {
		return promptInput{}, usageErr("no input: give a prompt, -f FILE, or pipe stdin")
	}
	if r.agent != nil && strings.TrimSpace(r.agent.Body) != "" {
		given = append([]string{strings.TrimSpace(r.agent.Body)}, given...)
	}
	return promptInput{text: strings.Join(given, "\n\n")}, nil
}

func isPicture(p string) bool {
	mime, ok := isMultimodalFile(p)
	return ok && strings.HasPrefix(mime, "image/")
}

// startsWithPicture says whether a video profile can take a picture to start with. a2e and OpenAI want
// it uploaded somewhere first, and the CLIs take words only.
func startsWithPicture(p *Profile) bool {
	return p.Does == DoesVideo && p.Provider == "fal" && !strings.Contains(p.Model, "text-to-video")
}

// checkMediaOut says whether -o can hold what a call of this type makes: it must be given, and its
// extension must be one of the type.
func checkMediaOut(does, out string) error {
	switch {
	case out == "":
		return usageErr("%s %s call writes a file: give -o PATH (%s)", article(does), does, mediaExtList(does))
	case mediaKindOf(out) != does:
		return usageErr("-o %s does not look like %s %s: use %s", filepath.Base(out), article(does), does, mediaExtList(does))
	}
	return nil
}

func article(noun string) string {
	if strings.HasPrefix(noun, "i") {
		return "an"
	}
	return "a"
}

// mediaError is what a failed generation says, in a line. A key is never in it: ToolNexus keeps
// keys out of its errors.
func mediaError(err error) string {
	var me *tn.MediaError
	if errors.As(err, &me) && me.Status != "failed" && me.Status != "" {
		return firstLine(me.Status+": "+me.Message, 400)
	}
	return firstLine(err.Error(), 400)
}

// mediaAttempt runs a direct image or video call against one profile of the chain. It returns the
// exit code, the model and, on failure, the reason. A success writes -o and fills in r.res.
func (r *run) mediaAttempt(ctx context.Context, name string, primary bool) (code int, model, msg string) {
	res := r.res
	p := r.cfg.Profiles[name]
	res.Profile, res.runs = name, runsOf(p, r.lookup)
	r.provider = p.Provider
	cfg, model, err := r.mediaConfig(name, p, primary, "inline", "")
	res.Model = model
	if err != nil {
		return ExitConfig, model, err.Error()
	}
	if r.picture != "" && !startsWithPicture(p) {
		return ExitConfig, model, fmt.Sprintf("profile %q (%s) makes a video from words only; the picture was not sent anywhere. Use a fal profile with an image-to-video model", name, p.Provider)
	}
	client, err := newMediaClient(p, cfg)
	if err != nil {
		return ExitConfig, model, fmt.Sprintf("profile %q: %v", name, err)
	}
	media, err := tn.CreateMedia(client)
	if err != nil {
		return ExitConfig, model, fmt.Sprintf("profile %q: %v", name, err)
	}
	if err := r.meter.room(true); err != nil { // before a generation is paid for; also opens the ledger
		if f := r.meter.failure(); f != nil {
			return ExitIO, model, "budget ledger: " + f.Error()
		}
		return ExitIncomplete, model, r.meter.stoppedReason()
	}
	rates, source := r.pricer.resolve(ctx, r.modelOf(name, primary), p)

	var mres tn.MediaResult
	if p.Does == DoesVideo {
		mres, err = media.Video(ctx, tn.VideoInput{Prompt: r.input.text, Image: r.picture})
	} else {
		mres, err = media.Image(ctx, tn.ImageInput{Prompt: r.input.text})
	}
	if err != nil { // nothing was reported, so nothing is counted
		res.Turns, res.Usage = r.meter.snapshot()
		res.USD, res.USDSource = r.meter.cost()
		return ExitError, model, mediaError(err)
	}
	if mres.Model != "" {
		res.Model = mres.Model
	}
	// a generation that was made is paid for, whatever happens to the file after
	chargeErr := r.chargeGeneration(p.Does, nil, mres, name, p, rates, source)
	res.Turns, res.Usage = r.meter.snapshot()
	res.USD, res.USDSource = r.meter.cost()
	if f := r.meter.failure(); f != nil {
		return ExitIO, model, "budget ledger: " + f.Error()
	}

	if len(mres.Files) == 0 {
		return ExitError, model, "the provider returned no file"
	}
	if len(mres.Files) > 1 {
		r.warn("the provider returned %d files; the first was written to -o", len(mres.Files))
	}
	data, err := mediaBytes(mres.Files[0])
	if err != nil {
		return ExitError, model, err.Error()
	}
	if want := mediaKindOf(r.outPath); want != p.Does || !mimeFits(p.Does, mres.Files[0].MimeType) {
		r.warn("the provider returned %s for %s", firstNonEmpty(mres.Files[0].MimeType, "a file of unknown type"), filepath.Base(r.outPath))
	}
	if err := writeBytes(r.outPath, data); err != nil {
		return ExitIO, model, err.Error()
	}
	cwd, _ := os.Getwd()
	r.mu.Lock()
	r.changed[relTo(absWorkdir(r.expand(r.o.workdir), cwd), r.outPath)] = true
	r.mu.Unlock()
	if errors.Is(chargeErr, errBudgetExceeded) { // the file is made and kept; the limit is what stops the run
		return ExitIncomplete, model, r.meter.stoppedReason()
	}
	return ExitOK, model, ""
}

// mimeFits says whether a MIME type is one an image or a video can have. An empty type is not
// held against the provider.
func mimeFits(does, mime string) bool {
	mime = strings.ToLower(mime)
	if mime == "" {
		return true
	}
	return strings.HasPrefix(mime, does+"/")
}

// writeBytes writes a file, the whole of it or nothing: it is written beside the target and moved
// into place, so a call that stops part way never leaves half an image at -o.
func writeBytes(p string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return fmt.Errorf("write %s: %v", p, err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".askx-*")
	if err != nil {
		return fmt.Errorf("write %s: %v", p, err)
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmp.Name(), 0o644)
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), p)
	}
	if werr != nil {
		os.Remove(tmp.Name())
		return fmt.Errorf("write %s: %v", p, werr)
	}
	return nil
}

// mediaBytes is what a file the provider made holds: the bytes it returned inline, or the file it
// wrote. A URL is not fetched: askx asks ToolNexus to gather the file itself, so one that is still
// a URL comes from a client that would not.
func mediaBytes(f tn.MediaFile) ([]byte, error) {
	switch {
	case f.Data != "":
		b, err := base64.StdEncoding.DecodeString(f.Data)
		if err != nil {
			return nil, fmt.Errorf("the provider's file is not valid base64: %v", err)
		}
		return b, nil
	case f.Path != "":
		b, err := os.ReadFile(f.Path)
		if err != nil {
			return nil, fmt.Errorf("read the generated file: %v", err)
		}
		return b, nil
	}
	return nil, errors.New("the provider returned a URL, not a file, and askx does not fetch URLs")
}

// chargeGeneration counts one generation in the call and the ledger: its units, its tokens and
// its USD (meter.chargeMedia). args are the arguments of a tool call; a direct call has none.
func (r *run) chargeGeneration(does string, args map[string]any, mres tn.MediaResult, name string, p *Profile, rates Rates, source string) error {
	units, uw := mediaUnits(does, args, mres.Files)
	if uw != "" {
		r.warn("profile %q: %s", name, uw)
	}
	c := mediaCharge{units: units}
	if u := mres.Usage; u != nil {
		if u.InputTokens != nil {
			c.in = int64(*u.InputTokens)
		}
		if u.OutputTokens != nil {
			c.out = int64(*u.OutputTokens)
		}
		if u.CostUsd != nil && *u.CostUsd > 0 {
			c.usd = *u.CostUsd
		}
	}
	if p.Cost != "" {
		c.cost, _ = parseSize(p.Cost)
	}
	w, err := r.meter.chargeMedia(c, rates, source)
	if w != "" {
		r.warn("profile %q: %s", name, w)
	}
	return err
}

// mediaUnits is what a generation is counted in (spec 16.7): one for an image; for a video the
// seconds the call asked for, else the length of the file when it is an MP4 or MOV, else one,
// and the warning says the length was not known.
func mediaUnits(does string, args map[string]any, files []tn.MediaFile) (float64, string) {
	if does != DoesVideo {
		return 1, ""
	}
	if s, ok := numberOf(args["seconds"]); ok && s > 0 {
		return s, ""
	}
	if len(files) > 0 {
		if s, ok := fileSeconds(files[0]); ok && s > 0 {
			return math.Ceil(s), ""
		}
	}
	return 1, "the length of the video is not known (the call named no seconds and the file has no readable length): charged as 1 second"
}

func numberOf(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

// fileSeconds is the length of a video file in seconds, read from its header.
func fileSeconds(f tn.MediaFile) (float64, bool) {
	switch {
	case f.Data != "":
		b, err := base64.StdEncoding.DecodeString(f.Data)
		if err != nil {
			return 0, false
		}
		return mp4Seconds(bytes.NewReader(b), int64(len(b)))
	case f.Path != "":
		fh, err := os.Open(f.Path)
		if err != nil {
			return 0, false
		}
		defer fh.Close()
		st, err := fh.Stat()
		if err != nil {
			return 0, false
		}
		return mp4Seconds(fh, st.Size())
	}
	return 0, false
}

// mp4Seconds reads the length of an MP4 or MOV file from its movie header: the duration in the
// mvhd box inside moov, over its timescale. Only the headers of the boxes are read.
func mp4Seconds(r io.ReaderAt, size int64) (float64, bool) {
	var scan func(off, end int64, want string, depth int) (int64, int64, bool)
	// scan walks the boxes between off and end for one of the type want, and returns where its
	// content starts and ends.
	scan = func(off, end int64, want string, depth int) (int64, int64, bool) {
		for off+8 <= end {
			var hdr [16]byte
			if _, err := r.ReadAt(hdr[:8], off); err != nil {
				return 0, 0, false
			}
			n := int64(binary.BigEndian.Uint32(hdr[:4]))
			typ := string(hdr[4:8])
			head := int64(8)
			switch n {
			case 0:
				n = end - off
			case 1:
				if _, err := r.ReadAt(hdr[8:16], off+8); err != nil {
					return 0, 0, false
				}
				n = int64(binary.BigEndian.Uint64(hdr[8:16]))
				head = 16
			}
			if n < head || off+n > end {
				return 0, 0, false
			}
			switch {
			case typ == want:
				return off + head, off + n, true
			case typ == "moov" && want == "mvhd" && depth == 0:
				if s, e, ok := scan(off+head, off+n, want, depth+1); ok {
					return s, e, true
				}
			}
			off += n
		}
		return 0, 0, false
	}
	s, e, ok := scan(0, size, "mvhd", 0)
	if !ok || e-s < 20 {
		return 0, false
	}
	var b [32]byte
	n, _ := r.ReadAt(b[:min(int64(len(b)), e-s)], s)
	var scale uint32
	var dur uint64
	switch b[0] { // the version of the box
	case 0:
		if n < 20 {
			return 0, false
		}
		scale, dur = binary.BigEndian.Uint32(b[12:16]), uint64(binary.BigEndian.Uint32(b[16:20]))
	case 1:
		if n < 32 {
			return 0, false
		}
		scale, dur = binary.BigEndian.Uint32(b[20:24]), binary.BigEndian.Uint64(b[24:32])
	default:
		return 0, false
	}
	if scale == 0 {
		return 0, false
	}
	return float64(dur) / float64(scale), true
}

// mediaDir is where the files the tools make are kept: $ASKX_HOME/media/RUN_ID, private to the
// user, so that nothing is put in a working directory that nobody asked for. It is made when the
// first generation of the run starts, so a call that makes none leaves nothing behind, and the
// directories that nothing has been written to for audit.keep_days days are deleted then.
func (r *run) mediaDir() string { return filepath.Join(r.o.home, "media", r.res.RunID) }

// makeMediaDir creates the media directory of the run, once.
func (r *run) makeMediaDir() error {
	r.mediaOnce.Do(func() {
		if r.mediaErr = os.MkdirAll(r.mediaDir(), 0o700); r.mediaErr == nil {
			pruneMedia(r.o.home, r.cfg.auditKeepDays())
		}
	})
	return r.mediaErr
}

// pruneMedia deletes the media directories of runs that nothing has written to for more than days
// days.
func pruneMedia(h string, days int) {
	if days <= 0 {
		return
	}
	cut := time.Now().AddDate(0, 0, -days)
	root := filepath.Join(h, "media")
	ents, _ := os.ReadDir(root)
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().Before(cut) {
			os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}

// mediaTool is the media client behind the tools of a text call. It holds a generation to the
// budget (there must be room before one is paid for), counts it when it is made, and keeps what
// it makes: a file that came back as bytes is written into the media directory, so that every
// generation that was paid for is somewhere a person can find it.
type mediaTool struct {
	tn.MediaClient
	r       *run
	verb    string // image or video: the one verb this profile is offered for
	profile string
	prof    *Profile
	dir     string
	seq     atomic.Int64
}

func (m *mediaTool) Supports(verb string) bool { return verb == m.verb && m.MediaClient.Supports(verb) }

// Args passes on what the client accepts for the verb; nil means every argument of the verb.
func (m *mediaTool) Args(verb string) []tn.MediaArg {
	if p, ok := m.MediaClient.(tn.MediaArgsProvider); ok {
		return p.Args(verb)
	}
	return nil
}

func (m *mediaTool) Image(ctx context.Context, args map[string]any, call tn.MediaCall) (tn.MediaResult, error) {
	return m.generate(ctx, DoesImage, args, call, m.MediaClient.Image)
}

func (m *mediaTool) Video(ctx context.Context, args map[string]any, call tn.MediaCall) (tn.MediaResult, error) {
	return m.generate(ctx, DoesVideo, args, call, m.MediaClient.Video)
}

func (m *mediaTool) generate(ctx context.Context, verb string, args map[string]any, call tn.MediaCall, do func(context.Context, map[string]any, tn.MediaCall) (tn.MediaResult, error)) (tn.MediaResult, error) {
	r := m.r
	if err := r.meter.room(true); err != nil {
		if f := r.meter.failure(); f != nil {
			return tn.MediaResult{}, fmt.Errorf("budget ledger: %v", f)
		}
		return tn.MediaResult{}, fmt.Errorf("not generated: %s", r.meter.stoppedReason())
	}
	if err := r.makeMediaDir(); err != nil {
		return tn.MediaResult{}, fmt.Errorf("not generated: the folder for the files is not there: %v", err)
	}
	rates, source := r.pricer.resolve(ctx, r.modelOf(m.profile, false), m.prof)
	res, err := do(ctx, args, call)
	if err != nil {
		return res, err
	}
	res.Files = m.keep(verb, res.Files)
	if cerr := r.chargeGeneration(verb, args, res, m.profile, m.prof, rates, source); cerr != nil && !errors.Is(cerr, errBudgetExceeded) {
		return res, cerr // the ledger could not be written
	}
	// a generation that ends over the limit is delivered: it is made and paid for. The limit stops
	// the run at its next turn.
	return res, nil
}

// keep saves what a generation made and notes the files for the result: bytes that came back inline
// are written into the media directory and named by their path from then on.
func (m *mediaTool) keep(verb string, files []tn.MediaFile) []tn.MediaFile {
	r := m.r
	out := make([]tn.MediaFile, 0, len(files))
	for _, f := range files {
		if f.Path == "" && f.Data != "" {
			b, err := base64.StdEncoding.DecodeString(f.Data)
			if err == nil {
				p := filepath.Join(m.dir, fmt.Sprintf("%s-%d%s", verb, m.seq.Add(1), extForMime(verb, f.MimeType)))
				if werr := writeBytes(p, b); werr == nil {
					f.Path, f.Data = p, ""
				} else {
					r.warn("a generated %s could not be kept: %v", verb, werr)
				}
			}
		}
		switch {
		case f.Path != "":
			r.mu.Lock()
			r.changed[relTo(r.workdirFor(), f.Path)] = true
			r.mu.Unlock()
		case f.Data == "":
			r.warn("the provider returned a URL for a %s, not a file (%s): askx does not fetch URLs", verb, hostOnly(f.URL))
		}
		out = append(out, f)
	}
	return out
}

// workdirFor is the directory a file is named relative to in the result.
func (r *run) workdirFor() string {
	cwd, _ := os.Getwd()
	return absWorkdir(r.expand(r.o.workdir), cwd)
}

// extForMime is the extension of a generated file.
func extForMime(verb, mime string) string {
	switch strings.ToLower(strings.SplitN(mime, ";", 2)[0]) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "video/mp4":
		return ".mp4"
	case "video/quicktime":
		return ".mov"
	case "video/webm":
		return ".webm"
	}
	if verb == DoesVideo {
		return ".mp4"
	}
	return ".png"
}

// mediaTools builds the router behind generate_image and generate_video for a text call: one
// client for each of defaults.image and defaults.video that can be used, and nothing when neither
// can. A profile that cannot be used is not offered, and the audit record says why, so a model is
// not given a tool that could only fail: its key is not set, or a USD limit is in force and
// nothing prices it. It returns the router and the names of the tools it made.
func (r *run) mediaTools(ctx context.Context) (*tn.Media, map[string]bool) {
	var clients []tn.MediaClient
	names := map[string]bool{}
	dir := r.mediaDir()
	usd := r.usdLimit > 0 || r.tree != nil && r.tree.USD != nil && *r.tree.USD > 0
	for _, verb := range []string{DoesImage, DoesVideo} {
		name := r.cfg.defaultFor(verb)
		p := r.cfg.Profiles[name]
		if name == "" || p == nil || p.Does != verb {
			continue
		}
		tool := map[string]string{DoesImage: toolImage, DoesVideo: toolVideo}[verb]
		if usd { // a USD limit holds only what can be priced; the price of the rest is looked up when it is used
			if _, source := r.pricer.resolve(ctx, r.modelOf(name, false), p); source == SourceNone {
				r.warn("%s is not offered: profile %q has no price, and a USD budget needs one", tool, name)
				continue
			}
		}
		cfg, _, err := r.mediaConfig(name, p, false, "download", dir)
		if err != nil {
			r.warn("%s is not offered: %v", tool, err)
			continue
		}
		c, err := newMediaClient(p, cfg)
		if err != nil {
			r.warn("%s is not offered: profile %q: %v", tool, name, err)
			continue
		}
		clients = append(clients, &mediaTool{MediaClient: c, r: r, verb: verb, profile: name, prof: p, dir: dir})
		names[tool] = true
	}
	if len(clients) == 0 {
		return nil, nil
	}
	m, err := tn.CreateMedia(clients...)
	if err != nil {
		return nil, nil
	}
	return m, names
}

// paid says what the policy makes of a model's call to a media tool: a generation costs money,
// so it is a secure operation (spec section 9). Under deny it is refused, under ask it is put to
// someone, and bypass allows it. A person's own call (askx -p fal ... -o x.png) is not a model's,
// and is not held to this.
func (g *gate) paid(ev tn.BeforeToolEvent) *verdict {
	if !g.r.paidTools[ev.Name] {
		return nil
	}
	why := "paid generation: " + ev.Name
	switch g.mode {
	case ApproveBypass:
		return nil
	case ApproveAsk:
		return &verdict{action: actAsk, reason: why}
	}
	if g.r.approve == ApproveAsk { // ask was set, and nobody can be asked
		return &verdict{action: actDeny, reason: why + g.noAsker()}
	}
	return &verdict{action: actDeny, reason: why + " (a model's paid generation needs --approve ask or bypass)"}
}

// paidInRun says why a direct image or video call may not be made, "" when it may. A call that
// starts inside a run was started by a tool of that run, a model's shell, so it is a model's
// paid generation as much as a call to generate_image is: it is made only where the run allows
// it without asking, which is bypass. Nobody can be asked inside a run. A person's own call at
// the top of a run is not held to this.
func (r *run) paidInRun() string {
	if !r.inh.nested() || r.approve == ApproveBypass {
		return ""
	}
	why := fmt.Sprintf("paid generation: %s %s call started inside a run is made only with approve: bypass, and this run has approve: %s", article(r.media), r.media, r.approve)
	if r.approve == ApproveAsk {
		why += " (nobody can be asked inside a run)"
	}
	return why
}

// readyPath is the path a media tool names in its output: "image ready: /path/x.png".
func readyPath(out string) string {
	line := strings.TrimSpace(out)
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	if _, rest, ok := strings.Cut(line, " ready: "); ok {
		if rest = strings.TrimSpace(rest); !strings.Contains(rest, "://") { // a URL is not where a file is
			return rest
		}
	}
	return ""
}
