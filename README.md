# askx

[![Release](https://img.shields.io/github/v/release/muthuishere/askx)](https://github.com/muthuishere/askx/releases/latest)
[![Go Reference](https://pkg.go.dev/badge/github.com/muthuishere/askx.svg)](https://pkg.go.dev/github.com/muthuishere/askx)
[![Docs](https://img.shields.io/badge/docs-GitHub%20Pages-38bdf8)](https://muthuishere.github.io/askx/)

AskX by Muthuishere is open source (MIT).

**A headless coding-agent CLI and Go library where you choose the model and the harness.** One `profiles.yaml` points AskX at OpenAI-compatible or Anthropic APIs, native Devin, ACP agents (Devin, OpenCode, FreeHand, Grok) or agent CLIs you already have (Codex via `codex exec`, Claude, Gemini, Copilot, OpenCode). Per call, `--coretools` picks the tool harness: standard ToolNexus tools, Freehand or CodeMode. Sessions move between profiles; tools, MCP servers and skills run on the host under AskX policy, with JSON Schema output, fallbacks, budgets and a JSONL audit log.

Built on [ToolNexus](https://github.com/muthuishere/toolnexus) v0.32.0. Single static `CGO_ENABLED=0` binary for macOS and Linux (Windows binaries are built but untested).

Docs site: **https://muthuishere.github.io/askx/**

---

## Install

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
go install github.com/muthuishere/askx/cmd/askx@v0.3.0
```
(A `go install` build reports a development string in `askx version`; release binaries report `0.3.0`.)

There is no npm package yet.

Then just ask. The first question picks an AI it finds on your machine (a local server, Claude Code or Codex if signed in, an API key, another agent CLI) and says which:
```sh
askx "how are you doing"
```
`askx init && askx doctor` does the same setup by hand and checks every profile.

## Which AI, which job

A **profile** is which AI. A **role** is which job. Any role runs on any profile:
```sh
askx tester "check the login flow"        # ready-made roles: dev, tester, reviewer, writer
askx tester -p codex-cli "..."            # same job, another AI
askx profile use claude-cli               # switch the default AI
```
Your own role is one text file, `~/.config/askx/roles/chef.md`; then `askx chef "dinner for 4"`. See [docs/ROLES.md](docs/ROLES.md).

Prebuilt binaries for macOS (`arm64`/`amd64`), Linux (`amd64`/`arm64`), and Windows (`amd64`, untested) with `checksums.txt` are on the [Releases page](https://github.com/muthuishere/askx/releases/latest).

## Why AskX

- **Model choice:** any profile per call (`-p NAME`): HTTP APIs, local servers, native Devin, ACP agents, agent CLIs. `askx profile sync` adds CLIs installed later.
- **Harness choice:** `--coretools toolnexus|freehand|codemode|raw|native` per call or per profile (see below).
- **Portable sessions:** one `--session ID` continues on any profile, with show/rewind/drop/branch/backups/restore.
- **Host-owned tools and policy:** workdir confinement, destructive-command deny list (exit 6), budgets (exit 4), JSONL audit, whichever backend answers (except `native`).
- **Scriptable:** plain text, `--json`, `--full`, `--stream-json`, `--schema` with repair, exit codes 0–6, and a Go library.

AskX is headless: one task per call, no interactive TUI. It can use installed agent CLIs such as `claude`, `codex exec` and `opencode` as backends.

## One conversation per folder

Ask again in the same folder within 5 minutes and AskX continues the same conversation. Over 5 minutes, or after `askx clear` (or `--new`), it starts a fresh one. `--session ID` picks one by hand; `--no-session` (or `ASKX_NO_AUTO_SESSION=1`) keeps a call stateless.

Every answer reports its tokens: `--json` adds `"session"` and `"tokens": {"input","output","cached","cache_write","total"}`; text mode prints the answer on stdout and one line on stderr (`askx: session=... in=... out=... cached=...`; `-q` hides it). Agent-CLI backends (`style: cli`) report 0 tokens for now.

## Token usage, cost and budgets

`--full` adds profile, model, turns, wall time, token usage (prompt, completion, total, cached) and tool calls to the JSON answer. API and local-server profiles (`openai`, `anthropic` styles) report tokens; agent CLI, ACP and native Devin profiles report `0` (not available); reasoning tokens are not broken out. Real run (v0.3.0, free local Qwen3.6-35B-A3B on llama.cpp, 2026-12-10):

```sh
askx profile create qwen-local --style openai --base-url http://127.0.0.1:18180/v1 --model qwen3.6-35b-a3b
askx -p qwen-local --full --coretools toolnexus "How many lines are in notes.txt? Use a tool, then answer with just the number."
# {"status":"ok","answer":"3","profile":"qwen-local","model":"qwen3.6-35b-a3b","turns":2,"duration_ms":2020,"usage":{"promptTokens":3465,"completionTokens":33,"totalTokens":3498,"cacheReadTokens":1738},"tool_calls":[{"name":"bash","ok":true,"decision":"allow","command":"wc -l < notes.txt"}]}
```

The same prompt per harness mode (prompt / cached / output tokens): toolnexus 3,465 / 1,738 / 33; freehand 3,709 / 1,789 / 33 (measured before Freehand dropped the other builtins, so now lower); codemode 1,875 / 948 / 43; raw 85 / 59 / 42 (no tool, so it only describes the command). One small task, not a ranking.

Set `--cost-per-1m-in` / `--cost-per-1m-out` on a profile to get `cost_usd`; `--max-tokens-budget` / `--max-cost` stop a run with exit 4. Every request is also in the JSONL audit log (`askx audit list`). Details: https://muthuishere.github.io/askx/tokens/

## Quickstart

Checked 2026-12-10 with the v0.3.0 release binary; profile names come from `askx profile list` on your machine.

```sh
askx init && askx doctor && askx profile list
askx -p claude-cli "Reply with exactly the word: ok"
askx -p codex-cli --attach shot.png "Describe this image in at most six words."
askx -p claude-cli --session demo "Remember the codeword pelican. Reply with ok."
askx -p codex-cli  --session demo "What codeword did I give you? One word."   # pelican
askx -p claude-cli --coretools freehand "count the files in this directory"
askx profile create local --style openai --base-url http://127.0.0.1:11434/v1 --model qwen3:4b
```

More:

```sh
askx "summarize in 3 bullets" -f notes.md                    # plain text answer
askx --json "summarize in 3 bullets" -f notes.md             # {"status":"ok","answer":"..."}
askx --full "rename Foo to Bar in src/foo.go"                # JSON with tool calls, usage, timing
askx --schema '{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}' "check"
askx --stream-json -p local "explain this diff"             # clean NDJSON events for CI
askx -p codex-cli -f screenshot.png "what is on this screen?" # image & PDF attachments
askx --style devin "rename Foo to Bar in src/foo.go"         # native Devin backend, tools included
askx -t pr-review -f diff.patch                              # named prompt templates
askx warm start --ttl 10m                                    # keep ACP/CLI sessions warm
cat log.txt | askx "what failed?"
askx "write a README for this package" -f main.go -o README.md
```

## Features

- **Unified multi-backend profiles (`~/.config/askx/profiles.yaml`)**: `openai`, `anthropic`, `devin` (native: talks to Devin's own backend in-process with the credentials `devin /login` already stored — no CLI child process), `acp` (warm JSON-RPC stdio via `toolnexus.LoadACP`), and `cli` (presets `claude`, `devin`, `opencode`, `copilot`, `gemini`, or any custom `command` + `args`).
- **Composable backends**: `devin-cli-grpc` calls Devin's own backend in-process (askx runs the tools, the default), `devin-cli-acp` is the update-proof ACP fallback, `devin-cli` is the one-shot CLI path, and [FreeHand](https://microsoft.github.io/FreeHand/) can drive or be driven (`--style acp --preset freehand`, ACP v1) — see `docs/DEVIN.md` and `docs/FREEHAND.md`.
- **Style names, soul, coretools**: `devin-acp`, `claude-cli`, ... or your own `styles/*.yaml`; `soul:` system prompt files; `coretools: toolnexus|freehand|raw|native` — see `docs/PROFILES.md`.
- **Session history**: one `--session ID` works across profiles and harnesses; `askx session show|rewind|drop|branch|restore` with stable message IDs, previews and backups — see `docs/SESSIONS.md`.
- **Host-owned tools, MCP & skills**: builtins (`read`, `write`, `edit`, `bash`, `grep`, `glob`), `mcp_config`, and `skills_dirs` always run on the host Toolkit under `askx`'s policy hooks — regardless of which backend answers.
- **Validated structured output (`--schema FILE|JSON`)**: validates against JSON Schema with automatic repair retries across every backend; returns parsed `"data"` in `--json`/`--full`.
- **Zero-config onboarding**: `askx init` probes local Ollama/OpenAI endpoints, installed CLIs, and standard env vars (storing `key_env` names only, never raw secrets); `askx doctor` checks every profile.
- **Profile fallback chains**: `fallback: [ollama, claude-cli, openai]` retries on transport/provider/balance errors — never on policy denial (exit 6).
- **Streaming**: `--stream` (plain text deltas, zero ANSI escapes) and `--stream-json` (typed NDJSON events: `text`, `tool_call`, `tool_result`, `denied`, `done`, `error`).
- **Multimodal `-f`**: attaches `.png`, `.jpg`, `.jpeg`, `.webp`, `.gif`, and `.pdf` as structured multimodal parts (including native ACP blocks); base64 payloads are scrubbed from audit logs.
  Backend support, validation and examples: `docs/IMAGES.md`.
  `--attach SRC` takes a path, https URL, data URI, `-` (stdin) or `b64:FILE`; library vs CLI: `docs/LIBRARY.md`.
- **Named templates (`-t NAME`)**: reusable `~/.config/askx/templates/*.md` files with optional YAML frontmatter (`profile`, `schema`, `tools`, `system`, `max_turns`).
- **Cross-platform warm daemon (`askx warm`)**: keeps local ACP/CLI sessions warm across separate CLI calls over `0600` IPC (Unix socket on macOS/Linux, authenticated loopback TCP on Windows).
- **Reusable subagent catalog & agent skill export**: annotate profiles/templates with `category`, `description`, `when_to_use`, and `tags`; inspect with `askx catalog [--category CAT]`, render with `askx skill --profile NAME`, and export every annotated profile as a standard `askx-<name>/SKILL.md` via `askx install --subagents` so Claude Code, Devin, Codex, OpenCode and Antigravity can delegate to your specialist subagents.
- **Guardrails, budgets & audit**: workdir symlink/hardlink confinement, destructive-command deny-list (hard stop exit 6), `--max-tokens-budget` / `--max-cost` (exit 4), and JSONL audit logs with partial usage preserved on aborts.


## Harness modes: standard, Freehand, CodeMode

Every profile picks who supplies the built-in tools with `coretools` (profile field, `askx profile create/edit --coretools`, or per call `askx --coretools MODE`; the flag wins). All three modes come from the released ToolNexus Go v0.32.0; askx does not reimplement them. askx policy, permissions, budgets and audit apply to all of them. `--no-tools` drops the harness too.

| mode | what the model gets | choose it when |
|---|---|---|
| `toolnexus` (default) | the standard toolkit: bash, read, write, edit, grep, glob, webfetch, question, apply_patch, todowrite, plus MCP and skills | everyday tasks; the safest default; works on weaker models |
| `freehand` | one `bash` tool plus a `history` tool (the other builtins are hidden), MCP and skills kept; the model prunes its own context | long sessions; strong models |
| `codemode` | `REPL` and `Poll` tools: the model writes JavaScript (`ops.name(args)`, `print()`) that calls the tools; needs node >= 18 or bun | many dependent tool calls in one turn, loops and filtering over tool output |
| `raw` | no tools | pure analysis (same as `--no-tools`) |
| `native` | the external CLI's own agent (cli styles only); askx policy and audit do not cover it | you want Codex/Claude/Devin to do the work itself |

Native CLI abilities (a CLI's own tools, sandbox, memory) are the external program's, not ToolNexus's. Harness modes work on any style, including `cli` and `acp` profiles, because askx runs the tools. Unsupported combinations fail with a config error (exit 3): `native` on a non-cli style, `freehand`/`codemode` on a style file with `tools: none`, codemode without node or bun.

```sh
askx -p devin-cli-grpc --coretools freehand "find the largest file under src and tell me its size"
askx -p devin-cli-grpc --coretools codemode --with-mcp mcp.json "call every tool and summarize"
askx profile create reviewer --style codex-cli --coretools freehand --soul souls/reviewer.md
askx profile sync            # add profiles for installed agent CLIs
```

## Go Library

```sh
go get github.com/muthuishere/askx@v0.3.0
```

```go
import "github.com/muthuishere/askx"

cfg, _ := askx.LoadConfig("")
cfg.Profiles["local"] = &askx.Profile{
    BaseURL:  "http://127.0.0.1:11434/v1",
    Style:    "openai",
    Model:    "qwen3.5:4b",
    Fallback: []string{"claude-cli"},
}
_ = askx.SaveConfig("", cfg)

res, err := askx.Ask(ctx, askx.Request{
    Profile:         "local",
    Prompt:          "Summarize README.md",
    Schema:          `{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"]}`,
    MaxTokensBudget: 25000,
})
```

See [examples/library/main.go](examples/library/main.go).

## Agent Skill & Development

- Agent skill: [skills/askx/SKILL.md](skills/askx/SKILL.md) (`askx install` installs it into detected coding agents).
- Local gate: `task check` (`gofmt`, `go vet`, `SKILL.md` sync, `GOOS=windows` + `GOOS=linux` cross-compile, unit tests).
- Local release build: `task release:snapshot`.

## Limitations
- Image input is not supported on native Devin, `claude-cli` or other text-only CLI adapters (explicit error); `opencode-acp` rejects image blocks upstream (toolnexus#285). OpenAI-compatible and Anthropic image input was checked live on 2026-12-10 (OpenRouter `openai/gpt-4o-mini`, Anthropic API).
- Windows binaries are built but untested by the author. CodeMode needs node 18+ or bun.
- Token counts are not available from native Devin.
- In `native` mode the external CLI runs its own tools; AskX policy and audit do not see them.
- No performance, benchmark or uniqueness claims are made. `bench/` is an internal engineering script, not a published result.
- Docs: `docs/PROFILES.md`, `docs/SESSIONS.md`, `docs/IMAGES.md`, `docs/LIBRARY.md`. License: MIT.

## Documentation

https://muthuishere.github.io/askx/ :
[Quick start](https://muthuishere.github.io/askx/quickstart/) ·
[Models and profiles](https://muthuishere.github.io/askx/profiles/) ·
[Harness modes](https://muthuishere.github.io/askx/harness/) ·
[Sessions](https://muthuishere.github.io/askx/sessions/) ·
[Attachments](https://muthuishere.github.io/askx/attachments/) ·
[Tokens, timing and cost](https://muthuishere.github.io/askx/tokens/) ·
[Structured output](https://muthuishere.github.io/askx/structured-output/) ·
[Tools, MCP and policy](https://muthuishere.github.io/askx/tools/) ·
[Output and streaming](https://muthuishere.github.io/askx/output/) ·
[Automation](https://muthuishere.github.io/askx/automation/) ·
[Harness measurements (self-run)](https://muthuishere.github.io/askx/measurements/) ·
[Go library](https://muthuishere.github.io/askx/library/) ·
[JevX](https://muthuishere.github.io/askx/jevx/) ·
[CLI and exit codes](https://muthuishere.github.io/askx/reference/) ·
[Limitations](https://muthuishere.github.io/askx/limitations/)

## JevX inside AskX
The JevX judgement CLI (yes/no, pick, rank, filter) now lives here: `askx jev is|pick|rank|filter|ask ...` (and the `jevx` binary). A profile with `type: jev` points at a Jev endpoint; its `style` is the Jev format (`typesafe` or `cloudflare`). See `docs/JEVX-CONSOLIDATION.md` and `docs/jevx/`.
