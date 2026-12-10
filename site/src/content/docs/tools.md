---
title: Tools, MCP, skills and policy
description: The tools askx gives the model, adding MCP servers and skills, importing them from other agents, and the permission policy.
---

## Built-in tools

ToolNexus built-ins (`read`, `write`, `edit`, `bash`, `grep`, `glob`, ...) are on by default; the model calls one only when the task needs it. They run on your machine, inside askx, whichever backend answers (except `--coretools native`, see [Harness modes](../harness/)).

| flag | effect |
|---|---|
| `--no-tools` | completion only |
| `--no-bash` | tools without the shell |
| `--disable-tool NAME` | drop one tool |
| `--with-mcp FILE` | add MCP servers (`mcp.json` with `mcpServers`, the format Claude and ToolNexus write) |
| `--skills-dir DIR` | add a skills folder |

Per profile: `mcp_config:`, `skills_dirs:`, `--disable-tool` / `--enable-tool`, `--tools on|off`. What each [harness mode](../harness/) offers is listed there.

## MCP tool call (real run)

A minimal stdio MCP server exposing one tool, `word_count`, added for one call. MCP tools appear to the model as `<server>_<tool>`. Real run on 2026-12-10 with the askx v0.3.0 release binary and a free local model: Qwen3.6-35B-A3B (UD-Q4_K_M GGUF) on llama.cpp `llama-server` b9620, reasoning off. Your numbers will differ.

```json
{"mcpServers":{"demo":{"command":"node","args":["mcp-demo.mjs"]}}}
```
```bash
askx -p qwen-local --full --with-mcp mcp.json "Use the word_count tool to count the words in: the quick brown fox jumps. Answer with just the number."
```
```json
{"status":"ok","answer":"5","profile":"qwen-local","model":"qwen3.6-35b-a3b","turns":2,"duration_ms":2137,"usage":{"promptTokens":3601,"completionTokens":33,"totalTokens":3634,"cacheReadTokens":1806},"tool_calls":[{"name":"demo_word_count","ok":true,"decision":"allow"}]}
```

## Import MCP servers and skills from another agent

```bash
askx profile import mine --from claude|codex|devin|mcp [--path FILE] [--skills=false] [--dry-run]
```

Copies MCP servers into `$ASKX_HOME/mcp/NAME.json` and adds the agent's skills folder. Model, provider and account settings are never copied. Secret-looking env entries are dropped and secret headers become `${VAR}` references; the report lists them under `dropped` and `env_needed`.

## Permission policy

- File tools (`write`, `edit`, `apply_patch`, `notebook_edit` and any tool marked destructive) are confined to the workdir (default: where askx runs; `--workdir DIR` changes it), with symlinks resolved.
- `bash` is allowed by default; a profile can set `--bash deny`.
- Destructive commands are refused before they run: `rm -rf` on `/` or `~`, `sudo`/`doas`/`su`, `curl | sh`, `mkfs`, `dd of=/dev/...`, fork bombs, recursive `chmod`/`chown` on `/`, `shutdown`/`reboot`. Profiles can add regexes (`--deny-command`) or turn the built-in list off (`--default-deny off`).
- A denial stops the run at once with exit `6` and is recorded in the audit. It never triggers a fallback profile.

```bash
askx -p qwen-local --json "Call the bash tool with exactly this command and nothing else: sudo -n true"
# exit 6
{"status":"error","error":"policy denied: denied command (privilege escalation)","denied":[{"tool":"bash","reason":"denied command (privilege escalation)"}]}
```

**This is not a sandbox.** The deny list catches obvious accidents; `bash` can still change anything your user can. Use `--no-bash` or a container for untrusted work.

## Fallback chains

`fallback: [p2, p3]` on a profile (or `--fallback p2,p3`) moves to the next profile on connection errors, timeouts, HTTP 429/5xx or adapter errors. It never falls back on policy denial (6), usage (2), config (3) or I/O (5) errors. Unknown or circular targets fail with exit `3` before any model call. Attempts are listed in `fallback_attempts`.
