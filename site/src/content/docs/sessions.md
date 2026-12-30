---
title: Sessions
description: --session keeps a conversation that any profile can continue; list, show, rewind, drop, branch, backups, restore and delete edit it, and a run that needs an approval waits in one.
---

`askx --session ID` keeps one conversation per ID in `$ASKX_HOME/sessions/ID.json`. The next call with the same ID replays the stored messages to whichever profile answers. A call with no `--session` starts from nothing.

```bash
askx -p claude --session demo --tools none "Remember the codeword pelican. Reply with ok."
askx -p local  --session demo --tools none "What codeword did I give you? One word."
# pelican    (an example reply)
```

- The ID names the conversation, not the profile. The second call above goes to another profile and model, and it receives the first call's messages as they are stored.
- Each call works under its own instructions: the agent's, `--system`, or Askx's own when it has neither. So `askx @reviewer --session demo "..."` answers as the reviewer and knows what was said before. Before v0.7.3 the instructions of the call that began the session stayed.
- Each call is its own run with its own [budget](/askx/budget/) and its own [audit](/askx/audit/) record. A session holds the conversation, not the files a call wrote or the commands it ran.
- An image, video or decision call has no conversation: `--session` with one is exit 2.
- A name that ends in `.pending` is refused (exit 2), as the file of a waiting run uses it (see the last section).

## Look at a session and edit it

| Command | What it does |
|---|---|
| `askx session list [--long]` | the sessions; `--long` adds the number of messages |
| `askx session show ID` | the messages, each with an ID (`m1`, `m2`, ...), its turn, role and text, and the session's revision |
| `askx session rewind ID --turn N` | keep turns 1 to N and remove the later ones |
| `askx session drop ID --id N` | remove turn N; `--id` may be given more than once |
| `askx session branch ID NEWID [--to N]` | copy the session to a new one, up to turn N when given; the original is untouched |
| `askx session backups ID` | list the backups of a session |
| `askx session restore ID [--backup NAME]` | put a backup back: the newest unless one is named |
| `askx session delete ID` | delete the session |

A turn is a user message and everything up to the next one: the answer, and the tool calls and their results in between. Turn 0 is the system prompt. `--turn`, `--id` and `--to` take a turn number or a message ID. `session show` cuts long messages; `askx session show ID -h` lists its flags.

```bash
askx session rewind demo --turn 1        # preview: changes nothing
askx session rewind demo --turn 1 --yes  # apply; a backup is written first
askx session restore demo                # undo it
askx session branch demo demo-alt --to 2
askx session drop demo --id 2 --yes
```

The preview of the first command, on a session with three calls (an example):

```json
{"edit":{"session":"demo","action":"rewind","dry_run":true,"removed_ids":["m4","m5","m6","m7"],"messages_before":7,"messages_after":3,"revision":0,"notice":"conversation history only: files, shell commands, MCP calls and other external effects of the removed turns are NOT undone"},"status":"ok"}
```

- `rewind` and `drop` preview by default. `--yes` applies the edit and writes a backup first, so `restore` can undo it. `restore` writes a backup of what it replaces.
- An edit removes whole turns, so a tool call and its result are never separated.
- Message IDs stay with their message and are never used again, so `m6` is `m6` after `drop` removed `m4` and `m5`. Turn numbers count again from 1.
- Every edit adds one to the session's `revision`. A warm process that `askx serve` keeps for a session is keyed by it, so it never holds a removed turn ([Serve](/askx/serve/)).

## What an edit does not do

- **It changes the conversation only.** Files written, shell commands run and MCP calls of the removed turns are not undone. Every edit prints that notice.
- **An image stays in its turn.** A session that holds an image or a PDF is continued on a profile that takes one; on one that cannot, such as a `cli` profile, the call fails with exit 1 and the message says why. `askx session drop ID --id N --yes`, with N the turn that holds the image, lets the session go on there. See [Attachments](/askx/attachments/).

## A run that is waiting

A run that stops for an approval waits in its session, and the request is kept in `sessions/NAME.pending.json`. That file is not a conversation: `session list` does not show it, and `session delete NAME` removes it with the session. A session that is waiting takes no new prompt; a call that names it is exit 7 with the request it waits on.

```bash
askx session approve build REQUEST_ID
askx session decline build REQUEST_ID "not outside this directory"
```

A request that was printed with a part hidden or cut needs `--show` first. Both print what a call prints, take `--json`, and end with the exit code of the run they continue. How a run comes to stop, and what each answer does, is on [Policy and approval](/askx/policy/).

Checked on 2026-12-19 with the binary built from this repository against a scripted model endpoint: a session continued on a second profile and model, each command above, and the message IDs after an edit. The replies shown are examples.
