---
title: Go library
description: Call Askx from Go with New, Ask and Decide; one client holds the config, budget and policy, and each call returns the object the command prints.
---

The library is the command as a Go package. `askx.New` reads the same `askx.yaml`, and `Ask` and `Decide` make the same call as `askx` and `askx decide`, under the same budget, policy and audit. A call returns the object that `--json` prints, as a Go struct.

```bash
go get github.com/muthuishere/askx
```

The module's `go.mod` asks for Go 1.27.4. The snippets on this page were compiled against the package on 2026-12-19.

## A first call

```go
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/muthuishere/askx"
)

func main() {
	c, err := askx.New(askx.Budget(200_000))
	if err != nil {
		log.Fatal(err) // askx.yaml could not be used: errors.Is(err, askx.ErrConfig)
	}
	res, err := c.Ask(context.Background(), "summarize this", askx.File("notes.md"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(res.Answer)
}
```

Run against a local test server that returns a fixed reply, it printed `The notes list three tasks: write the spec, build the command and publish the docs.`; that text is an example.

## The client

| Call | Same as |
|---|---|
| `askx.New(opts ...Option) (*Client, error)` | reads `askx.yaml`. A config that cannot be used is an error that wraps `ErrConfig` |
| `c.Ask(ctx, prompt, opts ...Option) (*Result, error)` | `askx [flags] PROMPT` |
| `c.Decide(ctx, prompt, opts ...Option) (*Result, error)` | `askx decide [flags] PROMPT` |
| `c.Approve(ctx, session, requestID, opts ...Option) (*Result, error)` | `askx session approve SESSION REQUEST_ID` |
| `c.Show(session, requestID) (*PendingRequest, string, error)` | `askx session approve SESSION REQUEST_ID --show`: the whole request, and the code for `Seen` |
| `c.Decline(ctx, session, requestID, reason, opts ...Option) (*Result, error)` | `askx session decline SESSION REQUEST_ID [REASON]` |
| `askx.DefaultHome(env func(string) string) string` | the Askx home: `$ASKX_HOME`, `$XDG_CONFIG_HOME/askx` or `~/.config/askx`. Pass `nil` to read the process environment |

- An option given to `New` applies to every call the client makes. The same option given to a call wins.
- A `Client` is safe for concurrent use.
- The library has no functions for the config, profiles, agents, the audit log or the server. Those are the commands `askx config`, `askx profile`, `askx agent`, `askx audit` and `askx serve`.

## Options

| Option | Sets |
|---|---|
| `Home(dir)` | the Askx home directory |
| `Workdir(dir)` | the directory the tools work in and write inside |
| `Agent(name)` | calls an agent, as `@AGENT` |
| `Profile(name)` | the profile, as `-p` |
| `ModelID(id)` | the model, overriding the profile's, as `--model` |
| `Tools(mode)` | `standard`, `none`, `freehand`, `code`, or `own` for a `cli` profile |
| `Budget(tokens)` | a token limit, an `int64` |
| `BudgetUSD(usd)` | a USD limit, a `float64`. It needs prices: `Price`, a price hook or a profile's `price` |
| `Approve(mode)` | `deny`, `ask` or `bypass` |
| `OnApproval(fn)` | answers each approval request as it is raised |
| `Session(id)` | continues or starts a stored conversation |
| `Schema(spec)` | validates the answer against a JSON Schema, a file path or inline JSON. The parsed answer is `Result.Data` |
| `File(path)` | attaches a text file, an image or a PDF |
| `Attach(src)` | attaches an image or a PDF named by a path, an `http(s)` URL, a `data:` URI, `-` or `b64:FILE` |
| `Media(m)` | attaches an image or a PDF held in memory: `askx.MemMedia{Name, Data, MIME}` |
| `Out(path)` | writes the answer, or the image or video made, to a file |
| `System(text)` | replaces the system prompt. An error with `Agent` |
| `OnEvent(fn)` | receives the events of `--stream` while the call runs |
| `Price(fn)` | prices a model in place of the price hook |
| `Council(rounds, members...)` | profiles and `@agents` that answer first, and how often ([Ask several models](/askx/council/)) |
| `Pick(options...)`, `Rank(items...)`, `Filter()` | what `Decide` does: choose one, put in order, keep the ones that pass |

