package askx

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
)

// callOpts is everything one call needs. The CLI fills it from flags and the library from
// Options; both then go through the same run (spec section 17: one ask path).
type callOpts struct {
	attachDir string // the conversation whose attached files the read tool may open
	maxTurns  int    // of the tool loop; 0 is the 10 of ToolNexus. Only the chat page sets it
	allow     string // the one command the person has already approved, by its button on the chat page
	home      string
	env       func(string) string
	workdir   string
	agent     string
	profile   string
	model     string
	tools     string
	approve   string
	session   string
	schema    string
	out       string
	system    string

	ask    []string // a council: the profiles and @agents that answer before the call's own model settles it
	rounds int      // how often they answer; 0 means what the agent says, else once

	budgetTokens limit // a limit given for this call; not set means the config decides
	budgetUSD    limit
	price        func(Model) (Rates, bool) // stands in for the price hook

	files  []string
	attach []string // an image or PDF as path, URL, data: URI, - or b64:FILE
	media  []MemMedia

	prompt     string
	input      *promptInput // the input of a council member, already read by the call that asks it
	onEvent    func(StreamEvent)
	stdin      io.Reader
	stdinPiped bool
	stderr     io.Writer

	seen       string   // with Approve: what Show gave with the whole request
	approver   Approver // answers an approval request inline: the caller's, or the terminal
	approverBy string   // who the audit record says answered: callback or terminal

	// A decision (spec section 3). decide is set by Decide and askx decide; an agent that does:
	// decision makes the call a decision too. pick, rank and filter say what a decision is asked
	// for beyond a yes or no, and belong to Decide.
	decide bool
	pick   []string
	rank   []string
	filter bool

	// viaSec starts this command again with keys from sec. Only the command line sets it: a library
	// or a server cannot replace the process it runs in.
	viaSec func([]secKey) (code int, ok bool)

	// inner marks a call made for another call, which adopts what it spent and writes the record:
	// it writes no audit record of its own.
	inner bool

	// request marks a call that came to askx serve. What it names may only lower what the server
	// would give the call: its budget and its tools mode (spec section 11).
	request bool
	// warm is the server's pool of warm ACP and CLI sessions, which a call with a session uses.
	warm *warmPool
}

func (o callOpts) clone() callOpts {
	o.files = append([]string(nil), o.files...)
	o.attach = append([]string(nil), o.attach...)
	o.media = append([]MemMedia(nil), o.media...)
	o.ask = append([]string(nil), o.ask...)
	o.pick = append([]string(nil), o.pick...)
	o.rank = append([]string(nil), o.rank...)
	return o
}

// Option changes how a Client or one call behaves.
type Option func(*callOpts)

// WithHome sets the askx home (default: $ASKX_HOME, then ~/.config/askx).
func WithHome(dir string) Option { return func(o *callOpts) { o.home = dir } }

// WithEnv sets the environment lookup (default: the process environment).
func WithEnv(env func(string) string) Option { return func(o *callOpts) { o.env = env } }

// WithWorkdir sets the directory the tools work in and write inside.
func WithWorkdir(dir string) Option { return func(o *callOpts) { o.workdir = dir } }

// WithAgent calls an agent by name.
func WithAgent(name string) Option { return func(o *callOpts) { o.agent = name } }

// WithProfile picks the profile for the call.
func WithProfile(name string) Option { return func(o *callOpts) { o.profile = name } }

// WithModel overrides the profile's model.
func WithModel(id string) Option { return func(o *callOpts) { o.model = id } }

// WithTools sets the tools mode: standard, none, freehand or code.
func WithTools(mode string) Option { return func(o *callOpts) { o.tools = mode } }

// WithBudget limits the call to this many tokens.
func WithBudget(tokens int64) Option {
	return func(o *callOpts) { o.budgetTokens = limit{set: true, n: float64(tokens)} }
}

// WithBudgetUSD limits the call to this many US dollars.
func WithBudgetUSD(usd float64) Option {
	return func(o *callOpts) { o.budgetUSD = limit{set: true, n: usd} }
}

// WithPrice gives the price of a model in place of the price hook: the same answer, cached the
// same way. It returns false for a model it cannot price.
func WithPrice(fn func(Model) (Rates, bool)) Option { return func(o *callOpts) { o.price = fn } }

// WithApprove sets the approval mode: deny, ask or bypass.
func WithApprove(mode string) Option { return func(o *callOpts) { o.approve = mode } }

// WithOnApproval answers every approval request of the call as it is raised: ok approves it, and
// reason says why not when it does not. Without it, a request ends the run with exit 7 (with a
// session) or is a denial (without one).
func WithOnApproval(fn Approver) Option {
	return func(o *callOpts) { o.approver, o.approverBy = fn, byCallback }
}

