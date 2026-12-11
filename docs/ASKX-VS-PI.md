# AskX and pi: how they differ

pi (github.com/badlogic/pi-mono, `@earendil-works/pi-coding-agent`) is a minimal coding agent with an interactive TUI. AskX is headless only: one question in, one answer out, built for scripts, CI and other agents. This page compares what each product does, from pi's own docs (checked 2026-12-11). It is not a benchmark.

| | AskX | pi |
|---|---|---|
| Main use | headless CLI and Go library; no TUI | interactive TUI first; `-p` print, `--mode json`, RPC, TS SDK |
| Models | OpenAI-compatible and Anthropic APIs, native Devin, ACP agents (Devin, OpenCode, FreeHand, Grok), agent CLIs (Claude, Codex, Gemini, Copilot, OpenCode) as backends | Anthropic, OpenAI, Google, xAI, Groq, Cerebras, OpenRouter, any OpenAI-compatible endpoint |
| Harness choice | per call: `--coretools toolnexus` (standard tools), `freehand` (bash + history), `codemode` (model writes JS), `raw` (no tools), `native` (the CLI's own agent) | one harness: read, bash, edit, write (grep/find/ls optional), prompt under 1,000 tokens |
| Sessions | one conversation per folder, continued automatically when the last question was under 5 minutes ago; `--new` / `askx clear` restart; `--session ID` by hand; `--no-session`; a session moves between profiles and models | saved per folder; continue by hand with `-c`, `-r` picker, `--session`; `--no-session`; branching (`/tree`, `/fork`) in the TUI |
| Tokens in headless output | every answer: `tokens {input, output, cached, cache_write, total}` in JSON, one stderr line in text mode | `--mode json` events carry usage and cost; `-p` prints text only |
| MCP | yes, plus skills | no, by design (token cost); a community extension exists |
| Structured output | `--schema` validates the answer against a JSON Schema | not found |
| Budgets | `--max-tokens-budget`, `--max-cost` (exit 4) | not found |
| Permissions | policy per profile; denials exit 6; confined to the workdir by default | none ("YOLO"); use a sandbox |
| Audit | JSONL audit log per request | the session file and the JSON event stream |
| Fallbacks | profile fallback chains | not found |

## Where pi is ahead
- A small, fast interactive experience with session branching.
- A tiny default prompt and toolset.
- A package ecosystem: extensions, themes, prompt templates.

## Where AskX is different
- Headless by design: exit codes, JSON, schema, budgets, policy and audit for unattended runs.
- Bring any backend, including agent CLIs and ACP agents you already pay for, and switch the harness per call.
- Token counts on every answer without switching output modes.

## Known AskX gaps
- Agent-CLI backends (`style: cli`) report 0 tokens: the CLI's own usage output is not parsed yet.
- No TUI and no session branching.
