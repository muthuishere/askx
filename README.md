# Askx

[![Release](https://img.shields.io/github/v/release/muthuishere/askx)](https://github.com/muthuishere/askx/releases/latest)
[![Go Reference](https://pkg.go.dev/badge/github.com/muthuishere/askx.svg)](https://pkg.go.dev/github.com/muthuishere/askx)
[![Docs](https://img.shields.io/badge/docs-GitHub%20Pages-38bdf8)](https://muthuishere.github.io/askx/)

Askx by Muthuishere is open source (MIT).

**One command for the AI models you already have.** Ask for text, an image, a video, or a yes or no. Call it from your terminal, a script or your coding agent.

Create an agent once and call it from Claude Code, Codex, OpenCode or a script. One call in, one result out, with a budget, a policy and an audit record. The same call works from a terminal, cron, CI, another agent's shell, a server and a Go program.

```sh
askx "summarize this" -f notes.md                       # a direct call, to the default text profile
askx "draw the auth flow" -o flow.png                   # the type of the output file picks the capability
askx -p local "..."                                     # a profile of your choice
askx @reviewer "check this diff"                        # an agent
askx "Postgres or SQLite here?" --ask claude,codex --rounds 2   # they debate, and one model settles it
askx decide "does this log show a failure?" -f ci.log   # yes, no or unsure, as the exit code
```

**Good to know:** Askx runs no model itself, so your provider or plan may charge for a call. It is not a sandbox. When a call goes to another agent's CLI, Askx sees the prompt and the answer, not the tools that CLI uses on its own. [All limitations](https://muthuishere.github.io/askx/limitations/).

Built on [ToolNexus](https://github.com/muthuishere/toolnexus) v0.32.0. One static `CGO_ENABLED=0` binary for macOS and Linux; Windows builds are cross-compiled; the installer and basic commands have been run there, the tests have not.

Docs site: **https://muthuishere.github.io/askx/**

---

## Install

**npm (macOS, Linux, Windows):**
```sh
npm install -g @muthuishere/askx
```
The first run downloads the binary and checks it; there is no install script.

**macOS & Linux (one-liner, no Go required):**
```sh
curl -fsSL https://raw.githubusercontent.com/muthuishere/askx/main/install.sh | sh
```

**Windows (CMD, no Go or PowerShell required):**
```cmd
curl -fsSL https://raw.githubusercontent.com/muthuishere/askx/main/install.cmd -o install.cmd && install.cmd
```

**Go:**
```sh
go install github.com/muthuishere/askx/cmd/askx@latest
```

This page describes `main`, which replaced the earlier command surface on 2026-12-19. A release made before then has other commands (`askx help` in your binary shows which), and `go install github.com/muthuishere/askx/cmd/askx@main` builds the code this page describes. A `go install` build reports a development string in `askx version`.
Prebuilt binaries for macOS (`arm64`/`amd64`), Linux (`amd64`/`arm64`) and Windows (`amd64`) with `checksums.txt` are on the [Releases page](https://github.com/muthuishere/askx/releases/latest).

Then:
```sh
askx init     # finds local servers, agent CLIs and keys, tries each, and adds what answers
askx doctor   # checks every profile; --live also makes one small call with each
```

## Three nouns

- **profile**: where a call goes: one provider, one key, one model and one type.
- **agent**: what does the work: one markdown file.
- **budget**: how much a run may spend, in tokens or USD.

Profiles live in `askx.yaml` in `$ASKX_HOME` (default `~/.config/askx`, mode 0600). A key is never stored: a profile names the environment variable that holds it, and a key that is not set is looked for in `sec`, when you have it.

```yaml
defaults: {text: claude}
profiles:
  claude: {does: text, provider: anthropic, model: MODEL_ID, key_env: ANTHROPIC_API_KEY}
  local:  {does: text, provider: openai, url: http://127.0.0.1:11434/v1, model: qwen3:4b}
  codex:  {does: text, provider: codex-cli}
```

A text profile can be an HTTP API (`openai`, `anthropic`, `devin`), an agent CLI that runs once per call (`claude-cli`, `codex-cli`, `gemini-cli`, `copilot-cli`, `devin-cli`, `opencode-cli`, `freehand-cli`, `cli`) or an ACP agent (`devin-acp`, `opencode-acp`, `freehand-acp`, `claude-acp`, `copilot-acp`, `grok-acp`, `acp`). `askx profile add`, `show`, `test`, `models` and `remove` manage them; `askx help profiles` has the fields.

## Calls

```sh
askx "summarize in 3 bullets" -f notes.md                # the answer, nothing else
askx --json "summarize in 3 bullets" -f notes.md         # one object: answer, data, usage, usd, tool calls, exit code
cat log.txt | askx "what failed?"                        # piped text is input
askx "write a README for this package" -f main.go -o README.md
askx --schema '{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}' "is the build green?" -f build.log
askx --stream "explain this diff" -f diff.patch          # NDJSON events
askx --session review "start the review"                 # a stored conversation
```

`-f` takes text, images and PDFs, and may be repeated. `--tools standard|none|freehand|code` picks the tools the model gets (`none` is a plain completion). A `provider: cli` profile can also say `tools: own`: the program then uses its own tools, such as its web search, outside Askx's policy.

**An agent** is one markdown file in `$ASKX_HOME/agents/` or, in a project, `.askx/agents/`:

```markdown
---
does: text
description: Review a diff for bugs
profile: claude
schema: {type: object, required: [ok], properties: {ok: {type: boolean}}}
budget: {tokens: 50k}
---
You review diffs. Report only real defects.
```

```sh
askx @reviewer -f change.patch --json
```

An agent with a schema is a typed function: the same shape in `data` every time. A project agent can only name a profile that is already in `askx.yaml`, so a repository cannot bring its own provider, key, hook or policy. `askx init` also gives your agents to Claude Code, Codex and OpenCode, as definitions that run `askx @NAME`.

Five agents come ready-made and need only their name: `askx agent add review`, `debug`, `plan`, `council` or `askx-ops`.

**A council** is several models or agents that answer the same question, take turns replying to each other, and have one model settle it:

```sh
askx "Postgres or SQLite for a 20-user tool?" --ask claude,codex,@reviewer --rounds 2
```

In your coding agent, say it: "ask Claude and Codex to debate this design". In an agent file it is `ask: [claude, codex]` and `rounds: 2`, so a council is an agent that you can call, export, serve over MCP or put in another council: [Ask several models](https://muthuishere.github.io/askx/council/).

**A decision** is a yes, no or unsure, given as the exit code (0, 8, 9), or one of a list:

```sh
askx decide "does this log show a failure?" -f ci.log
askx decide "does the caller want to cancel?" -f call.wav
askx decide "which fix is safest?" --pick a.patch,b.patch
askx decide "order by urgency" --rank bug1,bug2,bug3
cat items.txt | askx decide "is this about billing?" --filter
```

With a `gemini` decision profile (Gemini Decision 2) `-f` takes images, audio, video, PDFs and URLs; with `typesafe`, PNG and JPEG. A file the profile cannot take is refused, and nothing is sent: [Decide about media](https://muthuishere.github.io/askx/decide-media/).

**Images and video** come from `-o`: the extension (`.png`, `.mp4`, ...) picks an image or a video profile.

```sh
askx "a red fox, flat vector" -o fox.png
askx "a fox runs through snow" -o run.mp4
```

**One model calling another** goes through the shell: a run with tools is given the Askx skill, so a model can run `askx @reviewer "check this diff"` itself. The child joins the run it was started from, so one budget and one policy hold the whole tree, and a child may only tighten them (`askx help composition`).

## Budget

```sh
askx --budget 200k "..."        # tokens
askx --budget '$0.50' "..."     # USD
```

The default is 1m tokens per run, covering every call nested under it. An agent or a profile may lower the budget and never raise it. A limit stops the run with exit 4 and keeps the usage so far. A backend that reports no usage (agent CLIs, ACP) is estimated, and the result says so. USD needs prices, and Askx ships none: set `price` on a profile, `default_price`, or a `price_hook`; a call that nothing prices cannot run under a USD limit. `askx config price` shows where each rate came from.

## Safety defaults

These are the defaults:

- `approve: deny`: a tool call that needs a secure operation (a file call outside the workdir, a read as much as a write, or a paid generation) ends the run with exit 6. `--approve ask` asks first; `bypass` allows.
- Destructive commands (`rm -rf` on `/` or `~`, `sudo`, `curl | sh`, `mkfs`, a fork bomb, ...) are refused before they run, in every mode.
- Writes stay inside the workdir, symlinks resolved.
- Every call writes one JSONL record to `$ASKX_HOME/audit/`. Prompt and answer are recorded only with `audit.content: true`. `askx audit` shows the last run as a tree, with what each call spent.
- A key is never printed or stored, and secrets in recorded commands are redacted.
- `askx serve` listens on a loopback address and needs a bearer token. Only the chat page opens without one, and only at `localhost` on the same computer.

**This is not a sandbox.** The deny list catches obvious accidents, and `bash` can still change anything the user can. Use `--tools none` or a container for untrusted work. An ACP agent runs its own session in bypass, and the audit record says `bypass (acp)`.

## Server

```sh
ASKX_SERVE_TOKEN=$(openssl rand -hex 24) askx serve    # 127.0.0.1:7711, until SIGINT or SIGTERM
```

`POST /v1/ask`, `POST /v1/decide`, `GET /v1/agents`, and `POST /mcp` with one tool per agent (`askx_<agent>`). A request is the same call as the command line makes, under the same policy, and may only lower what the call would have had. A session of an ACP agent keeps one process warm between calls. The address is plain HTTP: put TLS in front of anything that is not loopback.

### Chat page

```sh
askx config set chat.enabled true    # once: the page is off by default
askx serve --chat                    # then open http://localhost:7711/chat/
```

On the same computer, `localhost` and `127.0.0.1` need no sign-in. Any other address does, this computer's own IP included. To open the page from another device:

```sh
export ASKX_SERVE_TOKEN=$(openssl rand -hex 24)    # the token to sign in with
askx serve --chat --addr 0.0.0.0:7711              # prints the address to open; plain HTTP, so only on a network you trust
```

New in 0.7.3. Talk to your agents and profiles from a browser: streamed answers and steps, files and pictures you attach, a Rewrite button that has your default agent word a prompt better before you send it, the files a run made, keyboard shortcuts, conversations you can reopen or delete, a settings page where you make an agent and choose the default one, stop, and approve or decline when `approve: ask` is set. A run goes on when the page is closed. It works in the folder the server was started in and is off without the setting and `--chat`. See [the spec](docs/SPEC.md).

**Scheduled agents** (also new). `askx-ops` looks after your computer: what uses memory, what is slow. Give it, or any agent of your own, a `when`, and it starts while the chat server runs:

```yaml
# in ~/.config/askx/agents/NAME.md, or on the page under Scheduled agents
when: [memory below 10GB, weekdays 09:00]
steps:                                   # optional: one after another, in one conversation
  - Check the disk and list what takes the most space.
  - Remove Docker images older than two days.
```

```sh
askx config set chat.events true    # off by default
```

Each start opens a conversation. If a step fails, or you decline what it asks for, the later steps are not run. The page shows the last runs, and you can run or pause an agent there. When it could not finish, or offers something to do, and the page is not in front, a notification opens that conversation. `askx-ops` ends with buttons for what it suggests, such as closing an idle agent. Each button shows its command and runs only that, once. Everything else it wants to change is asked about first. A command that only shows something, such as `df -h`, needs no answer. Other events are `startup`, `every 2h`, `cron`, `battery below 20%`, `network offline`, `screen unlocked`, `idle 10m` and `wake`. The machine events and the card come from [aos](https://github.com/muthuishere/aos).

When an answer is ready and the page is not in front of you, a notification on the computer Askx runs on says so. When an agent needs your approval, a small card asks on macOS and Windows: **Chat** opens the conversation, **Block** declines, **Allow once** runs exactly the command on the card, once. Allow is missing when the card cannot show the command exactly as it is. If you press nothing, nothing runs and the question waits on the page. On Linux it is a notification.


The markdown renderer of the page is copied from [Klark](https://github.com/muthuishere/klark) under Apache-2.0; its licence is in [internal/askx/chatmd/LICENSE](internal/askx/chatmd/LICENSE). The logos on the page belong to their owners and do not mean endorsement; their sources are in [internal/askx/chat_logos.md](internal/askx/chat_logos.md).

## Go library

```sh
go get github.com/muthuishere/askx@latest
```

```go
import "github.com/muthuishere/askx"

c, err := askx.New(askx.Budget(200_000)) // reads the same askx.yaml as the command
if err != nil {
    log.Fatal(err)
}
res, err := c.Ask(ctx, "Summarize README.md",
    askx.File("README.md"),
    askx.Schema(`{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"]}`))
if errors.Is(err, askx.ErrDenied) {
    // policy refused a tool call
}
fmt.Println(res.Answer, res.Data, res.Usage.Total)

d, err := c.Decide(ctx, "does this log show a failure?", askx.File("ci.log"))
// d.ExitCode is askx.ExitOK (yes), askx.ExitNo or askx.ExitUnsure; a no is an answer, not an error
```

A call returns its `Result` whether or not it succeeded, and the error wraps the sentinel of the exit code. Examples: [examples/library](examples/library/main.go), [examples/decide](examples/decide/main.go), [examples/vision](examples/vision/main.go), [examples/codemode](examples/codemode/README.md).

## Exit codes

| code | meaning |
|---|---|
| 0 | ok (for `decide`, yes) |
| 1 | model, endpoint or tool failure |
| 2 | bad flags or no input |
| 3 | config or profile problem |
| 4 | a limit stopped the run |
| 5 | reading input or writing output failed |
| 6 | policy denied a tool call |
| 7 | needs approval |
| 8 | `decide`: no |
| 9 | `decide`: unsure |

## What was tested

Checked on 2026-12-19 on Linux: `task check` and `go test -race ./...` pass. Every test runs against scripted mock servers (the OpenAI and Anthropic wires, an ACP agent, a CLI, the ToolNexus classifier, a media client), and the tests are named after the section of [docs/SPEC.md](docs/SPEC.md) they check (`TestS<section>_<Area>_<Claim>`). No test calls a hosted provider, uses a real key or starts an installed agent CLI. The one test that uses the network, for the Devin provider, runs only with `ASKX_DEVIN_LIVE=1` and was not run. Windows is cross-compiled by `task check`; the tests do not run there.

## Limitations

- Not a sandbox (above).
- A one-shot CLI profile cannot stream (exit 3). Images and PDFs cannot be sent with `--stream` (exit 2).
- An external CLI's own tool turns are not seen by Askx, so its token estimate can undercount, and its own tools are not under Askx's policy.
- `--tools code` needs node 18 or later, or bun 1.3.14 or later; without one the call is exit 3.
- `askx serve` does not serve image or video agents.
- The Devin provider speaks to an API that is not documented; see [docs/DEVIN.md](docs/DEVIN.md).
- No performance, benchmark or uniqueness claims are made.

## Development

- Local gate: `task check` (`gofmt`, `go vet`, the `SKILL.md` copies in sync, `GOOS=windows` and `GOOS=linux` cross-compiles, tests).
- Release build, without publishing: `task release:snapshot`.
- The specification the code follows: [docs/SPEC.md](docs/SPEC.md). Provider notes: [docs/DEVIN.md](docs/DEVIN.md), [docs/FREEHAND.md](docs/FREEHAND.md).
- Agent skill: [skills/askx/SKILL.md](skills/askx/SKILL.md). The install scripts and `askx init` put it into the coding agents they find (`ASKX_NO_HOSTS=1` stops them), and `askx agent add` keeps them up to date. It teaches them to call an Askx agent, create one, and add, list and edit profiles.

## Documentation

https://muthuishere.github.io/askx/ :
[Quick start](https://muthuishere.github.io/askx/quickstart/) ·
[Profiles](https://muthuishere.github.io/askx/profiles/) ·
[Similar tools](https://muthuishere.github.io/askx/compare/) ·
[Other agents](https://muthuishere.github.io/askx/compare-agents/) ·
[Agents](https://muthuishere.github.io/askx/agents/) ·
[Decide](https://muthuishere.github.io/askx/decide/) ·
[Decide about images, audio, video and PDFs](https://muthuishere.github.io/askx/decide-media/) ·
[Structured output](https://muthuishere.github.io/askx/structured-output/) ·
[Attachments](https://muthuishere.github.io/askx/attachments/) ·
[Make an image](https://muthuishere.github.io/askx/image/) ·
[Make a video](https://muthuishere.github.io/askx/video/) ·
[Sessions](https://muthuishere.github.io/askx/sessions/) ·
[Tools](https://muthuishere.github.io/askx/tools/) ·
[Policy and approval](https://muthuishere.github.io/askx/policy/) ·
[Budget](https://muthuishere.github.io/askx/budget/) ·
[Audit](https://muthuishere.github.io/askx/audit/) ·
[Composition](https://muthuishere.github.io/askx/composition/) ·
[Output and streaming](https://muthuishere.github.io/askx/output/) ·
[Automation](https://muthuishere.github.io/askx/automation/) ·
[Server](https://muthuishere.github.io/askx/serve/) ·
[Go library](https://muthuishere.github.io/askx/library/) ·
[CLI and exit codes](https://muthuishere.github.io/askx/reference/) ·
[Limitations](https://muthuishere.github.io/askx/limitations/)

License: MIT.