- `ModelID` is the option. `Model` is the type that the function given to `Price` receives, with the fields `Provider`, `Model`, `Does`, `Profile` and `URL`.
- `File` reads a text file into the prompt, or attaches an image or a PDF. `Attach` takes the other ways to name an image or a PDF. `Media` takes bytes: `MIME` is sniffed from `Data` when it is empty. See [Attachments](/askx/attachments/).
- A relative path given to `File` or `Out` is resolved against the process's working directory, as `-f` and `-o` are. A caller that sets `Workdir` passes absolute paths.
- `Pick`, `Rank` and `Filter` belong to `Decide`. `Ask` with one of them is `ErrUsage`, and so is `Decide` with `Session`, `Schema` or `System`. `Attach` and `Media` give `Decide` [an image, audio, a video or a PDF](/askx/decide-media/#from-go), when its profile can take one.
- An image or video call, from an `Agent` or `Profile` that does image or video or an `Out` with a picture's extension, needs `Out`. `Session`, `Schema`, `System`, `Attach` and `Media` are `ErrUsage` for it. See [Images and video](/askx/media/).
- `Budget` limits each call, as `--budget` limits each run. A client that makes two calls under `Budget(200)` has two runs, each with 200 tokens, not one run with 200. A running total across calls is the caller's to keep from `Result.Usage.Total`.

## The result and the errors

`Ask` and `Decide` always return a `*Result`, whether or not the call worked. It has the fields of the [object `--json` prints](/askx/output/#fields), with Go names: `Status`, `Answer`, `Data`, `Files`, `Type`, `Agent`, `Profile`, `Model`, `Session`, `RunID`, `CallID`, `Turns`, `DurationMs`, `Usage` (`In`, `Out`, `Cached`, `Total`, `Estimated`), `USD`, `USDSource`, `ToolCalls` (`Name`, `OK`, `Decision`, `Reason`, `Path`, `Command`, `Error`), `Pending` (a `*PendingRequest` with `ID`, `Kind`, `Prompt` and `Data`), `ExitCode` and `Error`.

The error wraps the sentinel of the exit code, so `errors.Is` tells the cases apart:

| Exit | Constant | Error |
|---|---|---|
| 0 | `ExitOK` | `nil` |
| 1 | `ExitError` | no sentinel: the error carries the reason |
| 2 | `ExitUsage` | `ErrUsage` |
| 3 | `ExitConfig` | `ErrConfig` |
| 4 | `ExitIncomplete` | `ErrIncomplete` |
| 5 | `ExitIO` | `ErrIO` |
| 6 | `ExitDenied` | `ErrDenied` |
| 7 | `ExitPending` | `ErrPending` |
| 8 | `ExitNo` | `nil`: a `Decide` that answers no is an answer |
| 9 | `ExitUnsure` | `nil`: a `Decide` that answers unsure is an answer |

```go
func review(ctx context.Context, c *askx.Client) {
	res, err := c.Ask(ctx, "summarize this", askx.File("notes.md"))
	switch {
	case errors.Is(err, askx.ErrIncomplete):
		log.Printf("a limit stopped the run: %v (%d tokens used)", err, res.Usage.Total)
	case errors.Is(err, askx.ErrDenied):
		log.Printf("policy denied a tool call: %v", err)
	case errors.Is(err, askx.ErrPending):
		log.Printf("waiting for approval of request %s", res.Pending.ID)
	case err != nil:
		log.Fatal(err)
	}
	fmt.Println(res.ExitCode, res.Status)
}
```

## Decide

`Decide` returns the answer in `Result` and `nil` for a yes, a no and an unsure. `Result.ExitCode` says which:

```go
func gate(ctx context.Context, c *askx.Client) {
	res, err := c.Decide(ctx, "does this log show a failure?", askx.File("ci.log"))
	if err != nil {
		log.Fatal(err) // the call failed; a no or an unsure is not an error
	}
	switch res.ExitCode {
	case askx.ExitOK:
		fmt.Println("yes")
	case askx.ExitNo:
		fmt.Println("no")
	case askx.ExitUnsure:
		fmt.Println("unsure")
	}
}
```

`Pick`, `Rank` and `Filter` choose the form of the question. `Result.Answer` is what `askx decide` prints, and `Result.Data` is the object described under [`data` for `askx decide`](/askx/output/#data-for-askx-decide):

```go
func forms(ctx context.Context, c *askx.Client) {
	pick, err := c.Decide(ctx, "which fix is safest?", askx.Pick("a.patch", "b.patch"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(pick.Answer, pick.ExitCode) // an option, or unsure with exit 9

	rank, err := c.Decide(ctx, "order by urgency", askx.Rank("bug1", "bug2", "bug3"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(rank.Answer) // the items, best fit first, one per line

	keep, err := c.Decide(ctx, "is this about billing?", askx.File("items.txt"), askx.Filter())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(keep.Answer) // the items that are yes, one per line
	if m, ok := keep.Data.(map[string]any); ok {
		fmt.Println(m["kept"])
	}
}
```

A name given to `Pick` or `Rank` that is a file in the working directory stands for what is in the file. With `Filter`, the items are the lines of the files given with `File`. See [Decide](/askx/decide/).

## Approvals

Under `Approve("ask")` a call that needs approval is put to someone, stopped, or denied:

- With `OnApproval`, the function answers each request as it is raised, one at a time, with the arguments scrubbed. It returns whether to run the call and a reason. The reason goes in the audit record; the model is not told it. A call that has an `OnApproval` never stops for approval.
- With a `Session` and the standard tools, the run stops: the call returns the `Result` with `Pending` set and `ErrPending`, and `Approve` or `Decline` carries it on.
- With neither, the call is denied: `ErrDenied`.

```go
func inline() (*askx.Client, error) {
	return askx.New(
		askx.Approve("ask"),
		askx.OnApproval(func(p askx.PendingRequest) (bool, string) {
			fmt.Fprintf(os.Stderr, "asked: %s (tool %v)\n", p.Prompt, p.Data["tool"])
			return false, "this program approves nothing"
		}),
	)
}
```

To stop and resume instead:

```go
func stopAndResume(ctx context.Context, c *askx.Client) {
	res, err := c.Ask(ctx, "deploy the staging branch", askx.Session("build"), askx.Approve("ask"))
	if !errors.Is(err, askx.ErrPending) {
		return
	}
	req := res.Pending
	if ok, why := askPerson(req); ok {
		res, err = c.Approve(ctx, "build", req.ID)
	} else {
		res, err = c.Decline(ctx, "build", req.ID, why)
	}
	fmt.Println(res.Status, err)
}

func askPerson(p *askx.PendingRequest) (bool, string) { return false, "not now" }
```

When `PendingRequest.Partial` is true, a part of the arguments was hidden or cut. `Approve` then returns `ErrDenied` unless you pass `askx.Seen(code)`, with the code that `c.Show` gave with the whole request. An `OnApproval` function gets the scrubbed copy too: check `Partial` before it says yes.

`Approve` and `Decline` take the options of `Ask`, because the continued run may stream or need another approval; its `Result` says so. The same request can be answered from a shell with `askx session approve` and `askx session decline`. See [Policy and approval](/askx/policy/).

## Events

`OnEvent` receives the events that `--stream` prints, ending with a `done` or `error` event that carries the `Result`:

```go
func stream(ctx context.Context, c *askx.Client) {
	res, err := c.Ask(ctx, "summarize this", askx.File("notes.md"), askx.OnEvent(func(ev askx.StreamEvent) {
		switch ev.Type {
		case "text":
			fmt.Print(ev.Delta)
		case "tool_call":
			fmt.Fprintf(os.Stderr, "\n[%s %v]\n", ev.Name, ev.Args)
		case "done", "error":
			fmt.Fprintf(os.Stderr, "\n%s: exit %d\n", ev.Type, ev.Result.ExitCode)
		}
	}))
	fmt.Println(res.Status, err)
}
```

The event types and their fields are on [Output and streaming](/askx/output/#--stream). `OnEvent` is called for one event at a time, in order, but not always from the goroutine that called `Ask`. It and `OnApproval` can run at the same time on different goroutines, so state they share needs a lock.

## Prices

`Price` gives the rates of a model in place of the price hook. It returns `false` for a model it cannot price, and the call falls through to the profile's price. `Rates` are in USD per million tokens, or `Unit` per image or per second of video. A `Cached` of 0 means the `In` rate, and zero rates are not a price.

```go
func priced() (*askx.Client, error) {
	return askx.New(
		askx.BudgetUSD(0.50),
		askx.Price(func(m askx.Model) (askx.Rates, bool) {
			if m.Provider == "anthropic" {
				return askx.Rates{In: 3, Out: 15, Cached: 0.3}, true // USD per 1M tokens: put your own numbers here
			}
			return askx.Rates{}, false // not priced here: the profile's price is used
		}),
	)
}
```

Askx ships no prices, so the numbers are yours. See [Budget and cost](/askx/budget/).

## Images and files

```go
func media(ctx context.Context, c *askx.Client) {
	png, err := os.ReadFile("shot.png")
	if err != nil {
		log.Fatal(err)
	}
	res, err := c.Ask(ctx, "What text is in this image?", askx.Media(askx.MemMedia{Name: "shot.png", Data: png}))
	fmt.Println(res.Answer, err)

	res, err = c.Ask(ctx, "Describe this screenshot.", askx.Attach("https://example.com/shot.png"))
	fmt.Println(res.Answer, err)

	res, err = c.Ask(ctx, "a red fox, flat vector", askx.Out("fox.png"))
	fmt.Println(res.Type, res.Files, err)
}
```

The last call makes an image, because `Out` has a picture's extension; `Result.Files` holds the path it wrote. That needs an image profile in `askx.yaml`.

## A call inside a run

A program that a run starts through a tool's shell is a call inside that run. It finds the run's variables in its environment ([Composition](/askx/composition/)), and `askx.New` reads them: its calls share the run's ID, count against the run's budget, sit one level deeper and show up under the call that started them.

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/muthuishere/askx"
)

func main() {
	c, err := askx.New()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(askx.ExitConfig)
	}
	res, err := c.Ask(context.Background(), "check this diff for bugs",
		askx.Agent("reviewer"), askx.File("change.patch"))
	switch {
	case errors.Is(err, askx.ErrIncomplete):
		fmt.Fprintln(os.Stderr, "the run's budget is spent:", err)
		os.Exit(askx.ExitIncomplete)
	case err != nil:
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(res.Answer)
}
```

Built as `./review`, run on its own it is a run at the top. Here the call that started it was an `askx` call whose model ran `./review` with its `bash` tool (the local test server was told to), and `askx audit` shows both calls in one run:

```text
run a4f696f24f50abce  2 calls  414 tokens  usd -
506ee54776046ec0  local  text  ok(0)  58ms  276 tokens  usd -
|  tool bash  allow  ./review
\- bf66772b6df29eb6  @reviewer (local)  text  ok(0)  1ms  138 tokens  usd -
```

Inside a run, `Budget` and `BudgetUSD` may only lower what the run has, and `Approve` may only tighten it. An option that would raise or loosen is `ErrConfig`: with a run budget of 1m tokens, `Budget(5_000_000)` failed with `--budget 5m would raise the budget of the run this call belongs to, which is 1m tokens: a child may only lower it`. A call at the depth limit is `ErrIncomplete`. See [Budget and cost](/askx/budget/).

## Sessions

The session functions are the same code as `askx session ...`. Each takes the Askx home first, from `askx.DefaultHome(nil)` or your own. Without `yes`, `SessionRewind` and `SessionDrop` only preview:

```go
func history() {
	home := askx.DefaultHome(nil)
	msgs, revision, err := askx.SessionMessages(home, "build")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(msgs), revision)
	preview, err := askx.SessionRewind(home, "build", "2", false) // a preview: nothing is written
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(preview.DryRun, preview.Removed)
	applied, err := askx.SessionRewind(home, "build", "2", true) // writes a backup first
	fmt.Println(applied.Backup, err)
	branch, err := askx.SessionBranch(home, "build", "build-alt", "1")
	fmt.Println(branch.Action, err)
}
```

| Function | Does |
|---|---|
| `SessionMessages(home, id)` | the messages with stable IDs, and the edit revision |
| `SessionRewind(home, id, turn, yes)` | keeps turns 1 to `turn` (a number or a message ID) |
| `SessionDrop(home, id, turns, yes)` | removes whole turns |
| `SessionBranch(home, id, newID, upTo)` | copies a session, or its first turns, to a new ID |
| `SessionBackups(home, id)`, `SessionRestore(home, id, backup)` | lists backups, and puts one back (the newest by default) |

The edits return a `*HistEdit`, with a `Notice`: they change the conversation only. Files, shell commands and other effects of the removed turns are not undone. See [Sessions](/askx/sessions/).

## Examples in the repository

[`examples/library`](https://github.com/muthuishere/askx/tree/main/examples/library), [`examples/decide`](https://github.com/muthuishere/askx/tree/main/examples/decide) and [`examples/vision`](https://github.com/muthuishere/askx/tree/main/examples/vision).

Checked on 2026-12-19: `go test ./...` passed, including `TestS16_13_Library_*` (in `askx_test.go`, at the root of the repository) against scripted local endpoints, with no hosted provider. The nested call above was run through the Askx binary against a local test server.
