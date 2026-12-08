# Sessions: continue, inspect, rewind, branch

`askx --session ID ...` keeps one canonical conversation per ID in `$ASKX_HOME/sessions/ID.json`
(OpenAI-style messages, the system prompt first). The same ID works with **any profile, model or
harness**: askx replays the stored history to whichever backend answers, so you can start on a native
Devin profile and continue on `codex-cli`, `opencode-acp`, `claude-cli`, `freehand` or `codemode`.
Observed (one run each, 2026-12-08): a fact planted with devin-grpc was recalled by codex-cli, opencode-acp,
claude-cli, devin+freehand and devin+codemode on the same session ID. Gemini was not installed and is untested.

Limits: the system prompt stored when the session began stays; a different profile's soul or system_prompt does
not replace it. Native backend memory (a CLI's own sessions) is never reused, only the askx transcript, and
images are carried as the transcript stores them.

## Commands (JSON output)

| command | does |
|---|---|
| `askx session list [--long]` | sessions and message counts (unchanged) |
| `askx session show ID [--full]` | messages with stable IDs (m1, m2, ...), turn, role, text, tool calls; plus the revision |
| `askx session rewind ID --turn N|MSGID [--yes]` | keep turns 1..N, remove the later ones |
| `askx session drop ID --id N|MSGID [--id ...] [--yes]` | remove whole turns |
| `askx session branch ID NEWID [--to N|MSGID]` | copy (optionally only up to a turn) to a new session; original untouched |
| `askx session backups ID` / `restore ID [--backup NAME]` | list or put back a backup (the current state is backed up first) |
| `askx session delete ID` | delete the whole session (unchanged) |

- Edits **preview by default** (`dry_run: true`, nothing changes). Add `--yes` to apply; a backup is written first, so every edit is reversible with `restore`.
- A turn starts at a user message. Edits work on whole turns, so a tool call and its result are never separated; an edit that would leave an orphan is refused.
- Message IDs never change when other messages are removed and are never reused. IDs live in `session-meta/`, backups in `session-backups/`, both outside `sessions/`.
- Every edit bumps a revision. Warm ACP/CLI sessions are keyed by session and revision, so an edited session starts a fresh backend session and cannot see removed turns (this was a real bug: a warm opencode session still answered with a dropped turn before the fix).
- **Rewind is conversation only.** Files written, commands run, MCP calls and other external effects of the removed turns are not undone.

Library: `askx.SessionMessages`, `SessionRewind`, `SessionDrop`, `SessionBranch`, `SessionBackups`, `SessionRestore`.
