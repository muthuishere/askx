---
title: Harness modes
description: Standard (ToolNexus), Freehand and CodeMode tool harnesses in askx, plus raw and native, and when to choose each.
---

A harness is what the model is given to act with: the tool list, how tool calls are expressed, and who manages the context. In askx it is a per-profile setting (`coretools:`) that you can override per call with `--coretools MODE`. The flag wins.

All three tool harnesses come from the released **ToolNexus Go v0.32.0**; askx does not reimplement them. Because askx runs the tools itself, the modes work with every backend style, including `cli` and `acp` profiles, and askx policy, permissions, budgets and audit apply to all of them.

| mode | what the model gets | choose it when |
|---|---|---|
| `toolnexus` (standard, default) | the normal toolkit: `read`, `write`, `edit`, `bash`, `grep`, `glob`, plus MCP servers and skills | everyday tasks; the safest default; works with weaker models |
| `freehand` | one `bash` tool plus a history-prune tool; MCP and skills stay callable; the model manages its own context | shell-centric work and long sessions on strong models |
| `codemode` | one REPL tool: the model writes JavaScript (`ops.name(args)`, `print()`) that calls the tools; needs node 18+ or bun | many dependent tool calls in one turn, loops, filtering large tool output before it reaches the model |
| `raw` | no tools (same as `--no-tools`) | pure analysis, classification, summaries |
| `native` | the external CLI's own agent and tools (`cli` styles only) | you want Codex, Claude or Devin to do the work their own way |

## Examples

```bash
askx -p claude-cli --coretools freehand "Use bash to count the files in the current directory."
askx -p claude-cli --coretools codemode --with-mcp mcp.json "call every tool and summarize"
askx -p codex-cli  --coretools raw "classify this log line" -f line.txt

# make it the profile default
askx profile create reviewer --style codex-cli --coretools freehand
```

## What is and is not covered

- With `toolnexus`, `freehand` and `codemode`, every tool call goes through askx's hooks: workdir confinement, the destructive-command deny list (exit `6`), budgets and the JSONL audit.
- With `native`, the external program runs its own tools, sandbox and memory. **askx policy and audit do not see those calls.** `askx doctor` warns about native profiles.
- The deny list is not a sandbox. Use `--no-bash` or a container for untrusted work.
- Invalid combinations fail before any model call with a config error (exit `3`): `native` on a non-cli style, an unknown mode, `freehand`/`codemode` on a style file with `tools: none`, `codemode` without node or bun.

## Not to be confused with FreeHand the backend

Microsoft Research's [FreeHand](https://microsoft.github.io/FreeHand/) is a separate program. askx can also *drive* it as an ACP backend (`freehand-acp` profile). In that setup FreeHand runs bash itself, so askx policy does not see the tool calls. The `--coretools freehand` mode above is the ToolNexus harness, where askx does run the tools.

## Seeing what a mode did

`askx --full` lists every tool call the harness made (`tool_calls`) and the token usage per run, so you can see what each mode did on your own tasks. See [Output, token usage and cost](../output/).
