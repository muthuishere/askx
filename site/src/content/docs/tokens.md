---
title: Tokens, timing and cost
description: How askx reports input, output, cached and total tokens, wall time and cost; which backends report them; real --full output from a free local model.
---

Add `--full` (or `--stream-json`) to any call to see what the run used. Real run on 2026-12-10 with the askx v0.3.0 release binary and a free local model: Qwen3.6-35B-A3B (UD-Q4_K_M GGUF) on llama.cpp `llama-server` b9620, reasoning off. Your numbers will differ.

```bash
askx -p qwen-local --full --coretools toolnexus "How many lines are in notes.txt? Use a tool, then answer with just the number."
```
```json
{"status":"ok","answer":"3","profile":"qwen-local","model":"qwen3.6-35b-a3b","turns":2,"duration_ms":2020,"usage":{"promptTokens":3465,"completionTokens":33,"totalTokens":3498,"cacheReadTokens":1738},"tool_calls":[{"name":"bash","ok":true,"decision":"allow","command":"wc -l \u003c notes.txt"}]}
```

## Reading the fields

| field | meaning |
|---|---|
| `usage.promptTokens` | input tokens, **summed over every model call in the run** (here 2 turns). On `openai`-style backends this already **includes** cached tokens. |
| `usage.completionTokens` | output tokens, summed |
| `usage.totalTokens` | prompt + completion |
| `usage.cacheReadTokens` | input tokens served from the provider's prompt cache (llama.cpp: KV-cache reuse). Omitted when 0 or not reported. |
| `usage.cacheWriteTokens` | tokens written to the cache (Anthropic only). Omitted when 0. |
| `turns` | model round trips |
| `duration_ms` | wall time of the whole run, measured by askx |
| `cost_usd` | only when the profile has prices (see below) |
| `tool_calls` | every tool call with its policy decision |

**Anthropic is different:** its `promptTokens` *excludes* cache reads and writes, so the context actually sent is `promptTokens + cacheReadTokens + cacheWriteTokens`. On `openai` style, do not add `cacheReadTokens` again.

**Not reported:** reasoning/thinking tokens are not broken out separately; they are inside `completionTokens` if the provider counts them there.

## Which backends report tokens

| backend | tokens |
|---|---|
| `openai` style: OpenAI, OpenRouter, Ollama, vLLM, llama.cpp `llama-server`, other compatible servers | as reported by the server (llama.cpp also reports cached tokens) |
| `anthropic` style | as reported by the API, including cache reads/writes |
| native Devin (`devin-cli-grpc`, model `swe-2-1-medium`) | **not available**: always `0` |
| agent CLIs (`codex-cli`, `claude-cli`, ...) | **not available**: always `0` |
| ACP agents (`opencode-acp`, `devin-cli-acp`, ...) | **not available**: always `0` |

A `0` means "not reported", not "free". Native Devin, same prompt:

```json
{"status":"ok","answer":"3","profile":"devin-cli-grpc","model":"swe-2-1-medium","turns":2,"duration_ms":7577,"usage":{"promptTokens":0,"completionTokens":0,"totalTokens":0},"tool_calls":[{"name":"bash","ok":true,"decision":"allow","command":"wc -l notes.txt"}]}
```

## Sessions: usage is per call

With `--session`, each call reports its own usage, including the replayed history:

```bash
askx -p qwen-local --full --no-tools --session demo "Remember the codeword pelican. Reply with ok."
# ... "usage":{"promptTokens":83,"completionTokens":2,"totalTokens":85,"cacheReadTokens":59}
askx -p qwen-local --full --no-tools --session demo "What codeword did I give you? One word."
# {"status":"ok","answer":"pelican","session":"demo",...,"usage":{"promptTokens":106,"completionTokens":3,"totalTokens":109,"cacheReadTokens":59}}
```

## Cost

`cost_usd` appears **only** when the profile sets `cost_per_1m_in` and `cost_per_1m_out`. askx does not know any provider's prices; it computes `promptTokens × in + completionTokens × out` per million, with no cache discount. It is an estimate from your numbers.

```bash
# example prices only; a local model costs nothing
askx profile create qwen-priced --style openai --base-url http://127.0.0.1:18180/v1 \
  --model qwen3.6-35b-a3b --cost-per-1m-in 0.10 --cost-per-1m-out 0.40
askx -p qwen-priced --full --no-tools "Reply with exactly the word: ok"
```
```json
{"status":"ok","answer":"ok","profile":"qwen-priced","model":"qwen3.6-35b-a3b","turns":1,"duration_ms":224,"usage":{"promptTokens":78,"completionTokens":2,"totalTokens":80,"cacheReadTokens":59},"cost_usd":0.0000086}
```

(78 × 0.10 + 2 × 0.40) / 1,000,000 = 0.0000086.

## Budgets

`--max-tokens-budget N` / `--max-cost USD` (or `max_tokens_budget` / `max_cost` per profile) stop a multi-turn run once the running total passes the limit: exit `4`, `reason: budget_exceeded`, usage so far kept. Budgets cannot apply to backends that report `0`.

```bash
askx -p qwen-local --full --max-tokens-budget 1000 "List every file here with a tool, then read each one, then summarize them."
# exit 4
```
```json
{"status":"error","error":"budget exceeded: 1733 tokens \u003e max_tokens_budget 1000 (stopped after 1 turn(s))","profile":"qwen-local","model":"qwen3.6-35b-a3b","turns":1,"duration_ms":899,"usage":{"promptTokens":1706,"completionTokens":27,"totalTokens":1733},"reason":"budget_exceeded"}
```

## Totals over time

Every request's usage and cost also goes to the JSONL audit log (`askx audit list`, `$ASKX_HOME/audit/YYYY-MM-DD.jsonl`). See [Output, streaming and audit](../output/).

## Hosted API examples

Earlier runs on 2026-12-10 against hosted APIs, for the field shapes: OpenRouter `openai/gpt-4o-mini` returned `{"promptTokens":72,"completionTokens":1,"totalTokens":73}`; the Anthropic API with `claude-haiku-5-5` returned `{"promptTokens":93,"completionTokens":4,"totalTokens":97}` for the same one-word prompt.
