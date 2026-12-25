package askx

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	tn "github.com/muthuishere/toolnexus/golang"
)

// The files a run made with a command (spec 16.8). The file tools say what they write; a shell
// command does not, and neither does a CLI that has tools of its own. So after such a run askx looks
// once at the working directory for files that changed while it ran, and decides whose each one is:
//
//   - the run's own (files): it changed while one of its commands ran, and that command, its output
//     or the answer names it. A CLI with its own tools is one command as long as the run; its answer
//     must name the file, and no other run of this process may have been at work in the directory.
//   - perhaps another's (files_unsure): it changed during the run and none of that holds.

const (
	madeTime     = 2 * time.Second
	madeEntries  = 100_000
	madeFiles    = 100     // in each list
	maxMadeWords = 1 << 20 // how much of what a command said is searched for names
)

// ranTool is a call that may have made files it does not name as such.
type ranTool struct {
	from, to time.Time
	words    string
}

// made is what a run keeps to find the files it made. run.mu guards it.
type made struct {
	from    time.Time
	dir     string // the working directory, set once the run may make files
	began   map[string]time.Time
	ran     []ranTool
	ownTool bool // the backend has tools askx does not see
	unsure  map[string]bool
	members map[string]bool // files of the members of a council
	claim   *folderClaim
}

// quietTools change nothing in the working directory, or name what they change.
var quietTools = map[string]bool{"read": true, "grep": true, "glob": true, "webfetch": true, "history": true, "skill": true, "todowrite": true}

func (r *run) toolBegan(name, id string) {
	if fileWriters[name] || quietTools[name] {
		return
	}
	now := fileMoment()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.made.began == nil {
		r.made.began = map[string]time.Time{}
	}
	r.made.began[id] = now
}

func (r *run) toolRan(ev tn.AfterToolEvent) {
	if fileWriters[ev.Name] || quietTools[ev.Name] {
		return
	}
	now := fileMoment()
	var b strings.Builder
	for _, v := range ev.Args {
		if s, ok := v.(string); ok {
			b.WriteString(s + "\n")
		}
	}
	b.WriteString(ev.Result.Output)
	w := b.String()
	if len(w) > maxMadeWords {
		w = w[:maxMadeWords/2] + "\n" + w[len(w)-maxMadeWords/2:]
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	from, ok := r.made.began[ev.ID]
	if !ok {
		from = r.made.from
	}
	r.made.ran = append(r.made.ran, ranTool{from, now, w})
}

// mayMake notes that the run may make files in dir from now on.
func (r *run) mayMake(dir string, own bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.made.dir, r.made.ownTool = dir, own
	if r.made.from.IsZero() {
		r.made.from = fileMoment()
	}
	if r.made.claim == nil {
		r.made.claim = claimFolder(realPath(dir))
	}
}

// forgetMade is for a profile that failed: the next one of the chain answers for its own files only.
func (r *run) forgetMade() {
	r.made.from, r.made.began, r.made.ran, r.made.ownTool = fileMoment(), nil, nil, false
}

// addMember takes what a member of the council made: it is of this run too.
func (r *run) addMember(res *Result) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.made.members == nil {
		r.made.members, r.made.unsure = map[string]bool{}, map[string]bool{}
	}
	for _, f := range res.Files {
		r.made.members[f] = true
	}
	for _, f := range res.FilesUnsure {
		r.made.unsure[f] = true
	}
}

// addMade adds to the result the files that only the working directory knows of.
func (r *run) addMade() {
	r.mu.Lock()
	m := r.made
	for f := range m.members {
		r.changed[f] = true
	}
	known := map[string]bool{}
	for f := range r.changed {
		known[f] = true
	}
	r.mu.Unlock()
	alone := true
	if m.claim != nil {
		alone = m.claim.release()
	}
	var sure []string
	unsure := map[string]bool{}
	for f := range m.unsure {
		unsure[f] = true
	}
	if m.dir != "" && (len(m.ran) > 0 || m.ownTool) {
		found, all := changedSince(m.dir, r.o.home, userHome(r.o.env), m.from)
		if !all {
			r.warn("not all of %s was searched for files the run made: it is too large", m.dir)
		}
		real := map[string]bool{}
		for f := range known {
			if !filepath.IsAbs(f) {
				f = filepath.Join(m.dir, f)
			}
			real[realPath(f)] = true
		}
		root := realPath(m.dir)
		for _, f := range found {
			switch {
			case real[filepath.Join(root, f.path)]:
			case m.owns(f, r.res.Answer, alone):
				sure = append(sure, f.path)
			case !f.old, names(r.res.Answer, filepath.Base(f.path)): // a file nobody named and that only its metadata says changed is left out
				unsure[f.path] = true
			}
		}
	}
	if len(sure) > madeFiles {
		r.warn("%d files the run made are not listed", len(sure)-madeFiles)
		sure = sure[:madeFiles]
	}
	for _, f := range sure {
		known[f] = true
	}
	var rest []string
	for f := range unsure {
		if !known[f] {
			rest = append(rest, f)
		}
	}
	sort.Strings(rest)
	if len(rest) > madeFiles {
		r.warn("%d more files changed in the working directory during the run", len(rest)-madeFiles)
		rest = rest[:madeFiles]
	}
	r.mu.Lock()
	for _, f := range sure {
		r.changed[f] = true
	}
	r.mu.Unlock()
	r.res.FilesUnsure = rest
}

