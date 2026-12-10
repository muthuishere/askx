---
title: Automation and scripting
description: "Use askx from scripts and CI: exit codes, JSON output, piping, templates, fallbacks, the warm daemon and subagent export."
---

askx is built to be called by scripts and other agents: one request in, one answer and an exit code out.

## Exit codes

| exit | meaning |
|---|---|
| `0` | success |
| `1` | model, endpoint, tool or schema validation error |
| `2` | usage: invalid flags, empty input |
| `3` | profile, template, fallback cycle or config error |
| `4` | stopped by a limit: `--max-turns`, token or cost budget |
| `5` | file I/O reading input or writing `-o` |
| `6` | the permission policy denied a tool call (run stopped; never falls back) |

```bash
out=$(askx -p qwen-local --json "Summarize the failure" -f build.log) || echo "askx failed with exit $?"
```

## Input

Template body, prompt words, `-f FILE` (repeatable) and piped stdin are joined in that order.

```bash
git diff | askx -p codex-cli "write a one-line commit message"
askx -p qwen-local "summarize in 3 bullets" -f README.md -o SUMMARY.md
```

## Named templates

`$ASKX_HOME/templates/NAME.md` with optional YAML frontmatter (`profile`, `schema`, `tools`, `system`, `max_turns`); run with `askx -t NAME`. Explicit flags win over the frontmatter.

```markdown
---
profile: qwen-local
schema: '{"type":"object","properties":{"issues":{"type":"array"}},"required":["issues"]}'
tools: false
---
Review the attached diff strictly for data races, deadlocks and leaked goroutines.
```

## Fallbacks

`fallback: [p2, p3]` (or `--fallback p2,p3`) moves to the next profile on connection errors, timeouts, HTTP 429/5xx or adapter errors. Real run: a profile pointing at a closed port, falling back to the local model:

```bash
askx profile create flaky --style openai --base-url http://127.0.0.1:9/v1 --model none --fallback qwen-local
askx -p flaky --full --no-tools "Reply with exactly the word: ok"
```
```json
{"status":"ok","answer":"ok","profile":"qwen-local","model":"qwen3.6-35b-a3b","turns":1,"duration_ms":182,"usage":{"promptTokens":78,"completionTokens":2,"totalTokens":80,"cacheReadTokens":59},"fallback_attempts":[{"profile":"flaky","model":"none","error":"Post \"http://127.0.0.1:9/v1/chat/completions\": dial tcp 127.0.0.1:9: connect: connection refused"}]}
```

Never falls back on policy denial (6), usage (2), config (3) or I/O (5). Unknown or circular targets fail with exit `3` before any call.

## Warm daemon

`askx warm start [--ttl 10m]` keeps ACP and stream-json CLI sessions warm across separate calls (`0600` Unix socket on macOS/Linux, authenticated loopback TCP on Windows). `askx warm status`, `askx warm stop`. Without it, askx spawns a fresh session per call.

## Use askx from another agent

`askx install` installs the askx skill into detected coding agents; `askx install --subagents` exports annotated profiles as subagent skills. See [Reusable subagent skills](../subagents/).
