// Package askx is the askx CLI and library: one call in, one result out.
package askx

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
)

// Version is set at build time.
var Version = "0.1.0-dev"

// IO is the process boundary, injectable for tests.
type IO struct {
	Stdin      io.Reader
	StdinPiped bool
	// StdinSocket is true when stdin is a socket, as a program that starts askx may give it (stdin.go)
	StdinSocket bool
	Stdout      io.Writer
	Stderr      io.Writer
	Env         func(string) string // nil = os.Getenv
	// Terminal is true when a person is at the keyboard: stdin and stderr are both a terminal.
	// Only then may an approval be asked there (spec section 9).
	Terminal bool

	// Self is the path of the askx binary. It is set by the command only, and lets a call that lacks
	// a key start itself again under sec (sec.go); empty means never.
	Self string
	args []string // the arguments Main was given

	media []MemMedia // library: in-memory attachments (unexported)
}

// out prints one JSON value on stdout, as every command except an ask does.
func out(o IO, v any) int {
	b, _ := json.Marshal(v)
	fmt.Fprintln(o.Stdout, string(b))
	return ExitOK
}

// fail prints {"status":"error","error":...} on stdout and returns the exit code.
func fail(o IO, code int, format string, a ...any) int {
	return out2(o, map[string]any{"status": "error", "error": fmt.Sprintf(format, a...)}, code)
}

func out2(o IO, v any, code int) int {
	out(o, v)
	return code
}

// agentRef is the first word of a call that names an agent: @name.
var agentRef = regexp.MustCompile(`^@([a-z0-9][a-z0-9_-]*)$`)

// Main runs askx with args (without the program name) and returns the exit code.
func Main(args []string, o IO) int {
	if o.Env == nil {
		o.Env = os.Getenv
	}
	o.args = args
	o.holdSecKeys()
	if len(args) > 0 {
		switch args[0] {
		case "profile":
			return profileCmd(args[1:], o)
		case "config":
			return configCmd(args[1:], o)
		case "init":
			return initCmd(args[1:], o)
		case "doctor":
			return doctorCmd(args[1:], o)
		case "audit":
			return auditCmd(args[1:], o)
		case "session":
			return sessionCmd(args[1:], o)
		case "agent":
			return agentCmd(args[1:], o)
		case "decide":
			return runCall(args[1:], o, true)
		case "serve":
			return serveCmd(args[1:], o)
		case "help", "-h", "--help":
			t := ""
			if len(args) > 1 {
				t = args[1]
			}
			s, ok := helpTopic(t)
			if !ok {
				fmt.Fprintln(o.Stderr, "askx: no help topic", t)
				return ExitUsage
			}
			fmt.Fprint(o.Stdout, s)
			return ExitOK
		case "install":
			// it was a command up to 0.6.1; without this the word would go to a model as a prompt
			return fail(o, ExitUsage, "there is no askx install: askx init sets up your coding agents")
		case "uninstall":
			return uninstallCmd(args[1:], o)
		case "version", "--version":
			fmt.Fprintln(o.Stdout, "askx "+Version)
			return ExitOK
		}
	}
	return runCall(args, o, false)
}

// listFlag is a flag that takes a comma-separated list. It can be given more than once.
type listFlag struct{ items []string }

func (l *listFlag) String() string { return strings.Join(l.items, ",") }

func (l *listFlag) Set(s string) error {
	for _, it := range strings.Split(s, ",") {
		l.items = append(l.items, strings.TrimSpace(it))
	}
	return nil
}

// askFlags are the flags of an ask and of a decide (spec section 16.0). Nothing else is a flag.
type askFlags struct {
	profile, out, tools, budget, approve, session, schema, model, system, workdir string
	files                                                                         multi
	ask                                                                           listFlag // text only
	rounds                                                                        int      // text only
	json, stream                                                                  bool
	pick, rank                                                                    listFlag // decide only
	filter                                                                        bool     // decide only
}

func askFlagSet(f *askFlags, decide bool) *flag.FlagSet {
	fs := flag.NewFlagSet("askx", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&f.profile, "p", "", "profile")
	fs.Var(&f.files, "f", "attach a file: text, image or PDF; - is stdin (repeatable)")
	fs.StringVar(&f.out, "o", "", "write the answer, or the generated file, to this path")
	fs.StringVar(&f.tools, "tools", "", "standard | none | freehand | code")
	fs.StringVar(&f.budget, "budget", "", "tokens (200k, 1m), USD with a leading $, or none")
	fs.StringVar(&f.approve, "approve", "", "deny | ask | bypass")
	fs.StringVar(&f.session, "session", "", "continue or start a stored conversation")
	fs.StringVar(&f.schema, "schema", "", "JSON Schema (file or inline JSON) to validate the answer against")
	fs.StringVar(&f.model, "model", "", "override the profile's model")
	fs.StringVar(&f.system, "system", "", "replace the system prompt")
	fs.StringVar(&f.workdir, "workdir", "", "working directory for tools")
	fs.BoolVar(&f.json, "json", false, "print the result object")
	fs.BoolVar(&f.stream, "stream", false, "print events as NDJSON")
	if decide {
		fs.Var(&f.pick, "pick", "choose one of these options (comma separated)")
		fs.Var(&f.rank, "rank", "put these items in order (comma separated)")
		fs.BoolVar(&f.filter, "filter", false, "keep the items that pass: the lines of -f files or stdin")
	} else {
		fs.Var(&f.ask, "ask", "have these profiles or @agents answer first (comma separated)")
		fs.IntVar(&f.rounds, "rounds", 0, "how often they answer, reading each other from the second on")
	}
	return fs
}