func (m *made) owns(f foundFile, answer string, alone bool) bool {
	name := filepath.Base(f.path)
	inAnswer := alone && names(answer, name)
	for _, c := range m.ran {
		if f.in(c.from, c.to) && (names(c.words, name) || inAnswer && !f.old) {
			return true
		}
	}
	return m.ownTool && inAnswer && !f.old
}

// names says whether a text has a file name in it, as a word.
func names(text, name string) bool {
	part := func(c rune, n int) bool {
		return n > 0 && (c == '_' || c == '-' || unicode.IsLetter(c) || unicode.IsDigit(c))
	}
	for i := 0; ; {
		n := strings.Index(text[i:], name)
		if n < 0 {
			return false
		}
		i += n
		end := i + len(name)
		// a full stop may end a sentence; one with more after it is another name
		tail := text[end:]
		after := !part(utf8.DecodeRuneInString(tail)) && !(strings.HasPrefix(tail, ".") && part(utf8.DecodeRuneInString(tail[1:])))
		if after && !part(utf8.DecodeLastRuneInString(text[:i])) && !strings.HasSuffix(text[:i], ".") {
			return true
		}
		i = end
	}
}

type foundFile struct {
	path string // relative to the directory
	mod  time.Time
	meta time.Time // when anything of it changed: a copy that keeps the date of its source shows only here
	old  bool      // only the metadata changed
}

// in says whether the file changed between two moments (fileMoment).
func (f foundFile) in(from, to time.Time) bool {
	is := func(t time.Time) bool { return t.After(from) && !t.After(to) }
	return is(f.mod) || is(f.meta)
}

// changedSince looks for the regular files of a directory that changed since a time, the nearest
// first. Hidden files and directories, node_modules and askx's own home are skipped and no link is
// followed. In a home directory, or above it, only its own files are looked at. all is false when it
// stopped before it had seen everything.
func changedSince(dir, home, user string, since time.Time) (out []foundFile, all bool) {
	root, own := realPath(dir), realPath(home)
	top := user != "" && inside(root, realPath(user))
	end := time.Now().Add(madeTime)
	seen := 0
	for queue := []string{"."}; len(queue) > 0; queue = queue[1:] {
		ents, _ := os.ReadDir(filepath.Join(root, queue[0]))
		for _, e := range ents {
			if seen++; seen > madeEntries || seen%256 == 0 && time.Now().After(end) {
				return out, false
			}
			p := filepath.Join(queue[0], e.Name())
			switch {
			case strings.HasPrefix(e.Name(), "."):
			case e.IsDir():
				if !top && e.Name() != "node_modules" && filepath.Join(root, p) != own {
					queue = append(queue, p)
				}
			case e.Type().IsRegular():
				st, err := e.Info()
				if err != nil {
					continue
				}
				f := foundFile{path: p, mod: st.ModTime(), meta: metaTime(st), old: !st.ModTime().After(since)}
				if !f.old || f.meta.After(since) {
					out = append(out, f)
				}
			}
		}
	}
	return out, true
}

// folderClaim says that a run which may make files is at work in a directory.
type folderClaim struct {
	dir    string
	starts int
	busy   bool
	once   sync.Once
	alone  bool
}

var folders = struct {
	sync.Mutex
	at map[string]*[2]int // runs at work, and how many have started
}{at: map[string]*[2]int{}}

func claimFolder(dir string) *folderClaim {
	folders.Lock()
	defer folders.Unlock()
	n := folders.at[dir]
	if n == nil {
		n = &[2]int{}
		folders.at[dir] = n
	}
	n[0]++
	n[1]++
	return &folderClaim{dir: dir, starts: n[1], busy: n[0] > 1}
}

// release ends the claim and says whether no other run was at work there in the meantime.
func (c *folderClaim) release() bool {
	c.once.Do(func() {
		folders.Lock()
		defer folders.Unlock()
		n := folders.at[c.dir]
		n[0]--
		c.alone = !c.busy && n[1] == c.starts
		if n[0] == 0 {
			delete(folders.at, c.dir)
		}
	})
	return c.alone
}

// hasOwnTools says whether a backend can change files with tools askx does not see: every ACP agent,
// and a one-shot CLI except claude, which is started with none (adapter.go).
func hasOwnTools(p *Profile, b backend) bool {
	return b.Style == "acp" || b.Style == "cli" && (b.Preset != "claude" || p.Command != "" || len(p.Args) > 0)
}
