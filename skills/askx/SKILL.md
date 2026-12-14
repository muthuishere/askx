---
name: askx
description: Hand a generation, summarization, transformation or small file edit to a cheap local or approved completion model through the askx CLI, and get the answer as plain text (or one JSON line with --json). Use when the work is routine text work that does not need your own reasoning (summarize a long file or log, draft a file from inputs, rewrite or translate text, apply a mechanical edit), to save your own tokens and context. Trigger: summarize this cheaply, generate this file with the local model, transform this text, delegate to askx, ask the small model.
---

# askx: delegate routine generation to a small model

askx sends ONE request to a profile's completion endpoint (by default a local OpenAI-compatible server) and prints
the answer as PLAIN TEXT on stdout. ToolNexus's fundamental tools (read, write, edit, bash, grep, glob, ...) are on by
default, so the model can read inputs and write files itself; it calls a tool only when the task needs one.
`--json` gives one JSON line instead; `--full` adds tool calls, usage, timing and `fallback_attempts` to that line.

## When to use it

- Summarize a long file, log or diff without pulling it into your own context.
- Generate a file from inputs (README from code, release notes from a log, test data).
- Rewrite, translate, reformat or extract from text.
- A mechanical edit in the working directory ("rename Foo to Bar in src/foo.go").

Do not use it for decisions that need your judgement, or for work that needs a strong model.

## Call it

    askx "summarize in 3 bullets" -f notes.md
    askx "describe this diagram" -f diagram.png                         # image attachment (png/jpg/jpeg/webp/gif)
    askx "extract key terms" -f notes.md -f spec.pdf                    # mix text files, images and PDFs in order
    git diff | askx "write a one-paragraph commit message"
    askx "write a README for this package" -f main.go -o README.md      # {"status":"ok","files":["README.md"]}
    askx "rename Foo to Bar in src/foo.go"                              # the model edits; you get files back
    askx --no-tools "translate to French: ..."                          # completion only
    askx --stream "summarize in 3 bullets" -f notes.md                  # stream plain text deltas (zero ANSI)
    askx --stream-json "inspect repo"                                   # NDJSON events: text, tool_call, tool_result, denied, done/error
    askx --schema '{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}' "check this"
    askx --no-bash "..."                                                # tools without the shell
    askx --max-tokens-budget 4000 --max-cost 0.05 "..."                 # hard-stop with exit 4 on budget overrun
    askx -p hosted "..."                                                # another profile
    askx tester "check the login flow"                                  # a role: dev, tester, reviewer, writer or your own (askx role list)
    askx tester -p codex-cli "..."                                      # the same role on another profile
    askx -t summarize -f notes.md                                       # run a named prompt template
    askx template list; askx template show summarize                    # inspect stored templates
    askx --session s1 "draft the intro"; askx --session s1 "shorter"    # resume a conversation
    askx session list --long; askx session delete s1                     # manage stored sessions

Input order: optional `-t/--template NAME` body, prompt words, then each -f FILE (text files inlined, images `.png`/`.jpg`/`.jpeg`/`.webp`/`.gif` and `.pdf` sent as multimodal parts), then piped stdin. Audit logs never dump base64 payloads. Add output instructions with --system "...".

## Read the result

Text is the default: success prints just the answer (or nothing when -o wrote a file); errors go to stderr and the
exit code decides. With --json you get one JSON line:

    {"status":"ok","answer":"..."}
    {"status":"ok","files":["README.md"]}                 paths only; read the file if you need the content
    {"status":"ok","answer":"done","files":["src/foo.go"]}
    {"status":"error","error":"..."}                      one actionable line
    {"status":"error","error":"policy denied: ...","denied":[{"tool":"bash","reason":"..."}]}   exit 6

For real-time output, use `--stream` (plain text deltas on stdout, zero ANSI escapes, trailing newline; errors on stderr)
or `--stream-json` (one typed JSON event per line: `text`, `tool_call`, `tool_result`, `denied`, and final `done` or `error`).
Streaming works on `openai`, `anthropic`, and `acp` profiles; one-shot `style: cli` profiles refuse streaming honestly (exit 3).
Audit logs are still written cleanly at the end of streamed runs.

Exit codes: 0 ok, 1 model/endpoint/tool error, 2 usage, 3 config/profile, 4 stopped by a limit (max turns or token/cost budget), 5 file I/O,
6 a permission policy denied a tool call (the run stopped; do not retry the same action).
`--full` and audit JSONL record `reason` (`budget_exceeded`), accumulated `turns`, `usage`, and `cost_usd` when rates are set.
CLI/ACP profiles that report zero token usage follow honest-zero behavior and never falsely trigger a budget abort.
Never parse stderr: it carries diagnostics only (-v adds a trace).

## Permissions

- File tools (write, edit, apply_patch, notebook_edit, any destructive tool) stay inside the real workdir, symlinks resolved.
- bash is on, but obviously destructive commands are refused before they run (rm -rf on / or ~, sudo, curl | sh,
  mkfs, dd to a device, fork bombs, recursive chmod/chown on /, shutdown). Profiles can add deny regexes or set bash deny.