// runCall is askx [flags] [@AGENT] PROMPT, and with decide, askx decide [flags] [@AGENT] PROMPT.
func runCall(args []string, o IO, decide bool) int {
	var f askFlags
	fs := askFlagSet(&f, decide)
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			s, _ := helpTopic("")
			fmt.Fprint(o.Stdout, s)
			return ExitOK
		}
		fmt.Fprintln(o.Stderr, "askx:", err, "(askx help)")
		return ExitUsage
	}

	h := home(o.Env)
	co := callOpts{
		home: h, env: o.Env, workdir: f.workdir, profile: f.profile, model: f.model,
		tools: f.tools, approve: f.approve, session: f.session, schema: f.schema, out: f.out,
		system: f.system, ask: f.ask.items, rounds: f.rounds, files: append([]string(nil), f.files...), media: o.media,
		stdin: o.Stdin, stdinPiped: o.StdinPiped, stderr: o.Stderr,
		decide: decide, pick: f.pick.items, rank: f.rank.items, filter: f.filter,
	}
	co.viaSec = func(keys []secKey) (int, bool) { return throughSec(o, keys) }
	if f.stream {
		co.onEvent = func(ev StreamEvent) { emitStreamEvent(o.Stdout, ev) }
	}
	if o.Terminal && o.Stdin != nil {
		co.approver, co.approverBy = terminalApprover(o.Stdin, o.Stderr), byTerminal
	}

	// the early failures answer in the same form as a finished call
	early := func(code int, format string, a ...any) int {
		typ := DoesText
		if decide {
			typ = DoesDecision
		}
		res := &Result{Type: typ, Agent: co.agent, Profile: co.profile, Session: co.session, ExitCode: code,
			Status: statusFor(code), Error: fmt.Sprintf(format, a...), RunID: newID(), CallID: newID()}
		res.normalize()
		if f.stream {
			c := code
			emitStreamEvent(o.Stdout, StreamEvent{Type: "error", Error: res.Error, ExitCode: &c, Result: res})
			return code
		}
		return render(o, res, f.json)
	}

	// the first word names an agent when it starts with @; a word that is not a name is an
	// error, not a prompt, so a typo does not spend a call on the default model
	if len(pos) > 0 && len(pos[0]) > 1 && pos[0][0] == '@' && !strings.ContainsAny(pos[0], " \t\r\n") {
		m := agentRef.FindStringSubmatch(pos[0])
		if m == nil {
			return early(ExitUsage, "%q is not an agent name: use lower case letters, digits, - and _", pos[0])
		}
		co.agent, pos = m[1], pos[1:]
	}
	co.prompt = promptWords(pos)
	if f.system != "" && co.agent != "" {
		return early(ExitUsage, "--system replaces the system prompt; an agent has its own, so the two cannot be combined")
	}
	if f.budget != "" {
		tok, usd, berr := parseBudgetFlag(f.budget)
		if berr != nil {
			return early(ExitUsage, "%v", berr)
		}
		co.budgetTokens, co.budgetUSD = tok, usd
	}
	cfg, err := loadConfig(h)
	if err != nil {
		return early(ExitConfig, "%v", err)
	}
	co.stdin = callStdin(o, &co)
	c := &Client{base: co, cfg: cfg}
	ctx, stop := callContext()
	defer stop()
	res := c.ask(ctx, &co)
	if res.handedOver { // the askx that sec started has answered
		return res.ExitCode
	}
	if f.stream {
		return res.ExitCode
	}
	return render(o, res, f.json)
}

// render prints a finished call: the answer, or with --json the whole object. It returns the
// exit code.
func render(o IO, res *Result, asJSON bool) int {
	if asJSON || res.ExitCode == ExitPending {
		// a call that is waiting for approval always prints its object: the request is the answer
		b, _ := json.Marshal(res)
		fmt.Fprintln(o.Stdout, string(b))
		if res.ExitCode == ExitPending && res.Pending != nil {
			fmt.Fprintf(o.Stderr, "askx: waiting for approval of request %s: askx session approve %s %s, or askx session decline %s %s [REASON]\n",
				res.Pending.ID, res.Session, res.Pending.ID, res.Session, res.Pending.ID)
		}
		return res.ExitCode
	}
	if res.ExitCode == ExitOK || res.ExitCode == ExitNo || res.ExitCode == ExitUnsure { // a no and an unsure are answers
		if res.Answer != "" {
			fmt.Fprintln(o.Stdout, res.Answer)
		}
		return res.ExitCode
	}
	if res.Error != "" {
		fmt.Fprintln(o.Stderr, "askx:", res.Error)
	}
	return res.ExitCode
}

// callContext is what stops a call from the command line: an interrupt or a terminate signal
// cancels it, so the call ends as an error (exit 1) and still writes its audit record. The
// signals go back to their default once one has arrived, so a second one ends the process.
var callContext = func() (context.Context, context.CancelFunc) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	go func() {
		<-ctx.Done()
		stop()
	}()
	return ctx, stop
}
