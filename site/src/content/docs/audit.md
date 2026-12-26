---
title: Audit
description: The record Askx writes for every call, where it is kept, what it holds, and the commands that read it back as a tree, a list or JSON.
---

Askx writes one record for every call it makes when the call ends, whatever its outcome, and no setting turns that off. `askx audit` reads the records back as a tree of who called whom and what each call spent.

The output on this page was produced on 2026-12-19 by the Askx binary against a local test server that returns a fixed reply. Run IDs and timings are different on every run.

## Where the records are

Each call appends one JSON line to `$ASKX_HOME/audit/YYYY-MM-DD.jsonl` when it ends. The date is the UTC date, `$ASKX_HOME` is `~/.config/askx` unless you set it, the directory is mode `0700` and the files are `0600`.

- A call that is started by another call writes its record before its parent does, because the parent ends last.
- A call that fails is recorded too: an unknown profile (exit 3), no input (exit 2), a denied tool call (exit 6), a spent budget (exit 4). When a run stops, the turns and tool calls it had made are kept.
- A flag Askx does not know is not a call and has no record. A call that is killed before it ends, by `timeout` for example, writes none either.
- Calls made through [`askx serve`](/askx/serve/) and through the [Go library](/askx/library/) are recorded the same way.
- No flag, config key or agent field turns the audit off. The files are ordinary files owned by you, and `bash` is not a sandbox, so a model that has it can change anything you can. Use `--tools none` or a container for work that must not be able to.

## What a record holds

```json
{
  "ts": "2026-12-19T09:09:14Z",
  "run_id": "78f8654084ab7e77",
  "call_id": "6bc7919ad2f64bad",
  "parent_id": "363569056091aa79",
  "depth": 1,
  "session": "",
  "agent": "",
  "profile": "cloud",
  "provider": "openai",
  "model": "test-model",
  "type": "text",
  "tools": "standard",
  "approve": "deny",
  "duration_ms": 1,
  "status": "denied",
  "exit": 6,
  "turns": 1,
  "usage": { "in": 120, "out": 18, "cached": 0, "total": 138, "estimated": false },
  "usd": 0.00063,
  "usd_source": "profile",
  "tool_calls": [
    { "name": "bash", "ok": false, "decision": "deny", "reason": "denied command (privilege escalation)", "command": "sudo -n true" }
  ],
  "approvals": [],
  "files": [],
  "error": "policy denied: denied command (privilege escalation)"
}
```

That is one line of the file, laid out to read. The fields:

