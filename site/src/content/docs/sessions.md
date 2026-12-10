---
title: Sessions
description: One askx session ID works across profiles, models and harnesses; show, rewind, drop, branch, backups and restore.
---

`askx --session ID` keeps one conversation per ID in `$ASKX_HOME/sessions/ID.json`. The same ID works with **any profile, model or harness**: askx replays the stored history to whichever backend answers.

```bash
askx -p claude-cli --session demo "Remember the codeword pelican. Reply with ok."
askx -p codex-cli  --session demo "What codeword did I give you? One word."
# pelican
```

Observed by the author (one run each, 2026-12-08): a fact planted with native Devin was recalled by `codex-cli`, `opencode-acp`, `claude-cli`, Devin + freehand and Devin + codemode on the same session ID. Gemini was not tested.

## Inspect and edit

| command | does |
|---|---|
| `askx session list [--long]` | sessions and message counts |
| `askx session show ID [--full]` | messages with stable IDs (`m1`, `m2`, ...), turn, role, text, tool calls, revision |
| `askx session rewind ID --turn N\|MSGID [--yes]` | keep turns 1..N, remove later ones |
| `askx session drop ID --id N\|MSGID [--yes]` | remove whole turns |
| `askx session branch ID NEWID [--to N\|MSGID]` | copy to a new session; the original is untouched |
| `askx session backups ID` / `restore ID [--backup NAME]` | list or restore a backup |
| `askx session delete ID` | delete the session |

```bash
askx session rewind demo --turn 1        # preview: {"dry_run":true,"removed_ids":["m4","m5"],...}
askx session rewind demo --turn 1 --yes  # apply; a backup is written first
askx session branch demo demo-alt --to 1
```

- Edits **preview by default**. `--yes` applies and writes a backup first, so `restore` can undo it.
- Edits work on whole turns, so a tool call and its result are never separated.
- Message IDs are stable and never reused.
- Every edit bumps a revision, and warm ACP/CLI sessions are keyed by revision, so a backend never sees removed turns.

## Limits

- **Rewind is conversation only.** Files written, commands run and MCP calls from removed turns are not undone.
- The system prompt stored when the session began stays; another profile's soul or system prompt does not replace it.
- A CLI's own native session memory is never reused, only the askx transcript.
- A session holding an image cannot continue on a profile that cannot take images; switch profile or rewind past the image.

Library: `askx.SessionMessages`, `SessionRewind`, `SessionDrop`, `SessionBranch`, `SessionBackups`, `SessionRestore`.
