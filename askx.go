// Package askx is the Go library of askx: `sh -c` for models. One call in, one result out,
// inside a budget, a policy and an audit trail. It reads the same askx.yaml as the CLI and
// goes through the same code.
package askx

import (
	iaskx "github.com/muthuishere/askx/internal/askx"
)

// Exit codes, as the CLI returns them and as Result.ExitCode carries them.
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
	ErrConfig     = iaskx.ErrConfig
	ErrIncomplete = iaskx.ErrIncomplete
	ErrDenied     = iaskx.ErrDenied
	ErrPending    = iaskx.ErrPending
	ErrIO         = iaskx.ErrIO
	ErrUsage      = iaskx.ErrUsage
)

type (
	// Client holds the config and the settings every call shares. Safe for concurrent use.
	Client = iaskx.Client
	// Option changes how a Client or one call behaves.
	Option = iaskx.Option
	// Result is the object askx --json prints.
	Result = iaskx.Result
	// Usage is the token count of a call.
	Usage = iaskx.Usage
	// ToolCall is one tool call in a Result.
	ToolCall = iaskx.ToolCall
	// PendingRequest is what a stopped run waits for.
	PendingRequest = iaskx.PendingRequest
	// StreamEvent is one event of a streaming call.
	StreamEvent = iaskx.StreamEvent
)

// New reads the config and returns a Client.
func New(opts ...Option) (*Client, error) { return iaskx.New(opts...) }

// DefaultHome returns the askx home directory: $ASKX_HOME, $XDG_CONFIG_HOME/askx or
// ~/.config/askx.
func DefaultHome(env func(string) string) string { return iaskx.DefaultHome(env) }

// Home sets the askx home directory.
func Home(dir string) Option { return iaskx.WithHome(dir) }

// Workdir sets the directory the tools work in and write inside.
func Workdir(dir string) Option { return iaskx.WithWorkdir(dir) }

// Agent calls an agent by name.
func Agent(name string) Option { return iaskx.WithAgent(name) }

// Profile picks the profile for the call.
func Profile(name string) Option { return iaskx.WithProfile(name) }

// Model overrides the profile's model.
func Model(id string) Option { return iaskx.WithModel(id) }

// Tools sets the tools mode: standard, none, freehand or code.
func Tools(mode string) Option { return iaskx.WithTools(mode) }

// Budget limits the call to this many tokens.
func Budget(tokens int64) Option { return iaskx.WithBudget(tokens) }

// BudgetUSD limits the call to this many US dollars.
func BudgetUSD(usd float64) Option { return iaskx.WithBudgetUSD(usd) }

// Approve sets the approval mode: deny, ask or bypass.
func Approve(mode string) Option { return iaskx.WithApprove(mode) }

// Session continues, or starts, a stored conversation.
func Session(id string) Option { return iaskx.WithSession(id) }

// Schema validates the answer against a JSON Schema, given as a file path or inline JSON.
func Schema(spec string) Option { return iaskx.WithSchema(spec) }

// File attaches a file: text, image or PDF.
func File(path string) Option { return iaskx.WithFile(path) }

// Attach attaches an image or PDF held in memory.
func Attach(m MemMedia) Option { return iaskx.WithMedia(m) }

// Out writes the answer to this file.
func Out(path string) Option { return iaskx.WithOut(path) }

// System replaces the system prompt.
func System(text string) Option { return iaskx.WithSystem(text) }

// OnEvent streams events while the call runs and ends with a done or error event.
func OnEvent(fn func(StreamEvent)) Option { return iaskx.WithOnEvent(fn) }
