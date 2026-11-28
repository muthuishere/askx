---
title: Compare
description: How askx compares to Unix LLM CLIs and vendor coding CLIs.
---

`askx` bridges two categories that normally do not overlap: Unix pipe LLM CLIs (`llm`, `mods`, `aichat`) and vendor-specific headless coding agents (`claude -p`, `codex exec`).

| Capability | askx | llm / mods / aichat | claude -p / codex exec |
|---|---|---|---|
| Single static Go binary (macOS / Linux / Windows) | <span class="win">Yes (CGO=0)</span> | Varies (Python / Go / Rust) | Vendor runtime |
| HTTP APIs + ACP agents + CLI subscriptions in one config | <span class="win">Yes</span> | HTTP APIs only | Single vendor |
| Host-owned tools, MCP & skills across all backends | <span class="win">Yes</span> | Partial / none | Agent-owned only |
| `--schema` JSON Schema validation + repair loop | <span class="win">All backends</span> | Some APIs only | Limited |
| Hard-stop policy denial (exit 6) + JSONL audit log | <span class="win">Yes</span> | No | Varies |
| Profile fallback chains + token/cost budgets | <span class="win">Yes</span> | No | No |
| Reusable subagent catalog & `SKILL.md` export | <span class="win">Yes</span> | No | No |
| Importable Go library API | <span class="win">Yes</span> | No | No |

## When to pick something else

- If you only want an interactive terminal chat UI with conversation history browsing, a TUI client like `aichat` or `claude` interactive mode is a better fit.
- `askx` is built for **repeatable, scripted, and agent-delegated completions** — where predictable exit codes, host-owned guardrails, structured schemas, and backend portability matter most.