- Any denial stops the run and returns status error, exit 6, with the denials listed.
- This is NOT a sandbox: bash can still reach anything the user can. Use --no-bash or a container for untrusted work.
- Every tool call, and every bash command (with secrets redacted), goes into the audit.

## Profiles

Profiles live in $ASKX_HOME/profiles.yaml; each has a style (`openai` | `anthropic` | `acp` | `cli`), an endpoint (for HTTP) or preset/command (for ACP / custom CLI adapters), model, token or key_env, an mcp_config path and skills_dirs (tools, MCP servers, skills and policy hooks always stay on the host ToolNexus Toolkit):

    default_profile: mine
    profiles:
      mine:
        endpoint: https://api.openai.com/v1
        style: openai
        model: gpt-4o-mini
        token: ${MY_TOKEN}          # raw value or ${VAR} ref; key_env: NAME also works
        mcp_config: ~/mcp.json
        skills_dirs: [~/skills]
        fallback: [claude-cli, devin-acp]   # ordered fallback profiles on transport/provider/adapter error
      devin-acp:
        style: acp                  # or kind: acp
        preset: devin               # devin | opencode, or custom command + args
        model: sonnet
        mode: bypass
        mcp_config: ~/mcp.json
        skills_dirs: [~/skills]
      claude-cli:
        style: cli                  # or kind: cli (custom CLI adapter, prompt on stdin or {{file}}/{{prompt}})
        preset: claude              # claude | devin | opencode | copilot | gemini | freehand, or custom command + args
        model: sonnet

${VAR} resolves from the process env, then $ASKX_HOME/.env, then ~/.env; paths expand the same way.

    askx init                                                       auto-discover Ollama, CLIs and API keys
    askx doctor                                                     check all configured profiles
    askx profile list | show [NAME] | use NAME
    askx catalog [--category CAT]                                   list reusable subagent profiles & templates
    askx skill --profile NAME                                       print a standalone SKILL.md for one profile
    askx install --subagents                                        export profiles with description/when_to_use as agent skills
    askx profile create NAME --base-url URL --model M [--token T|--key-env ENV_NAME]
    askx profile create NAME --style acp --preset devin|opencode [--model M] [--mode bypass]
    askx profile create NAME --style cli --preset claude|devin|opencode|copilot|gemini|freehand [--model M]
    askx profile create NAME --style cli --command CMD [--arg A]... [--stdin true|false]
    askx profile edit NAME --bash deny --deny-command 'git push' --max-turns 6 --max-tokens-budget 50000 --max-cost 0.25 --cost-per-1m-in 0.15 --cost-per-1m-out 0.60
    askx profile edit NAME --fallback backup --fallback openai           # --clear-fallback to remove
    askx profile import NAME --from claude|codex|devin [--dry-run]      MCP servers + skills dirs, never credentials

Fallback chains retry on transport/provider/adapter errors only — never on policy denial (exit 6), usage (exit 2), config (exit 3), or I/O (exit 5). Circular or unknown fallback targets fail fast with exit 3 before any model call.
profile show redacts a raw token ("[set, hidden]"); a ${VAR} ref stays visible.
Precedence: flag > env (ASKX_PROFILE, ASKX_MODEL, ASKX_BASE_URL) > profile > built-in default.

## Templates

Reusable prompt templates live in `$ASKX_HOME/templates/<name>.md` with optional YAML frontmatter (`profile`, `schema`, `tools`, `system`, `max_turns`) and a markdown body combined with any user prompt, `-f` files, or piped stdin:

    askx -t NAME [PROMPT...]
    askx template list | show NAME | path

Explicit CLI flags (`-p`, `--schema`, `--no-tools`, `--system`, `--max-turns`) always override template frontmatter defaults.

## Audit

    askx audit list -n 5      askx audit show REQUEST_ID
Records ids, profile, model, timing, turns, token usage, tool calls with allow/deny, bash commands (redacted), changed files, fallback_attempts and errors.
Partial turns, usage and tool calls from completed turns are preserved in both audit records and `--full` output even when a run aborts mid-way (policy denial, endpoint error or `--max-turns` limit).
No prompt or answer text unless the profile sets --audit-content true.

## Warm daemon

    askx warm start [--ttl 10m]     start the per-$ASKX_HOME warm daemon (auto-exits after idle TTL)
    askx warm status                inspect daemon state and warm ACP/CLI sessions
    askx warm stop                  stop the daemon and clean up child process groups

When the warm daemon is running, `askx -p <acp-or-claude-profile>` reuses a persistent warm ACP or stream-json CLI child process over a local `0600` IPC socket instead of paying cold-start latency on every call; concurrent calls to the same profile are serialized safely. When stopped, `askx` transparently falls back to a cold spawn.

## Help

askx help [output|tools|permissions|profiles|templates|import|audit|warm|exit]

## Roles

- A profile is which AI, a role is which job. askx NAME "..." works for both; quote a prompt that starts with such a name, or use askx ask.
- Your own role: a text file ~/.config/askx/roles/NAME.md (optional top block: description, profile). See docs/ROLES.md.

