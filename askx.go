// Package askx is the Go library of askx, which runs agents and models. One call in, one result out,
// inside a budget, a policy and an audit trail. It reads the same askx.yaml as the command and
// goes through the same code, so a call made here is held to what a call made there is.
//
//	c, err := askx.New(askx.Budget(200_000))
//	res, err := c.Ask(ctx, "summarize this", askx.File("notes.md"))
//	yes, err := c.Decide(ctx, "does this log show a failure?", askx.File("ci.log"))
//
// A call returns its Result whether or not it succeeded. The error wraps the sentinel of the
// exit code (ErrUsage, ErrConfig, ErrIncomplete, ErrIO, ErrDenied, ErrPending), so errors.Is
// tells the cases apart; an exit code of 1 has no sentinel and its error carries the reason. A
// Decide that answers no or unsure returns a nil error: those are answers, and Result.ExitCode
// says which.
package askx

import (
	iaskx "github.com/muthuishere/askx/internal/askx"
)

// Exit codes, as the command returns them and as Result.ExitCode carries them.
const (
	ExitOK         = iaskx.ExitOK
	ExitError      = iaskx.ExitError
	ExitUsage      = iaskx.ExitUsage
	ExitConfig     = iaskx.ExitConfig
	ExitIncomplete = iaskx.ExitIncomplete
	ExitIO         = iaskx.ExitIO
	ExitDenied     = iaskx.ExitDenied
	ExitPending    = iaskx.ExitPending
	ExitNo         = iaskx.ExitNo
	ExitUnsure     = iaskx.ExitUnsure
)

// Errors a call wraps, so errors.Is tells the cases apart.
var (
	ErrUsage      = iaskx.ErrUsage
	ErrConfig     = iaskx.ErrConfig
	ErrIncomplete = iaskx.ErrIncomplete
	ErrIO         = iaskx.ErrIO
	ErrDenied     = iaskx.ErrDenied
	ErrPending    = iaskx.ErrPending
)

type (
	// Client holds the config and the settings every call shares: the budget, the policy and the
	// price function, so a call that starts another is counted in the same run. Safe for
	// concurrent use. Its methods are Ask, Decide, Approve, Decline and Show.
	Client = iaskx.Client
	// Option changes how a Client or one call behaves. An option given to a call wins over the
	// same option given to New.
	Option = iaskx.Option
	// Result is the object askx --json prints.
	Result = iaskx.Result
	// Usage is the token count of a call.
	Usage = iaskx.Usage
	// ToolCall is one tool call in a Result.
	ToolCall = iaskx.ToolCall
	// PendingRequest is what a stopped run waits for. For an approval, Data holds the tool, its
	// arguments with secrets scrubbed, and the reason it was asked about. Partial says that a part
	// of the arguments is hidden or cut; Client.Show has all of it.
	PendingRequest = iaskx.PendingRequest
	// StreamEvent is one event of a streaming call.
	StreamEvent = iaskx.StreamEvent
	// Model names what a call is to be priced for: the argument of the function given to Price.
	Model = iaskx.Model
	// Rates is a price in US dollars: In, Out and Cached per million tokens, or Unit per image or
	// per second of video. A Cached of 0 means the In rate, and zero rates are not a price.
	Rates = iaskx.Rates
	// MemMedia is an image or a PDF (for Decide, also audio or a video) held in memory, for Media.
	MemMedia = iaskx.MemMedia
)

// New reads the config and returns a Client. A config that cannot be used is an error that
// wraps ErrConfig.
func New(opts ...Option) (*Client, error) { return iaskx.New(opts...) }

// DefaultHome returns the askx home directory: $ASKX_HOME, $XDG_CONFIG_HOME/askx or
// ~/.config/askx.
func DefaultHome(env func(string) string) string { return iaskx.DefaultHome(env) }

// Home sets the askx home directory.
func Home(dir string) Option { return iaskx.WithHome(dir) }

// Workdir sets the directory the tools work in and write inside. A relative path given to File
// or Out is the process's, as -f and -o are; a caller that sets a Workdir passes absolute ones.
func Workdir(dir string) Option { return iaskx.WithWorkdir(dir) }