// WithSeen goes with Client.Approve: the code that Client.Show gave with the whole request.
func WithSeen(code string) Option { return func(o *callOpts) { o.seen = code } }

// WithSession continues, or starts, a stored conversation.
func WithSession(id string) Option { return func(o *callOpts) { o.session = id } }

// WithSchema validates the answer against a JSON Schema (a file path or inline JSON).
func WithSchema(spec string) Option { return func(o *callOpts) { o.schema = spec } }

// WithFile attaches a file: text, image or PDF.
func WithFile(path string) Option { return func(o *callOpts) { o.files = append(o.files, path) } }

// WithAttach attaches an image or PDF given as a path, an http(s) URL, a data: URI, - or b64:FILE.
func WithAttach(src string) Option { return func(o *callOpts) { o.attach = append(o.attach, src) } }

// WithMedia attaches an in-memory image or PDF.
func WithMedia(m MemMedia) Option { return func(o *callOpts) { o.media = append(o.media, m) } }

// WithOut writes the answer to this file.
func WithOut(path string) Option { return func(o *callOpts) { o.out = path } }

// WithSystem replaces the system prompt.
func WithSystem(text string) Option { return func(o *callOpts) { o.system = text } }

// WithCouncil has several profiles or @agents answer first, for rounds rounds, and the call's own
// model settle it. Result.Council holds what each of them said.
func WithCouncil(rounds int, members ...string) Option {
	return func(o *callOpts) { o.ask, o.rounds = append([]string(nil), members...), rounds }
}

// WithPick makes a Decide call choose one of the options. A name that is a file stands for the
// text of the file. At least two, at most 255.
func WithPick(options ...string) Option {
	return func(o *callOpts) { o.pick = append(o.pick, options...) }
}

// WithRank makes a Decide call put the items in order, the best fit for the question first. A name
// that is a file stands for the text of the file. At least two, at most 1000.
func WithRank(items ...string) Option {
	return func(o *callOpts) { o.rank = append(o.rank, items...) }
}

// WithFilter makes a Decide call keep the items that pass: the lines of the files given with
// WithFile, one item each.
func WithFilter() Option { return func(o *callOpts) { o.filter = true } }

// WithOnEvent streams events while the call runs and ends with a done or error event.
func WithOnEvent(fn func(StreamEvent)) Option { return func(o *callOpts) { o.onEvent = fn } }

// Client holds the config and the settings every call shares. It is safe for concurrent use.
type Client struct {
	base callOpts
	cfg  *Config
}

// New reads the config and returns a Client. A config that cannot be read, has an unknown key
// or fails its checks is an error wrapping ErrConfig.
func New(opts ...Option) (*Client, error) {
	var o callOpts
	for _, f := range opts {
		f(&o)
	}
	if o.env == nil {
		o.env = os.Getenv
	}
	if o.home == "" {
		o.home = home(o.env)
	}
	cfg, err := loadConfig(o.home)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	return &Client{base: o, cfg: cfg}, nil
}

// Ask runs one call. The Result is always returned, with the exit code and, on failure, the
// reason; the error wraps the sentinel of that exit code (ErrConfig, ErrDenied, ErrIncomplete,
// ErrPending, ErrIO, ErrUsage), so errors.Is tells the cases apart.
func (c *Client) Ask(ctx context.Context, prompt string, opts ...Option) (*Result, error) {
	o := c.base.clone()
	for _, f := range opts {
		f(&o)
	}
	o.prompt = prompt
	res := c.ask(ctx, &o)
	return res, res.err()
}

// Decide asks a yes-or-no question, or with WithPick, WithRank or WithFilter a pick, a ranking or a
// filter. The Result is as Ask returns it, and its ExitCode is the answer: 0 for yes, 8 for no and 9
// for unsure; none of these is an error. A pick that is not sure is 9, a ranking and a filter are 0.
// Result.Answer holds the words printed, Result.Data the object of spec section 16.8.
func (c *Client) Decide(ctx context.Context, prompt string, opts ...Option) (*Result, error) {
	o := c.base.clone()
	for _, f := range opts {
		f(&o)
	}
	o.prompt = prompt
	o.decide = true
	res := c.ask(ctx, &o)
	return res, res.err()
}

// DefaultHome returns the resolved askx home directory.
func DefaultHome(env func(string) string) string {
	if env == nil {
		env = os.Getenv
	}
	return home(env)
}

// promptWords joins the words of a command line into one prompt.
func promptWords(words []string) string { return strings.Join(words, " ") }
