---
title: Output, token usage and cost
description: askx output formats, the --full JSON with token usage and cost, budgets, streaming events and the audit log, with real examples.
---

Examples on this page are real runs of askx v0.3.0 (2026-12-10). Your token counts, timings and answers will differ.

## Output formats

| flag | output |
|---|---|
| (none) | the answer as plain text; errors on stderr, the exit code decides |
| `--json` | one JSON line: `{"status":"ok","answer":"..."}` (plus `data` with `--schema`) |
| `--full` | `--json` plus `profile`, `model`, `turns`, `duration_ms`, `usage`, `cost_usd`, `reason`, `tool_calls`, `fallback_attempts` |
| `--stream` | answer text as it arrives (no ANSI escapes) |
| `--stream-json` | NDJSON events: `text`, `tool_call`, `tool_result`, `denied`, then `done` or `error` |
| `-o FILE` | write the answer to a file |

## Token usage with `--full`

An OpenAI-compatible API (OpenRouter here):

```bash
askx profile create openrouter --style openai --base-url https://openrouter.ai/api/v1 \
  --model openai/gpt-4o-mini --key-env OPENROUTER_API_KEY
askx -p openrouter --full --no-tools "Reply with exactly the word: ok"
```
```json
{"status":"ok","answer":"ok","profile":"openrouter","model":"openai/gpt-4o-mini","turns":1,"duration_ms":1273,"usage":{"promptTokens":72,"completionTokens":1,"totalTokens":73}}
```

The Anthropic Messages API, with a tool call (usage is summed over all turns):

```bash
askx profile create claude-api --style anthropic --base-url https://api.anthropic.com \
  --model claude-haiku-5-5 --key-env ANTHROPIC_API_KEY
askx -p claude-api --full "How many files are in the current directory? Use a tool, then answer with just the number."
```
```json
{"status":"ok","answer":"80","profile":"claude-api","model":"claude-haiku-5-5","turns":2,"duration_ms":2115,"usage":{"promptTokens":4741,"completionTokens":96,"totalTokens":4837},"tool_calls":[{"name":"bash","ok":true,"decision":"allow","command":"find . -maxdepth 1 -type f | wc -l"}]}
```

## Which backends report tokens

| backend | tokens in `usage` |
|---|---|
| `openai` style (OpenAI, OpenRouter, Ollama, vLLM, other compatible servers) | reported by the server |
| `anthropic` style | reported by the API |
| agent CLIs (`claude-cli`, `codex-cli`, ...) | `0`: the CLI does not pass usage back to askx |
| ACP agents (`opencode-acp`, `devin-cli-acp`, ...) | `0` |
| native Devin (`devin-cli-grpc`) | `0`: not available |

A zero means "not reported", not "free". Budgets never trip on backends that report zero.

## Cost

`cost_usd` appears when the profile has prices per million tokens. You set the prices; askx does not look them up.

```bash
askx profile edit openrouter --cost-per-1m-in 0.15 --cost-per-1m-out 0.60   # your provider's prices
askx -p openrouter --full --no-tools "Reply with exactly the word: ok"
```
```json
{"status":"ok","answer":"ok","profile":"openrouter","model":"openai/gpt-4o-mini","turns":1,"duration_ms":982,"usage":{"promptTokens":72,"completionTokens":1,"totalTokens":73},"cost_usd":0.0000114}
```

## Budgets

`--max-tokens-budget N` and `--max-cost USD` (or `max_tokens_budget` / `max_cost` in the profile) stop a multi-turn run once the running total passes the limit. The run exits `4` with `reason: budget_exceeded`, and the usage so far is kept:

```bash
askx -p openrouter --full --max-tokens-budget 200 "List the files here with a tool, then read out.txt, then summarize."
# exit 4
```
```json
{"status":"error","error":"budget exceeded: 833 tokens > max_tokens_budget 200 (stopped after 1 turn(s))","profile":"openrouter","model":"openai/gpt-4o-mini","turns":1,"duration_ms":1335,"usage":{"promptTokens":790,"completionTokens":43,"totalTokens":833},"reason":"budget_exceeded"}
```

`--max-turns N` limits the number of model turns (also exit `4`).

## Streaming events

```bash
askx -p openrouter --stream-json --no-tools "Reply with exactly the word: ok"
```
```json
{"type":"text","delta":"ok"}
{"type":"done","status":"ok","answer":"ok","profile":"openrouter","model":"openai/gpt-4o-mini","turns":1,"duration_ms":927,"usage":{"promptTokens":72,"completionTokens":1,"totalTokens":73},"exit_code":0}
```

Streaming works for `openai`, `anthropic` and `acp` profiles; one-shot `cli` profiles refuse `--stream` with exit `3`.

## Audit log

Every request appends one JSON line to `$ASKX_HOME/audit/YYYY-MM-DD.jsonl`: profile, model, endpoint host, timing, status, exit, turns, usage, cost, tool calls (allowed or denied, with secrets redacted) and fallback attempts. Prompts and answers are recorded only with `--audit-content true`.

```bash
askx audit list -n 1
```
```json
{"records":[{"ts":"2026-12-10T06:50:54Z","request_id":"dfacf976a00eac69","profile":"openrouter","model":"openai/gpt-4o-mini","endpoint":"https://openrouter.ai","tools_enabled":false,"duration_ms":927,"status":"ok","exit":0,"turns":1,"usage":{"completionTokens":1,"promptTokens":72,"totalTokens":73},"cost_usd":0.0000114}],"status":"ok"}
```

`askx audit show ID` shows one request or session; `askx audit path` prints the folder.