## Profiles: style, soul, coretools

- style: devin-grpc|devin-acp|devin-cli|claude-acp|claude-cli|copilot-cli|codex-cli|gemini-cli|muse-cli|openai|anthropic (old spellings still work), or a user file in ~/.config/askx/styles/NAME.yaml
- soul: path to a markdown system prompt (relative to the askx home); not with system_prompt
- coretools: toolnexus (default) | freehand | codemode (not shipped upstream yet) | raw | native (cli only)
- see docs/PROFILES.md

## Discovery and sync

- askx init and askx profile sync add a profile for each installed agent CLI (devin, freehand, opencode, claude, copilot, gemini, codex, grok). New profiles carry managed: auto.
- askx profile sync --prune removes only managed: auto profiles whose binary is gone; profiles you wrote are never touched.
- Codex uses the cli preset codex (codex exec, read-only sandbox, prompt on stdin), because codex-acp is broken upstream.
- Annotate a profile (--description, --category, --when-to-use) and askx install --subagents exports it as a subagent for other agents.

- coretools per call: askx --coretools toolnexus|freehand|codemode|raw|native (overrides the profile); --no-tools drops the harness. See docs/PROFILES.md (when to choose each).

## Sessions

- askx --session ID continues one canonical conversation across any profile, model or harness.
- askx session show|rewind|drop|branch|backups|restore ID: stable message IDs, previews by default (--yes applies, backup first, restore reverses). Conversation only: files and tool effects are not undone. See docs/SESSIONS.md.

## Images

- askx -f IMAGE... "question" attaches png/jpg/webp/gif or pdf (content-checked, 20 MB limit). Works on openai/anthropic, codex-cli (-i), ACP agents that accept images; other backends fail with an explicit error. See docs/IMAGES.md.

- askx --attach SRC (repeatable): image/PDF from a path, http(s) URL, data: URI, - (stdin) or b64:FILE; -f still works. See docs/IMAGES.md, docs/LIBRARY.md (library vs CLI).

- askx jev <verb>: JevX judgements (is, pick, rank, filter, ask). Profile type: jev (style typesafe|cloudflare). docs/JEVX-CONSOLIDATION.md

## What to use for what

Run API profiles under sec so the key never shows: `sec run ANTHROPIC_API_KEY -- askx ...`.

| need | command |
|---|---|
| agent work in this folder (default) | `askx "fix the failing test"` (profile claude-api: Sonnet, freehand) |
| cheap quick edits, lookups, triage | `askx -p claude-haiku "..."` |
| hard multi-step work | `askx -p claude-opus "..."` |
| plain question, writing, no files | `askx -p claude-chat "..."` |
| read an image or PDF | `askx -p claude-vision -f shot.png "what does this error say?"` |
| JSON out | `askx -p claude-extract --schema schema.json -f invoice.txt "extract the fields"` |
| yes/no, pick, rank judgements | `askx jev is "..."` (profile type: jev) |
| use a CLI you already pay for | `askx -p claude-cli "..."` (or codex-cli, copilot-cli, muse-cli) |
| use a profile by name | `askx NAME "..."` is `askx -p NAME "..."`; built-in commands win |
| find recent public Threads / Instagram / Facebook posts | `askx muse-search "any calls for speakers?"` (needs the profile from `examples/muse-search`) |
| local model, free | `askx -p default "..."` (needs the local server on :8080) |

Harness (`--coretools`, per call or per profile):
- `freehand` (default on our profiles): bash + history only, the smallest prompt (about 1.6k input tokens per simple task on Sonnet); MCP and skills kept.
- `toolnexus`: the 10 standard tools (read, edit, grep, ...); about 3x the input tokens of freehand. Use it when the model should not run a shell.
- `codemode`: the model writes JavaScript that calls tools; needs node or bun.
- `raw`: no tools; cheapest; the model cannot see files.
- `native`: the CLI's own agent (cli styles only).

Sessions: one conversation per folder. A question within 5 minutes of the last one in the same folder continues it; `askx clear` or `--new` starts fresh; `--no-session` for a stateless call; `--session ID` by hand.

Prompt caching is always on: API profiles mark the tools, system prompt and latest message for the provider cache (5-minute cache, the same window as the folder session); claude-cli caches through Claude Code and askx reports it. `input` counts every prompt token; `cached` is the part read from cache.

Tokens: every answer reports them. `--json` adds `"tokens":{"input","output","cached","cache_write","total"}` and `"session"`; text mode prints `askx: session=... in=... out=... cached=...` on stderr (`-q` hides it). claude-cli input includes Claude Code's own system prompt (about 3.7k tokens per call). Budgets: `--max-tokens-budget N`, `--max-cost USD` (exit 4).

Image generation: askx does NOT generate images; it only reads them (`-f`, `--attach`). To generate one, give the run an image-generation tool through MCP (`--with-mcp mcp.json`) or a skill that calls an image API; the model calls that tool and askx returns the files it wrote.
