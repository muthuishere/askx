# askx

[![Release](https://img.shields.io/github/v/release/muthuishere/askx)](https://github.com/muthuishere/askx/releases/latest)
[![Go Reference](https://pkg.go.dev/badge/github.com/muthuishere/askx.svg)](https://pkg.go.dev/github.com/muthuishere/askx)
[![Docs](https://img.shields.io/badge/docs-GitHub%20Pages-38bdf8)](https://muthuishere.github.io/askx/)

AskX by Muthuishere is open source (MIT).

**One completion CLI and Go library across OpenAI, Anthropic, Ollama, ACP agents (`devin`, `opencode`), and custom CLI adapters (`claude`, `devin`, `opencode`, `copilot`, `gemini`)** — with host-owned tools, MCP servers, skills, validated JSON Schema output, fallback chains, streaming, multimodal attachments, warm sessions, permission guardrails, and JSONL audit logs.

Built on [ToolNexus](https://github.com/muthuishere/toolnexus). Single static `CGO_ENABLED=0` binary for **macOS, Linux, and Windows**.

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

**npm (macOS, Linux, Windows):**
```sh
npm install -g @muthuishere/askx
```

**Go:**
```sh
go install github.com/muthuishere/askx/cmd/askx@v0.3.0
```

Then run:
```sh
askx init && askx doctor    # auto-discovers Ollama, installed CLIs & API keys
```

Prebuilt binaries for macOS (`arm64`/`amd64`), Linux (`amd64`/`arm64`), and Windows (`amd64`) are on the [Releases page](https://github.com/muthuishere/askx/releases/latest).

## Quickstart

```sh
askx "summarize in 3 bullets" -f notes.md                    # plain text answer
askx --json "summarize in 3 bullets" -f notes.md             # {"status":"ok","answer":"..."}
askx --full "rename Foo to Bar in src/foo.go"                # JSON with tool calls, usage, timing
askx --schema '{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}' "check"
askx --stream-json -p ollama "explain this diff"             # clean NDJSON events for CI
askx -p ollama -f screenshot.png "what is on this screen?"   # multimodal image & PDF attachments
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
- **Reusable subagent catalog & agent skill export**: annotate profiles/templates with `category`, `description`, `when_to_use`, and `tags`; inspect with `askx catalog [--category CAT]`, render with `askx skill --profile NAME`, and export every annotated profile as a standard `askx-<name>/SKILL.md` via `askx install --subagents` so Claude Code, Devin, Codex, OpenCode, and Antigravity auto-route to your specialist subagents.
- **Guardrails, budgets & audit**: workdir symlink/hardlink confinement, destructive-command deny-list (hard stop exit 6), `--max-tokens-budget` / `--max-cost` (exit 4), and JSONL audit logs with partial usage preserved on aborts.


## Harness modes: standard, Freehand, CodeMode

Every profile picks who supplies the built-in tools with `coretools` (profile field, `askx profile create/edit --coretools`, or per call `askx --coretools MODE`; the flag wins). All three modes come from the released ToolNexus Go v0.32.0; askx does not reimplement them. askx policy, permissions, budgets and audit apply to all of them. `--no-tools` drops the harness too.

| mode | what the model gets | choose it when |
|---|---|---|
| `toolnexus` (default) | the normal toolkit: read, write, edit, bash, grep, glob, plus MCP and skills | everyday tasks; the safest default; works on weaker models |
| `freehand` | one `bash` tool plus a history-prune tool, MCP and skills kept; the model manages its own context | shell-centric work and long sessions; strong models |
| `codemode` | one REPL tool: the model writes JavaScript (`ops.name(args)`, `print()`) that calls the tools; needs node >= 18 or bun | many dependent tool calls in one turn, loops and filtering over tool output |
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
- Image input is not supported on native Devin, `claude-cli` or other text-only CLI adapters (explicit error); `opencode-acp` rejects image blocks upstream (toolnexus#285). OpenAI/Anthropic image parts are unit-tested only.
- Windows binaries are built but untested by the author. CodeMode needs node 18+ or bun.
- No performance, benchmark or uniqueness claims are made. `bench/` is an internal engineering script, not a published result.
- Docs: `docs/PROFILES.md`, `docs/SESSIONS.md`, `docs/IMAGES.md`, `docs/LIBRARY.md`. License: MIT.

## JevX inside AskX
The JevX judgement CLI (yes/no, pick, rank, filter) now lives here: `askx jev is|pick|rank|filter|ask ...` (and the `jevx` binary). A profile with `type: jev` points at a Jev endpoint; its `style` is the Jev format (`typesafe` or `cloudflare`). See `docs/JEVX-CONSOLIDATION.md` and `docs/jevx/`.
