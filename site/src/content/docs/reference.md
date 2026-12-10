---
title: CLI & exit codes
description: Subcommands, warm daemon, named templates, audit logs, and exit code contract.
---

## Subcommands

```text
askx [ask] [PROMPT...] [flags]
askx init [--force]
askx doctor
askx models [PROFILE]
askx catalog [--category CAT] [--json]
askx profile list | show | create | edit | sync [--prune] | import | remove | use
askx template list | show NAME | path
askx session list [--long] | show ID | rewind ID | drop ID | branch ID NEWID | backups ID | restore ID | delete ID | path
askx jev ask | is | pick | filter | rank | ...
askx warm start [--ttl 10m] | status | stop
askx audit list [-n N] | show ID | path
askx skill [--profile NAME | --template NAME] [--format skill|claude|codex|opencode]
askx install [--subagents] [--skills-only] [--dir DIR] [--agents-dir DIR]
askx uninstall [--subagents] [--dir DIR] [--agents-dir DIR]
askx help [TOPIC] | version
```

## Common run flags

| flag | does |
|---|---|
| `-p NAME` | profile to use (`askx profile list`) |
| `--model ID` | override the profile's model (`askx models PROFILE` lists IDs) |
| `--coretools MODE` | harness for this call: `toolnexus`, `freehand`, `codemode`, `raw`, `native` ([Harness modes](../harness/)) |
| `--session ID` | continue a conversation, on any profile ([Sessions](../sessions/)) |
| `-f FILE`, `--attach SRC` | add files, images, PDFs ([Attachments](../attachments/)) |
| `--schema FILE\|JSON` | validate the answer against a JSON Schema, with repair retries |
| `--json`, `--full`, `--stream`, `--stream-json` | output format |
| `--no-tools`, `--with-mcp FILE`, `--skills-dir DIR` | tools, MCP servers and skills |
| `--fallback a,b` | fallback profiles for this call |
| `--max-turns`, `--max-tokens-budget`, `--max-cost` | limits (exit `4`) |
| `-t NAME`, `-o FILE`, `-v` | template, write answer to a file, diagnostics on stderr |

`askx help` and `askx help TOPIC` (`output tools permissions profiles templates import audit warm exit`) print the full reference.

## Named templates (`-t NAME`)

Store reusable tasks in `~/.config/askx/templates/<name>.md` with optional YAML frontmatter:

```markdown
---
profile: claude-cli
category: review
description: Review a Go diff for concurrency bugs
when_to_use: Before merging changes touching goroutines, channels, or mutexes
schema: '{"type":"object","properties":{"issues":{"type":"array"}},"required":["issues"]}'
---
Review the attached diff strictly for data races, deadlocks, and leaked goroutines.
```

Run with `askx -t go-race -f diff.patch`.

## Warm daemon (`askx warm`)

Keep local ACP (`devin acp`, `opencode acp`) and stream-json CLI sessions warm across separate `askx` invocations:

```bash
askx warm start --ttl 10m
askx warm status
askx warm stop
```

Uses a `0600` Unix domain socket on macOS/Linux and an authenticated loopback TCP socket (`127.0.0.1` + `0600` token file) on Windows.

## Exit codes

| Exit | Meaning |
|---|---|
| `0` | Success |
| `1` | Model, endpoint, tool, or schema validation error |
| `2` | CLI usage / invalid flags / empty input |
| `3` | Profile, template, fallback cycle, or config error |
| `4` | Stopped by limit (`--max-turns` or token/cost budget) |
| `5` | File I/O error reading input or writing `-o` |
| `6` | Permission policy denied a tool call (run hard-stopped; never triggers fallback) |
