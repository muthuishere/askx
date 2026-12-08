---
title: Where askx fits
description: What askx is for, what it does today, and its limits.
---

`askx` is an open-source (MIT) headless completion CLI and Go library by Muthuishere. One `profiles.yaml` selects the model or agent behind `-p NAME`; tools, MCP servers, skills, schemas, budgets and guardrails stay on the host.

## What it does today (tested)
- HTTP APIs (OpenAI-compatible, Anthropic), native Devin, ACP agents and coding CLIs behind one profile format.
- Tool harness per call: `--coretools toolnexus|freehand|codemode|raw|native` (ToolNexus v0.32.0).
- `askx profile sync` discovers installed CLIs (including `codex exec`) and writes profiles.
- Portable sessions shared by every profile, with `session show|rewind|drop|branch|backups|restore`.
- `--attach` for images and PDFs from a path, https URL, data URI, stdin or a base64 file.
- JSON Schema output with a repair loop, fallback chains, budgets, policy denial (exit 6), JSONL audit log.
- Importable Go API (`Ask`, `AskStream`).

## Honest limits
- Image input: not supported on native Devin, `claude-cli` or other text-only CLI adapters (explicit error, exit 3); `opencode-acp` currently rejects image blocks (upstream issue).
- OpenAI/Anthropic image parts are unit-tested, not live-tested. Windows binaries are built but not tested by the author.
- CodeMode needs node 18+ or bun. Token/cost figures are not available from native Devin.
- No benchmark or speed claims are made here; see `bench/README.md` for the one small run and its caveats.

## When to pick something else
- For an interactive chat UI or conversation browsing, use a TUI client or the vendor CLI's interactive mode.
- `askx` targets repeatable, scripted and agent-delegated completions with predictable exit codes.