| Field | Holds |
|---|---|
| `ts` | when the call ended |
| `run_id`, `call_id` | the run, and this call |
| `parent_id`, `depth` | the call that started this one (`""` at the top) and how far down the run it is (0 at the top) |
| `session` | the `--session` name, or `""` |
| `agent`, `profile`, `provider`, `model` | who answered |
| `type` | `text`, `image`, `video` or `decision` |
| `tools` | the tools mode the call ran with |
| `approve` | the approval mode the call was given. A run of an ACP profile says `bypass (acp)` |
| `duration_ms`, `turns` | how long it took, and how many model turns (questions for a decision, generations for an image or video) |
| `status`, `exit` | how the call ended, as in the [result object](/askx/output/#status-and-exit-code) |
| `usage`, `usd`, `usd_source` | what this call spent, and how the USD was priced (`reported`, `hook`, `profile`, `default` or `none`) |
| `tool_calls` | every tool call, with `name`, `ok`, `decision`, and when there is one `reason`, `command`, `path` and `error` |
| `approvals` | one entry for each request that was answered: `id`, `answer` (`approved`, `declined` or `expired`) and `by` (`terminal`, `callback` or `session`) |
| `files` | the files the call produced |
| `files_unsure` | other files that changed in the working directory meanwhile, when there are some ([Output](/askx/output/)) |
| `error` | the reason in one line, or `""` |
| `warnings` | only when something went wrong that did not stop the call: a price hook that failed, a media generation with no cost, a video whose length was not known, a reply of another type or with more than one file, a media tool that was not offered and why |
| `fallback_attempts` | only when a profile's `fallback` was followed: `profile`, `model` and `error` for each profile that failed first |
| `prompt`, `answer` | only with `audit.content: true` |

`decision` is `allow`, `deny` or `ask`. A call that was asked about has the `reason` `approved`, `declined` (followed by `: ` and the person's reason, when one was given) or `expired`; one that stopped the run has `waiting for approval`; the [risk guard's](/askx/policy/) opinion appears as a `reason` such as `guard: medium risk`.

The usage and the cost are what the call itself spent. A call that runs another Askx has the other call's spend in the other call's record, so adding up a run never counts anything twice.

Keys and base64 payloads are never written, and a secret in a `bash` command is redacted.

## What `audit.content` changes

By default a record has no prompt and no answer. With `audit.content: true` it also has `prompt` and `answer`:

```bash
askx config set audit.content true
askx "summarize this" -f notes.md
tail -1 "${ASKX_HOME:-$HOME/.config/askx}"/audit/*.jsonl | jq '{prompt, answer}'
```

```json
{
  "prompt": "summarize this\n\n<file path=\"notes.md\">\n- write the spec\n- build the command\n- publish the docs\n\n</file>",
  "answer": "The notes list three tasks: write the spec, build the command and publish the docs."
}
```

The prompt includes the text of every text file you give with `-f`, so turn this on only where the audit directory is as private as those files. An image or a PDF appears in the prompt as `[attachment: NAME (MIME, N bytes)]`, never as its bytes.

## How long records are kept

`audit.keep_days` is `30` by default. Each time a record is written, Askx deletes the audit files dated more than that many days back. Askx uses the same number to remove the budget ledgers (`runs/RUN_ID.ledger`) and the folders of generated files (`media/RUN_ID/`) that nothing has written to for that many days.

```bash
askx config set audit.keep_days 90
```

## The last run as a tree

A run is the records that share a `run_id`, and a call is the child of the call named in its `parent_id`, so a run is a tree. `askx audit` draws the last one, the top call first and under each call the calls it started.

In this example the top call ran a shell script that called `askx @reviewer` and then `askx -p cloud`, and the second child asked for `sudo -n true`:

```bash
askx audit
```

```text
run 78f8654084ab7e77  3 calls  552 tokens  $0.0019
363569056091aa79  cloud  text  ok(0)  61ms  276 tokens  $0.0013 (profile)
|  tool bash  allow  sh review.sh
+- 246cdf662332fceb  @reviewer (local)  text  ok(0)  1ms  138 tokens  usd -
\- 6bc7919ad2f64bad  cloud  text  denied(6)  1ms  138 tokens  $0.0006 (profile)
      tool bash  deny  sudo -n true  (denied command (privilege escalation))
      error policy denied: denied command (privilege escalation)
```

- The first line is the run: its ID, the number of calls and the sum of what they spent.
- A call line is `CALL_ID`, who answered (`@agent (profile)`, or the profile alone), the type, `status(exit)`, how long it took, the tokens, and the USD with how it was priced.
- `+-` and `\-` mark a child of the call above, and `|` carries a line down past the children.
- The lines under a call, one each, are its tool calls with the decision about each and the reason, its approvals, its files, a fallback that was followed, its warnings and its error.
- A `~` before a token count says it is an estimate. `usd -` says nothing priced the call, which is not a cost of zero; in the first line it says nothing priced any call of the run.
- A call whose parent wrote no record, because it is still running or was killed, is drawn as a top call.

Here the `reviewer` agent runs on a profile with no `price`, so its line says `usd -`; the `$0.0019` of the first line is the sum of the other two calls, which were priced. See [Budget and cost](/askx/budget/) for how a call is priced.

With no record at all, `askx audit` prints `no audit records yet` and exits 0.

## List and show

```bash
askx audit list
```

```text
ce6afc742eefc211  2026-12-19T09:09:14Z  ok(0)  1 call  138 tokens  usd -  text  local
28718f80c153567e  2026-12-19T09:09:14Z  ok(0)  1 call  138 tokens  usd -  decision  gate
9e9ee4f6201938aa  2026-12-19T09:09:14Z  incomplete(4)  1 call  138 tokens  usd -  text  local
78f8654084ab7e77  2026-12-19T09:09:14Z  ok(0)  3 calls  552 tokens  $0.0019  text  cloud
```

`audit list` prints the last 20 runs, the newest last. A line is the run ID, when its last call ended, the status and exit code of its top call, the number of calls, the tokens and USD summed over the run, the type, and who answered the top call. In this log the first run is a plain call, the second a `decide`, the third stopped on a `--budget` of 100 tokens, and the fourth is the tree above.

```bash
askx audit show 78f8654084ab7e77
```

`audit show RUN_ID` draws one run, in the same tree as above. The ID can be the ID of any call in the run, so you can paste a `call_id` from a `--json` object.

| Command | Exit code |
|---|---|
| `askx audit`, `audit list`, `audit show RUN_ID` | 0, also when the log is empty |
| an ID that no record has | 1 |
| an unknown subcommand, flag or argument | 2 |

An error is a JSON object on stdout, as for every command other than a call: `{"error":"no audit record for \"nosuchrun\"","status":"error"}`.

## `--json`

`--json` works on all three. `askx audit --json` and `askx audit show RUN_ID --json` print one object with the records of the run, in the order they were written, and their total:

```bash
askx audit --json | jq -c '{status, run_id, records: (.records | length), total}'
```

```json
{"status":"ok","run_id":"78f8654084ab7e77","records":3,"total":{"calls":3,"turns":4,"usage":{"in":480,"out":72,"cached":0,"total":552,"estimated":false},"usd":0.0018900000000000002}}
```

`total.usd` is `0` when no call was priced; the text form says `usd -`. With no record in the log, `run_id` is `""` and `records` is `[]`.

`askx audit list --json` prints `{"status":"ok","runs":[...]}`. Each entry of `runs` has `run_id`, `ts`, `status`, `exit`, `calls`, `agent`, `profile`, `type`, `usage` and `usd`: the `ts` is when the run's last call ended, `status`, `exit`, `agent`, `profile` and `type` are those of its top call, and `usage` and `usd` are sums over its calls.

```bash
askx audit list --json | jq -c '.runs[-1]'
```

```json
{"run_id":"78f8654084ab7e77","ts":"2026-12-19T09:09:14Z","status":"ok","exit":0,"calls":3,"agent":"","profile":"cloud","type":"text","usage":{"in":480,"out":72,"cached":0,"total":552,"estimated":false},"usd":0.0018900000000000002}
```

## Reading the files with jq

The files are JSON lines, so `jq` reads them directly. These use the `ASKX_HOME` you set, or the default:

```bash
LOG="${ASKX_HOME:-$HOME/.config/askx}/audit"

# tokens spent by every call on record
jq -s 'map(.usage.total) | add' "$LOG"/*.jsonl

# calls that policy denied, and why
jq -c 'select(.exit == 6) | {ts, run_id, call_id, error}' "$LOG"/*.jsonl

# the commands the deny list stopped
jq -r 'select(any(.tool_calls[]; .decision == "deny")) | [.run_id, .call_id, (.tool_calls[] | select(.decision == "deny") | .command)] | @tsv' "$LOG"/*.jsonl
```

On the run above the first prints `966`, the second one line for the denied child and the third its `sudo -n true`.

Checked on 2026-12-19: the records, the tree, the list, `--json`, `audit.content` and `audit.keep_days` against scripted local endpoints (no hosted provider), including that a model cannot switch the audit off and that keys and base64 are never written (`TestS10_Audit_*`, `TestS16_10_Audit_*`).