// Agent calls an agent by name.
func Agent(name string) Option { return iaskx.WithAgent(name) }

// Profile picks the profile for the call.
func Profile(name string) Option { return iaskx.WithProfile(name) }

// ModelID overrides the profile's model. (It is not called Model, which is the type that Price
// is given.)
func ModelID(id string) Option { return iaskx.WithModel(id) }

// Tools sets the tools mode: standard, none, freehand or code.
func Tools(mode string) Option { return iaskx.WithTools(mode) }

// Budget limits the call to this many tokens. Inside a run it may only lower what the run has.
func Budget(tokens int64) Option { return iaskx.WithBudget(tokens) }

// BudgetUSD limits the call to this many US dollars, which needs prices (Price, a price hook or
// a profile's price). Inside a run it may only lower what the run has.
func BudgetUSD(usd float64) Option { return iaskx.WithBudgetUSD(usd) }

// Approve sets the approval mode: deny, ask or bypass. Inside a run it may only tighten what the
// run has.
func Approve(mode string) Option { return iaskx.WithApprove(mode) }

// OnApproval answers each approval request of a call as it is raised, one at a time, with the
// arguments scrubbed: ok approves it, and reason says why not when it does not (it is for the
// audit record; the model is not told it). A call that has one never stops for approval. The
// callback runs on a goroutine of its own, possibly while OnEvent runs on another, so state the
// two share needs a lock.
func OnApproval(fn func(PendingRequest) (ok bool, reason string)) Option {
	return iaskx.WithOnApproval(fn)
}

// Seen goes with Client.Approve: the code that Client.Show gave with the whole request. A request that
// is Partial is approved only with it.
func Seen(code string) Option { return iaskx.WithSeen(code) }

// Session continues, or starts, a stored conversation.
func Session(id string) Option { return iaskx.WithSession(id) }

// Schema validates the answer against a JSON Schema, given as a file path or inline JSON; the
// parsed answer is Result.Data.
func Schema(spec string) Option { return iaskx.WithSchema(spec) }

// File attaches a file: text, an image or a PDF. A text call reads it into the prompt; for
// Decide it is what the question is about, or with Filter the items, and it may also be audio, a
// video or a URL when the decision profile can take one.
func File(path string) Option { return iaskx.WithFile(path) }

// Attach attaches an image or a PDF given as a path, an http(s) URL, a data: URI, "-" or
// b64:FILE. For Decide it may also be audio or a video, and the provider fetches a URL.
func Attach(src string) Option { return iaskx.WithAttach(src) }

// Media attaches an image or a PDF held in memory; for Decide also audio or a video, with its MIME.
func Media(m MemMedia) Option { return iaskx.WithMedia(m) }

// Out writes the answer, or the image or video made, to this file. An image or video call needs
// it.
func Out(path string) Option { return iaskx.WithOut(path) }

// System replaces the system prompt (an error with Agent).
func System(text string) Option { return iaskx.WithSystem(text) }

// OnEvent streams events while the call runs and ends with a done or error event. It is called
// for one event at a time, in order, but not always from the goroutine that called Ask.
func OnEvent(fn func(StreamEvent)) Option { return iaskx.WithOnEvent(fn) }

// Price gives the price of a model in place of the price hook, with the same cache. It returns
// false for a model it cannot price, which falls through to the profile's price.
func Price(fn func(Model) (Rates, bool)) Option { return iaskx.WithPrice(fn) }

// Council has the members, profiles and @agents, answer first, for rounds rounds, and the model of
// the call settle it. Result.Council holds what each of them said.
func Council(rounds int, members ...string) Option { return iaskx.WithCouncil(rounds, members...) }

// Pick makes a Decide call choose one of the options (two at least, 255 at most). A name that is
// a file stands for the text of the file.
func Pick(options ...string) Option { return iaskx.WithPick(options...) }

// Rank makes a Decide call put the items in order, the best fit for the question first (two at
// least, 1,000 at most). A name that is a file stands for the text of the file.
func Rank(items ...string) Option { return iaskx.WithRank(items...) }

// Filter makes a Decide call keep the items that pass: the lines of the files given with File.
func Filter() Option { return iaskx.WithFilter() }
