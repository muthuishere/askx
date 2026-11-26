# ASKX requirements

Source: docs/OWNER-BRIEF.md (2026-11-26), including the OWNER ADDENDUM, which supersedes "plain completion by default".
Status column: DONE = implemented and covered by a test in internal/askx/cli_test.go; PARTIAL; TODO.

## 1. What askx is

askx is to generative/completion models what JevX is to decision models: one request in, one compact JSON answer out.
It is a thin CLI over ToolNexus (Go module github.com/muthuishere/toolnexus/golang, v0.30.0). It is not a new tool engine
and not an orchestration service. It is independent of CTX Suite, JevX and host agents; CTX Suite will later call it.

## 2. Acceptance criteria

| # | Requirement | Status | Where |
|---|---|---|---|
| A1 | Fundamental ToolNexus tools (read, write, edit, bash, grep, glob, ...) ON by default; no --with-tools needed | DONE | TestPlainAnswerToolsOnByDefault |
| A2 | Model calls a tool only when needed; a plain question is one completion | DONE (one round trip when the model answers directly) | same test asserts 1 request |
| A3 | --no-tools = completion only | DONE | TestNoTools |
| A4 | Extra MCP servers / skills from profile (mcp_config, skills_dirs) and per call (--with-mcp, --skills-dir), ToolNexus syntax (mcp.json, skill folders) | DONE (wiring); not yet tested with a live MCP server | cli.go |
| A5 | Profile lifecycle: list / show / create / edit / remove / use; --profile per request; default persists; no hand-editing | DONE | TestProfileLifecycle |
| A6 | Profile holds endpoint, model, credential NAME, limits, tool defaults + disable list, MCP, skills, audit settings | DONE | config.go Profile |
| A7 | Ships a default profile and a named one (devin template) | DONE | seedConfig |
| A8 | Never stores or imports premium credentials; key_env rejects key-shaped values | DONE | TestKeyFromEnvNameNeverStored |
| A9 | Safe import of agent MCP/skills config | PARTIAL: by reference (--mcp-config path, --skills-dir). No automatic scrape of Devin/Claude/Codex configs yet | TODO |
| A10 | CLI settings override; documented precedence: flag > env (ASKX_PROFILE, ASKX_MODEL, ASKX_BASE_URL) > profile > built-in | DONE | TestProfileLifecycle (--model beats profile) |
| A11 | Small local/approved models are the default target (default profile = local OpenAI-compatible server) | DONE | seedConfig |
| A12 | Native tool calls via ToolNexus; structured fallback only if validated | DONE native; fallback: ToolNexus CreateLocalClient Format "functiongemma" exists, not wired (needs validation) | TODO |
| A13 | JSON by default: {status, answer} / {status, files} / {status, error}; one line on stdout; diagnostics on stderr | DONE | every test asserts exactly one JSON line |
| A14 | Never echo file content; -o writes the answer to a file and returns files | DONE | TestOutFile |
| A15 | Files changed by tools are reported as paths | DONE | TestToolWritesFile |
| A16 | No traces, chain-of-thought or token stats in the normal response; -v sends them to stderr | DONE | |
| A17 | No arbitrary truncation: max_tokens unset unless the profile/flag sets it; StopRecovery continues length-cut replies | DONE | |
| A18 | Meaningful exit codes | DONE | see section 4 |
| A19 | stdin and file input | DONE | TestStdinAndFileInput, TestStdinOnly |
| A20 | Optional session id / resume | DONE (ToolNexus FileConversationStore) | TestSessionResume |
| A21 | Own auditor, separate from the response, with a CLI | DONE | TestAuditCLI |
| A22 | Audit: no secrets, no content by default; content opt-in; retention configurable | DONE | TestAuditContentOptIn |
| A23 | Bounded loops, explicit permissions | DONE: max_turns (ToolNexus default 10); write/edit outside cwd denied and audited | TestMaxTurnsIncomplete, TestWriteOutsideCwdDenied |
| A24 | Reusable skill and embedded LLM help | DONE: askx skill, askx help (embedded) | assets/ |
| A25 | Tests against a mock local endpoint and the real ToolNexus | DONE: httptest OpenAI-compatible mock, real ToolNexus toolkit and loop | cli_test.go |
| A26 | No company data, no secrets, no private endpoints; repo local and private, no push | DONE | |

## 3. Response schema

    {"status":"ok","answer":"..."}
    {"status":"ok","files":["out/doc.md"]}
    {"status":"ok","answer":"renamed Foo to Bar","files":["src/foo.go"]}   tools changed files and the model said one line
    {"status":"error","error":"..."}                                       may also carry files already changed
    "session":"ID" is echoed only when --session was passed.

## 4. Exit codes

0 ok · 1 model, endpoint or tool runtime error · 2 usage (bad flag, no input) · 3 config/profile (missing profile, missing
base_url/model, key env not set, bad MCP path) · 4 a limit stopped the run before an answer (max turns) · 5 file I/O.

## 5. Permissions (current policy)

- Tools on by default, as the brief requires. bash is on too, because the brief lists it as fundamental; a profile drops it
  with `askx profile edit NAME --disable-tool bash` (ToolNexus DisableTools).
- write / edit / notebook_edit outside the working directory are denied in a ToolNexus BeforeTool hook unless the profile sets
  allow_outside_cwd true. The denial goes back to the model as a tool error and into the audit as decision "deny".
- A tool that asks for human input (ToolNexus §10 pending) ends the run with an error: askx is non-interactive.
- Open question for the owner: should bash default to off for the "default" profile? Today it is on.

## 6. Auditor design (as built)

- One JSONL record per request at $ASKX_HOME/audit/YYYY-MM-DD.jsonl (0600, dir 0700), written after the response is decided.
- Fields: ts, request_id, session_id, profile, model, endpoint (scheme://host only, never path or query), tools_enabled,
  duration_ms, status, exit, turns, usage (token counts), tool_calls [{name, ok, decision allow|deny, reason, path, error
  first line}], files, error. prompt/answer only when the profile sets audit.log_content.
- Tool arguments and tool output are never recorded, only the path argument. Keys are never in process args, config or audit.
- Retention: audit.retention_days prunes older day files on each write. audit.disabled turns it off per profile.
- CLI: askx audit list [-n N], askx audit show REQUEST_ID|SESSION_ID, askx audit path.
- Built on ToolNexus Hooks.BeforeTool / AfterTool and RunResult (Usage, Turns, Status). ToolNexus has no persistent audit log of
  its own (see TOOLNEXUS-NOTES.md); OnMetric is a candidate for timings per LLM call later.

## 7. Configuration

$ASKX_HOME (default $XDG_CONFIG_HOME/askx or ~/.config/askx): config.json (0600), sessions/, audit/. Shape follows JevX:
{"default_profile": "...", "profiles": {NAME: {...}}}. JevX stores headers with $VAR references; askx stores only key_env.
Credentials: run under sec, e.g. `sec run MY_KEY -- askx -p hosted "..."`.

## 8. Not yet done (step 3+)

- Auto-import of Devin / Claude / Codex MCP and skills config (never their model credentials).
- functiongemma structured fallback for local models without native tool calls (ToolNexus CreateLocalClient).
- Anthropic-style profile tested only through ToolNexus; askx tests cover the OpenAI-compatible path.
- Packaging/distribution like JevX (install script, release binaries). Today: go build ./cmd/askx.
- Session list/delete commands (ToolNexus FileConversationStore has List/Delete).
