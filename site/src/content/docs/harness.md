---
title: Harness modes
description: The five askx harness modes (toolnexus, freehand, codemode, raw, native), what the model is given in each, how to select them, and the same task run in every mode.
---

A harness is what the model works with: the tools it is offered, the system prompt around them, and who executes the tool calls. askx lets you pick it **per call**, independently of the model.

## Select a mode

| where | how | precedence |
|---|---|---|
| one call | `askx --coretools MODE ...` | highest |
| a profile | `coretools: MODE` in `profiles.yaml`, or `askx profile create/edit NAME --coretools MODE` | used when no flag is given |
| Go library | `askx.Request{CoreTools: "MODE"}` | same as the flag |
| default | `toolnexus` | |

`--no-tools` is the same as `raw`. The three tool harnesses come from ToolNexus Go v0.32.0. askx runs their tools itself, so they work with **every** backend style (HTTP APIs, ACP agents, agent CLIs) and askx policy, budgets and the audit log apply.

## What the model is given

Captured from the requests askx v0.3.0 sent to the model for the same prompt (2026-12-10):

| mode | tools offered to the model | system prompt | who runs the tools | askx policy and audit |
|---|---|---|---|---|
| `toolnexus` (standard, default) | `bash`, `read`, `write`, `edit`, `grep`, `glob`, `webfetch`, `question`, `apply_patch`, `todowrite`, plus your MCP tools and skills | short (250 chars) | askx | yes |
| `freehand` | the same 10 tools plus `history` (the model can prune its own context) | longer (579 chars) freehand instructions | askx | yes |
| `codemode` | `REPL` and `Poll`: the model writes JavaScript that calls the tools (`ops.name(args)`, `print()`); needs node 18+ or bun | 740 chars | askx (inner calls are listed in `tool_calls`) | yes |
| `raw` | none | short | nobody | n/a |
| `native` | the external CLI's own (`cli` styles only) | the CLI's | the external CLI | **no** |

Note: in v0.3.0 `freehand` offers the full standard toolset plus `history`, not a bash-only toolset.

## The same task in every mode

Prompt: *"How many lines are in notes.txt? Use a tool, then answer with just the number."* (a 3-line file). Real run on 2026-12-10 with the askx v0.3.0 release binary and a free local model: Qwen3.6-35B-A3B (UD-Q4_K_M GGUF) on llama.cpp `llama-server` b9620, reasoning off. Your numbers will differ.

```bash
askx profile create qwen-local --style openai --base-url http://127.0.0.1:18180/v1 --model qwen3.6-35b-a3b
for m in toolnexus freehand codemode raw; do
  askx -p qwen-local --full --coretools $m "How many lines are in notes.txt? Use a tool, then answer with just the number."
done
```

| mode | answer | turns | prompt tokens | of which cached | completion tokens | tool calls |
|---|---|---|---|---|---|---|
| `toolnexus` | 3 | 2 | 3,465 | 1,738 | 33 | `bash: wc -l < notes.txt` |
| `freehand` | 3 | 2 | 3,709 | 1,789 | 33 | `bash: wc -l < notes.txt` |
| `codemode` | 3 | 2 | 1,875 | 948 | 43 | `REPL` → `bash: wc -l < notes.txt` |
| `raw` | describes the command instead of running it | 1 | 85 | 59 | 42 | none |

Raw `--full` output for the codemode run:

```json
{"status":"ok","answer":"3","profile":"qwen-local","model":"qwen3.6-35b-a3b","turns":2,"duration_ms":1764,"usage":{"promptTokens":1875,"completionTokens":43,"totalTokens":1918,"cacheReadTokens":948},"tool_calls":[{"name":"bash","ok":true,"decision":"allow","command":"wc -l \u003c notes.txt"},{"name":"REPL","ok":true,"decision":"allow"}]}
```

This is one small task on one model. It shows what each mode sends and reports; it is not a measurement of which mode is better. Larger self-run task results are on [Harness measurements](../measurements/).

## When to use each

- **`toolnexus`**: the default for everyday coding tasks; the most conventional tool set, works with weaker models.
- **`freehand`**: long sessions where the model should manage its own context with `history`.
- **`codemode`**: tasks with many dependent tool calls, loops, or large tool output the model should filter in code before reading.
- **`raw`**: analysis, classification, summaries, structured output with no tool use.
- **`native`**: when you want an external CLI to use its own tools, sandbox and memory instead of askx's.

## Native mode: check it on your CLI first

`native` hands the task to the external CLI and askx does not see its tool calls. In a v0.3.0 check (2026-12-10), `claude-cli` and `codex-cli` in `native` mode answered *without* reading the file ("no file tools are available"), while the same profiles in the default mode ran `wc -l` through askx and answered 3. Verify that your CLI preset actually gets its tools before relying on `native`.

## Errors

Invalid combinations fail before any model call with exit `3`: `native` on a non-cli style (`coretools native is only valid on cli styles`), an unknown mode, `freehand`/`codemode` on a style file with `tools: none`, `codemode` without node or bun. `askx doctor` lists the registered harnesses (`"harnesses":["codemode","freehand"]`).

## FreeHand the program is something else

Microsoft Research's [FreeHand](https://microsoft.github.io/FreeHand/) is a separate agent that askx can drive as an ACP backend (`freehand-acp`). There FreeHand runs bash itself and askx policy does not see it. `--coretools freehand` is the ToolNexus harness, where askx runs the tools.
