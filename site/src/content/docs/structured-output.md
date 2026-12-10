---
title: Structured output
description: Validate the model's answer against a JSON Schema with --schema; automatic repair retries; parsed data in --json output.
---

`--schema FILE|JSON` validates the final answer against a JSON Schema on every backend. If the answer is not valid JSON or misses required fields, askx asks the model to repair it (2 retries by default; `repairs: N` per profile, a negative value turns it off). In `--json` / `--full` output the parsed value is returned as `data`.

Real run on 2026-12-10 with the askx v0.3.0 release binary and a free local model: Qwen3.6-35B-A3B (UD-Q4_K_M GGUF) on llama.cpp `llama-server` b9620, reasoning off. Your numbers will differ.

```bash
askx -p qwen-local --json --no-tools \
  --schema '{"type":"object","properties":{"prime":{"type":"boolean"},"reason":{"type":"string"}},"required":["prime","reason"]}' \
  "Is 7 a prime number?"
```
```json
{"status":"ok","answer":"{\"prime\":true,\"reason\":\"7 has exactly two distinct positive divisors: 1 and itself.\"}","data":{"prime":true,"reason":"7 has exactly two distinct positive divisors: 1 and itself."}}
```

The same check passed through an agent CLI (`claude-cli`) on the same day:

```bash
askx -p claude-cli --json --no-tools --schema '{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}' "Is 7 a prime number? Reply as JSON with key ok."
# {"status":"ok","answer":"{\"ok\":true}","data":{"ok":true}}
```

- A schema file works too: `--schema schema.json`.
- Templates can carry a schema in their frontmatter (`schema:`), see [Automation](../automation/).
- Library: `Request.Schema` → `Result.Data`.
