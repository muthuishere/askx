---
name: askx
description: Hand a generation, summarization, transformation or small file edit to a cheap local or approved completion model through the askx CLI, and get the answer as plain text (or one JSON line with --json). Use when the work is routine text work that does not need your own reasoning (summarize a long file or log, draft a file from inputs, rewrite or translate text, apply a mechanical edit), to save your own tokens and context. Trigger: summarize this cheaply, generate this file with the local model, transform this text, delegate to askx, ask the small model.
---

# askx: delegate routine generation to a small model

askx sends ONE request to a profile's completion endpoint (by default a local OpenAI-compatible server) and prints
the answer as PLAIN TEXT on stdout. ToolNexus's fundamental tools (read, write, edit, bash, grep, glob, ...) are on by
default, so the model can read inputs and write files itself; it calls a tool only when the task needs one.
`--json` gives one JSON line instead; `--full` adds tool calls, usage and timing to that line.

## When to use it

- Summarize a long file, log or diff without pulling it into your own context.
- Generate a file from inputs (README from code, release notes from a log, test data).
- Rewrite, translate, reformat or extract from text.
- A mechanical edit in the working directory ("rename Foo to Bar in src/foo.go").

Do not use it for decisions that need your judgement, or for work that needs a strong model.

## Call it

    askx "summarize in 3 bullets" -f notes.md
    git diff | askx "write a one-paragraph commit message"
    askx "write a README for this package" -f main.go -o README.md      # {"status":"ok","files":["README.md"]}
    askx "rename Foo to Bar in src/foo.go"                              # the model edits; you get files back
    askx --no-tools "translate to French: ..."                          # completion only
    askx --stream "summarize in 3 bullets" -f notes.md                  # stream plain text deltas (zero ANSI)
    askx --stream-json "inspect repo"                                   # NDJSON events: text, tool_call, tool_result, denied, done/error
    askx --schema '{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}' "check this"
    askx --no-bash "..."                                                # tools without the shell
    askx -p hosted "..."                                                # another profile
    askx --session s1 "draft the intro"; askx --session s1 "shorter"    # resume a conversation
    askx session list --long; askx session delete s1                     # manage stored sessions

Input order: prompt words, then each -f FILE, then piped stdin. Add output instructions with --system "...".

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

Exit codes: 0 ok, 1 model/endpoint/tool error, 2 usage, 3 config/profile, 4 stopped by a limit (raise --max-turns), 5 file I/O,
6 a permission policy denied a tool call (the run stopped; do not retry the same action).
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
      devin-acp:
        style: acp                  # or kind: acp
        preset: devin               # devin | opencode, or custom command + args
        model: sonnet
        mode: bypass
        mcp_config: ~/mcp.json
        skills_dirs: [~/skills]
      claude-cli:
        style: cli                  # or kind: cli (custom CLI adapter, prompt on stdin or {{file}}/{{prompt}})
        preset: claude              # claude | devin | opencode | copilot | gemini, or custom command + args
        model: sonnet

${VAR} resolves from the process env, then $ASKX_HOME/.env, then ~/.env; paths expand the same way.

    askx init                                                       auto-discover Ollama, CLIs and API keys
    askx doctor                                                     check all configured profiles
    askx profile list | show [NAME] | use NAME
    askx profile create NAME --base-url URL --model M [--token T|--key-env ENV_NAME]
    askx profile create NAME --style acp --preset devin|opencode [--model M] [--mode bypass]
    askx profile create NAME --style cli --preset claude|devin|opencode|copilot|gemini [--model M]
    askx profile create NAME --style cli --command CMD [--arg A]... [--stdin true|false]
    askx profile edit NAME --bash deny --deny-command 'git push' --max-turns 6
    askx profile import NAME --from claude|codex|devin [--dry-run]      MCP servers + skills dirs, never credentials

profile show redacts a raw token ("[set, hidden]"); a ${VAR} ref stays visible.
Precedence: flag > env (ASKX_PROFILE, ASKX_MODEL, ASKX_BASE_URL) > profile > built-in default.

## Audit

    askx audit list -n 5      askx audit show REQUEST_ID
Records ids, profile, model, timing, tool calls with allow/deny, bash commands (redacted), changed files and errors.
No prompt or answer text unless the profile sets --audit-content true.

## Help

askx help [output|tools|permissions|profiles|import|audit|exit]
