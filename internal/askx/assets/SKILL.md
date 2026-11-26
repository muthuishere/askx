---
name: askx
description: Delegate a generation, summarization or transformation to a small local/approved completion model through the askx CLI, and get compact JSON back. Trigger: summarize this file cheaply, generate this file with the local model, transform this text, ask the small model.
---

# askx

askx sends ONE request to the profile's completion endpoint and prints ONE JSON line.

## Call it

    askx "summarize in 3 bullets" -f notes.md
    cat log.txt | askx "what failed?"
    askx "write a README for this package" -f main.go -o README.md     # -> {"status":"ok","files":["README.md"]}
    askx "rename Foo to Bar in src/foo.go"                             # tools edit the file -> files
    askx --no-tools "translate to French: ..."                         # completion only
    askx -p devin "..."   askx --session s1 "..."   askx --session s1 "and then?"

## Read the result

- status "ok": use answer, or files (paths only; read the file yourself if needed).
- status "error": error is one actionable line. Exit code: 1 model/tool, 2 usage, 3 config, 4 limit, 5 I/O.
- Never parse stderr; it is diagnostics only.

## Profiles

    askx profile list | show [NAME] | use NAME
    askx profile create NAME --base-url URL --model M [--key-env ENV_NAME] [--mcp-config mcp.json] [--skills-dir DIR]
    askx profile edit NAME --max-turns 6

Keys: only the env var NAME is stored. Run under sec: sec run ENV_NAME -- askx ...

## Audit

    askx audit list -n 5      askx audit show REQUEST_ID
Records ids, profile, model, timing, tool calls with decisions, changed files, errors. No content unless the profile sets --audit-content true.
