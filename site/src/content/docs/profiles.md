---
title: Providers and models
description: Choose the LLM behind each askx call - OpenAI-compatible APIs, local servers (Ollama, llama.cpp, vLLM), the Anthropic API, native Devin, ACP agents and agent CLIs - and configure them in profiles.yaml.
---

`askx` reads its configuration from `~/.config/askx/profiles.yaml` (override with `ASKX_HOME` or `--config`). The file is written with mode `0600`.

`${VAR}` values expand in order from process environment → `$ASKX_HOME/.env` → `~/.env`. Common `wfnexus` aliases (`kind`, `endpoint`, `permissionMode`) are accepted alongside native keys.

## Choosing a model or provider

Every call names a profile with `-p NAME`. A profile is one of:

| kind | examples | how askx talks to it |
|---|---|---|
| HTTP API | OpenAI, OpenRouter, Ollama, vLLM, any OpenAI-compatible server; Anthropic Messages API | `style: openai` / `style: anthropic` through ToolNexus; askx runs the tools |
| Native Devin | `devin-cli-grpc` | Devin's own backend in-process, with the credentials `devin /login` stored |
| ACP agent | `devin-cli-acp`, `opencode-acp`, `freehand-acp`, `grok-acp` | warm JSON-RPC session over stdio |
| Agent CLI | `claude-cli`, `codex-cli` (`codex exec`), `copilot-cli`, `gemini-cli`, `devin-cli`, or your own command | one subprocess per call |
| Jev endpoint | `type: jev` | only for `askx jev` ([JevX](../jevx/)) |

`askx init` and `askx profile sync` create profiles for the agent CLIs they find (marked `managed: auto`; `sync --prune` removes only those). `askx models PROFILE` lists model IDs where the backend can report them.

### Built-in style names

`devin-grpc`, `devin-acp`, `devin-cli`, `claude-acp`, `claude-cli`, `copilot-acp`, `copilot-cli`, `opencode-acp`, `freehand-acp`, `codex-cli`, `gemini-cli`, `openai`, `anthropic`. The older spellings (`devin`, `acp` + `preset`, `cli` + `preset`) remain as aliases. Your own connection files go in `$ASKX_HOME/styles/*.yaml`.

### Other per-profile settings

- `coretools:` the default harness ([Harness modes](../harness/)).
- `soul:` a markdown file used as the system prompt (`souls/reviewer.md`).
- `key_env:` the name of the environment variable holding the key. `askx init` only ever writes names. (`token:` also accepts a raw value or a `${VAR}` reference; a raw value is stored in the `0600` file.)

### A free local model

Any OpenAI-compatible local server works: Ollama (`http://127.0.0.1:11434/v1`), llama.cpp `llama-server`, vLLM. Real run against llama.cpp:

```bash
llama-server -m Qwen3.6-35B-A3B-UD-Q4_K_M.gguf --alias qwen3.6-35b-a3b --port 18180 --jinja   # your model file
askx profile create qwen-local --style openai --base-url http://127.0.0.1:18180/v1 --model qwen3.6-35b-a3b
askx models qwen-local
# {"count":1,"current":"qwen3.6-35b-a3b","models":[{"id":"qwen3.6-35b-a3b"}],"profile":"qwen-local","source":"http://127.0.0.1:18180/v1/models","status":"ok"}
askx -p qwen-local "Reply with exactly the word: ok"
# ok
```

### A hosted API

```bash
askx profile create claude-api --style anthropic --base-url https://api.anthropic.com \
  --model YOUR_MODEL_ID --key-env ANTHROPIC_API_KEY      # base_url is required
askx profile create openrouter --style openai --base-url https://openrouter.ai/api/v1 \
  --model openai/gpt-4o-mini --key-env OPENROUTER_API_KEY
```

Keys stay in the environment; `askx profile show` never prints a raw token. Token usage per backend: [Tokens, timing and cost](../tokens/).

### More examples

```bash
askx profile create local --style openai --base-url http://127.0.0.1:11434/v1 --model qwen3:4b
askx profile create reviewer --style codex-cli --coretools freehand --soul souls/reviewer.md
```

## Example `profiles.yaml`

```yaml
default_profile: ollama

profiles:
  ollama:
    endpoint: http://127.0.0.1:11434/v1
    style: openai
    model: qwen3.5:4b
    fallback: [claude-cli, devin-acp]
    mcp_config: ~/mcp.json
    skills_dirs: [~/skills]

  log-triage:
    endpoint: http://127.0.0.1:11434/v1
    style: openai
    model: qwen3.5:4b
    category: ops
    description: Triage build and test logs into root cause and fix
    when_to_use: When a CI or test log exceeds 200 lines and needs quick root-cause extraction
    tags: [logs, ci, cheap]

  claude-cli:
    style: cli
    preset: claude               # claude | devin | opencode | copilot | gemini, or custom command + args
    model: haiku
    mcp_config: ~/mcp.json       # host-owned tools, MCP & skills still apply
    skills_dirs: [~/skills]

  devin-acp:
    style: acp
    preset: devin                # warm JSON-RPC stdio session via ToolNexus LoadACP
    mode: bypass
    skills_dirs: [~/skills]

  hosted:
    endpoint: https://api.openai.com/v1
    style: openai
    model: gpt-4o-mini
    key_env: OPENAI_API_KEY      # env var NAME only; never store raw keys
    max_tokens_budget: 50000
    max_cost: 0.25
    cost_per_1m_in: 0.15
    cost_per_1m_out: 0.60
```

## Supported backend styles

| `style` | What it talks to | Notes |
|---|---|---|
| `openai` | OpenAI, Ollama, vLLM, OpenRouter, LiteLLM, any OpenAI-compatible HTTP endpoint | Default style |
| `anthropic` | Anthropic Messages API | Supports streaming, tools, multimodal |
| `acp` | Agent Client Protocol (`devin acp`, `opencode acp`, or custom `command`) | Warm JSON-RPC stdio session via ToolNexus `LoadACP`; host tools/MCP/skills stay on the host |
| `cli` | `claude`, `devin`, `opencode`, `copilot`, `gemini`, or any custom `command` + `args` | Subprocess adapter; supports host tools, MCP, skills, and `--schema` |

## Fallback chains

Set `fallback: [backup1, backup2]` on any profile (or pass `--fallback a,b` on the CLI):

- Retries the next profile on connection errors, timeouts, HTTP 429/5xx, or provider credit/quota failures.
- **Never** fails over on policy denial (exit `6`) — a refused tool call hard-stops immediately.
- Validates cycles and missing profiles up front (exit `3`).
- Records `fallback_attempts` in JSON output and audit logs.

## Token & cost budgets

Set `max_tokens_budget`, `max_cost`, `cost_per_1m_in`, and `cost_per_1m_out` per profile, or override with `--max-tokens-budget` / `--max-cost`. Runs that exceed a budget stop cleanly with exit `4` while preserving partial `turns` and `usage` in the audit record.
