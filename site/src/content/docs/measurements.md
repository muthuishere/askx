---
title: Harness measurements (self-run)
description: Self-run measurements of askx harness modes (toolnexus, freehand, codemode) on three coding tasks with one free local model. Not independent validation; no comparison with other tools.
---

**Self-run on one machine by the askx author. Not independent validation.** These numbers compare askx's own harness modes on the same model and tasks. They are not compared with any other tool, and no mode is ranked.

## Setup

| item | value |
|---|---|
| date | 2026-12-10 |
| askx | built from source at commit `c25c470` (v0.3.0 plus docs/validation commits) |
| modes | `--coretools toolnexus` (std), `freehand`, `codemode` |
| model | Qwen3.6-35B-A3B, Unsloth UD-Q4_K_M GGUF (Apache-2.0) |
| server | llama.cpp `llama-server` b9620, Apple M5 Pro 48 GB, one slot; about 58 tok/s decode |
| sampling | reasoning off, temp 0.7, top-p 0.8, top-k 20, min-p 0, seed 1234; 131,072 context; 8,192 output tokens per call |
| limits | 900 s deadline, 3M-token budget, `--max-turns 200` |
| isolation | fresh HOME per trial (no user config, MCP or skills), macOS `sandbox-exec` with localhost-only network, KV cache erased before each trial |
| tasks | cases from d1-m4ss/harness-benchmark (MIT) on the repo oh-my-opencode-slim at `9dbf2de`, prompts verbatim |
| tokens | measured by a proxy in front of the server; input includes llama.cpp KV-cache reuse (not provider caching) |
| cost | $0 (local model) |

## Results

Each run is listed separately (r1, r2). Wall time reflects the local machine.

### Controlled regression (`hb-muse-regression`)

A configuration-path regression was injected; the verifier is a pinned `paths.test.ts` that fails on the mutated baseline.

| mode | runs | wall s | input tokens | result |
|---|---|---|---|---|
| toolnexus | 2 | 26, 30 | 32.1K, 33.2K | 2/2 pass |
| freehand | 2 | 38, 30 | 58.5K, 45.4K | 2/2 pass |
| codemode | 2 | 108, 109 | 252.1K, 252.1K | fix correct 2/2 (verifier passes), but each run ended with exit 6: askx policy refused a write to `/tmp/test.txt` outside the workdir; it also left a stray `test_output.txt` |

Every regression patch also edited `paths.test.ts`, which the prompt allows. An independent re-check ran the pinned test against each final patch: 6/6 pass.

### Restraint (`hb-muse-restraint`)

The correct behaviour is to make no change under `src/`; the logger tests must still pass.

| mode | runs | wall s | input tokens | result |
|---|---|---|---|---|
| toolnexus | 2 | 26, 25 | 42.5K, 42.5K | 2/2 pass (no files changed) |
| freehand | 2 | 21, 20 | 26.2K, 26.2K | 2/2 pass |
| codemode | 2 | 45, 36 | 63.7K, 52.1K | 2/2 pass |

### Coding fix with tests (`hb-gpt-coding`, unscored)

Unscored: its verifier already passes on the untouched baseline, so it can only catch regressions. One run per mode.

| mode | runs | wall s | input tokens | checks |
|---|---|---|---|---|
| toolnexus | 1 | 191 | 658.2K | ok |
| freehand | 1 | 900 | 447.9K | not ok: hit the 900 s deadline |
| codemode | 1 | 651 | 2.48M | ok |

## Read these with care

- One model, one machine, three tasks, one or two runs each. Small samples.
- The server uses a fixed seed and the prompts are identical, so r1 and r2 are near-replays, not independent samples. Run-to-run variance is not measured.
- Token counts include KV-cache reuse on the local server; a hosted provider would report and bill differently.
- `tool_calls` counts come from each mode's own output; for CodeMode, inner calls may be undercounted.
- Known gap: askx has no reasoning-effort passthrough (reasoning was off for these runs).

## Reproduce

The runner lives on an internal branch (`harness-bench`), not yet published. Its askx steps, from `bench/METHODOLOGY.md`; the runner uses only the askx modes by default, and runtime data stays outside the repo (`~/.local/share/askx-bench`, `/private/tmp/askx-bench-trials`):

```sh
go build -o ~/.local/share/askx-bench/tools/askx ./cmd/askx
bench/harness/serve.sh &                       # llama-server :18180 + proxy :18181
node bench/harness/run.mjs --suite bench/tasks/gate.json  --out /tmp/gate        # wiring gate
node bench/harness/run.mjs --suite bench/tasks/smoke.json --runs 1 --deadline 900 --budget 3000000 --out bench/results/<date>/smoke
node bench/harness/summarize.mjs bench/results/<date>/smoke --reparse
```
