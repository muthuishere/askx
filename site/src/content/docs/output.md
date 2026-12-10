---
title: Output, streaming and audit
description: askx output formats (text, --json, --full, --stream, --stream-json), streaming events and the JSONL audit log, with real output.
---

Real run on 2026-12-10 with the askx v0.3.0 release binary and a free local model: Qwen3.6-35B-A3B (UD-Q4_K_M GGUF) on llama.cpp `llama-server` b9620, reasoning off. Your numbers will differ.

## Output formats

| flag | output |
|---|---|
| (none) | the answer as plain text; errors on stderr, the exit code decides |
| `--json` | one JSON line: `{"status":"ok","answer":"..."}` (plus `data` with `--schema`, `session` with `--session`) |
| `--full` | `--json` plus `profile`, `model`, `turns`, `duration_ms`, `usage`, `cost_usd`, `reason`, `tool_calls`, `fallback_attempts` ([how to read them](../tokens/)) |
| `--stream` | answer text as it arrives, no ANSI escapes |
| `--stream-json` | NDJSON events: `text`, `tool_call`, `tool_result`, `denied`, then `done` or `error` |
| `-o FILE` | write the answer to a file (`{"status":"ok","files":["FILE"]}` in JSON mode) |

```bash
askx -p qwen-local "Reply with exactly the word: ok"
# ok
askx -p qwen-local --full --no-tools "Reply with exactly the word: ok"
# {"status":"ok","answer":"ok","profile":"qwen-local","model":"qwen3.6-35b-a3b","turns":1,"duration_ms":285,"usage":{"promptTokens":78,"completionTokens":2,"totalTokens":80}}
```

## Streaming

```bash
askx -p qwen-local --stream-json --no-tools "Reply with exactly the word: ok"
```
```json
{"type":"text","delta":"ok"}
{"type":"done","status":"ok","answer":"ok","profile":"qwen-local","model":"qwen3.6-35b-a3b","turns":1,"duration_ms":285,"usage":{"promptTokens":78,"completionTokens":2,"totalTokens":80},"exit_code":0}
```

Streaming works on `openai`, `anthropic` and `acp` profiles. One-shot `cli` profiles refuse it with exit `3`:

```text
askx: profile "claude-cli" uses style "cli", which cannot stream; omit --stream/--stream-json or use an openai, anthropic, or acp profile
```

## Audit log

Every request appends one JSON line to `$ASKX_HOME/audit/YYYY-MM-DD.jsonl`: profile, model, endpoint host, timing, status, exit code, turns, usage, cost, tool calls (allowed or denied, secrets redacted) and fallback attempts. Prompts and answers are recorded only with `--audit-content true`. Partial usage is kept when a run aborts.

```bash
askx audit list -n 1      # also: askx audit show ID, askx audit path
```
```json
{"records":[{"ts":"2026-12-10T06:50:54Z","request_id":"dfacf976a00eac69","profile":"openrouter","model":"openai/gpt-4o-mini","endpoint":"https://openrouter.ai","tools_enabled":false,"duration_ms":927,"status":"ok","exit":0,"turns":1,"usage":{"completionTokens":1,"promptTokens":72,"totalTokens":73},"cost_usd":0.0000114}],"status":"ok"}
```

Retention: `--audit-retention-days N` per profile; `--audit off` disables it.
