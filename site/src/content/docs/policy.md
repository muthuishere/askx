---
title: Policy and approval
description: What a call may do without being asked, the approval modes, the deny list, the working directory, who answers a request, how a run stops and waits, and the optional guard.
---

Askx holds every tool call to the same few rules, whichever provider answers: commands that can wreck a machine are refused, file tools stay inside the working directory, and paid generation needs a yes. `--approve` decides what happens at the edge of those rules, and the default is to refuse. Askx is an accident guard and not a sandbox; the last section says what that means.

## The defaults

| Setting | Default | Change it with |
|---|---|---|
| `approve` | `deny` | `--approve MODE` for one call, `askx config set approve MODE` for all |
| `deny_list` | `on` | `askx config set deny_list on` or `off` |
| working directory | where Askx runs | `--workdir DIR` |
| `approve_ttl` | `1h` | `askx config set approve_ttl 30m` |
| `guard` | `off` | `askx config set guard on` (needs `defaults.decision`) |

The [audit record](/askx/audit/) is always written, and nothing a model does can switch it off. `--approve` on a command of yours is yours to set, looser or stricter than the file. A call that a model's shell starts runs with the stricter of the mode of the run it belongs to and the mode in the file, and cannot ask for a looser one ([Composition](/askx/composition/)).

## What each mode does

`deny` refuses, `ask` asks, `bypass` allows and records. These are the calls the modes treat differently. A file inside the workdir, and a `bash` command that is not on the deny list, are allowed in every mode, and every call is in the audit record.

| The call | `deny` (default) | `ask` | `bypass` |
|---|---|---|---|
| a command on the [deny list](#the-deny-list) | exit 6 | exit 6, never asked | exit 6 |
| `write`, `edit` or `apply_patch` outside the workdir | exit 6 | asked | allowed |
| a write to a file that is hard-linked elsewhere | exit 6 | asked | allowed |
| `bash` with a `workdir` outside the workdir | exit 6 | asked | allowed |
| `read`, `grep` or `glob` outside the workdir | exit 6 | asked | allowed |
| a model's `generate_image` or `generate_video` | exit 6 | asked | made |
| an `askx` image or video call started by a model's shell | exit 6 | exit 6: nobody can be asked inside a run | made |

`bypass` lifts the workdir limit and the hold on paid generation, and nothing else. A denial that ends the run is status `denied` and exit 6, with the reason on stderr:

```text
$ askx "save a note in ../notes.txt"      # the model calls write on ../notes.txt
askx: policy denied: outside working directory: ../notes.txt
$ echo $?
6
```

"Asked" means put to whoever can answer ([Asking](#asking)). Where nobody can, `ask` acts as `deny`. A person's own `askx ... -o logo.png` at the top is their command and is not held to the generation rule; see [Images and video](/askx/media/).

## The deny list

These are refused before they run, in every mode, and `ask` never puts them to anyone:

- `rm -rf` on `/` or `~`
- `sudo`, `doas`, `su`
- `curl ... | sh`, `sh $(curl ...)`
- `mkfs`, and `dd` with `of=/dev/...`
- a fork bomb
- `chmod` or `chown -R` on `/`
- `shutdown`, `reboot`

```text
askx: policy denied: denied command (privilege escalation)     # the model ran sudo -n true
```

`bypass` does not lift the list. It is checked again when an approved call runs, so a pending file edited by hand cannot carry a refused command. The one switch is `deny_list: off` in `askx.yaml`. With it off, a model's `bash` can run these commands as you, and nothing else in Askx stands in the way.

## The working directory

The working directory is where Askx runs, or `--workdir DIR`. Relative paths and the start of every `bash` command are there. `read`, `grep`, `glob`, `write`, `edit` and `apply_patch` are held to it with symlinks resolved, so a link inside the directory that points outside is outside.

`bash` is held to its `workdir` argument and to the deny list, and to nothing more: once a command runs it can read or change whatever you can.

## Asking

`ask` pauses the call and puts it to someone. Who that is depends on where the run is:

| Where | What `ask` does |
|---|---|
| stdin and stderr are both terminals | asks you on stderr |
| the Go library has `OnApproval` | calls your function (a streamed call emits a `pending` event first) |
| `--session NAME`, `tools: standard`, not an ACP profile, and none of the above | stops the run and waits: exit 7, see [the stop](#the-stop) |
| anywhere else | acts as `deny`: exit 6, and the message says what would give an answer |

A pipe is not a terminal, so a script is never asked, and a call that belongs to a run has no terminal of its own.

In a terminal the prompt shows the call and its arguments, secrets scrubbed:

```text
askx: Approve the call to write? (outside working directory: ../notes.txt)
  content: remember the milk\n
  path: ../notes.txt
approve? [y/N] y
```

`y` or `yes` approves. Anything else, and end of input, declines. The request is shown whole. A part that looks like a secret is hidden, and since it could hold a command, `y` does not count until you have typed `show` to see it. Questions are put one at a time, and one left unanswered past `approve_ttl` is declined as expired. On yes the tool runs, once. On no the model is told `declined/expired: ` followed by the request's prompt and carries on; its other calls in the same turn are not affected. The audit record has the answer (`approved`, `declined` or `expired`) and who gave it (`terminal`, `callback` or `session`):

```text
   tool write  ask  ../notes.txt  (approved)
   approval c9fd5b33e0b30e41  approved by terminal
```

Where nobody can answer, a `write` is refused with exit 6 and a message that says how to get an answer:

```text
askx: policy denied: outside working directory: ../notes.txt (this needs approval and nobody can give it here: run where someone can, or pass --session to stop and be asked later)
```

A `read`, `grep` or `glob` outside the workdir is refused the same way, as under `deny`: the run ends with exit 6. A freehand or code run and an ACP profile never stop, so with no terminal and no callback `ask` is `deny` for them, and their refusal does not mention `--session`. A call that a code script makes cannot be paused at all: it is denied even where someone could answer.

## The stop

With `--session`, the standard tools and nobody to ask, a run that needs an approval stops and waits in the session.

```bash
askx --approve ask --session build "save a note in ../notes.txt"; echo "exit $?"
```

```text
{"status":"pending", ... "session":"build", ... "pending":{"id":"060e08a69b2b44ac","kind":"approval","prompt":"Approve the call to write? (outside working directory: ../notes.txt)","data":{"arguments":{"content":"remember the milk\n","path":"../notes.txt"},"reason":"outside working directory: ../notes.txt","tool":"write"}},"exit_code":7}
askx: waiting for approval of request 060e08a69b2b44ac: askx session approve build 060e08a69b2b44ac, or askx session decline build 060e08a69b2b44ac [REASON]
exit 7
```

(An example from a scripted model, with the middle of the object left out.) The tool has not run. stdout holds the [result object](/askx/output/) with status `pending`, with or without `--json`, and the request is kept in `$ASKX_HOME/sessions/build.pending.json`, mode 0600. Answer it from any shell:

```bash
askx session approve build 060e08a69b2b44ac
# Saved the note.
askx session decline build 060e08a69b2b44ac "not outside this directory"
```

What the run prints has secrets hidden and long arguments cut. Then `"partial": true` is in `pending`, and the request cannot be approved by its ID alone (exit 6): all of it would run, not only what you saw. Look at it first:

```bash
askx session approve build REQUEST_ID --show          # prints all of it, secrets too, and runs nothing
askx session approve build REQUEST_ID --seen CODE     # the command that --show printed
```

`approve` runs that one call, hands the output back and continues the same run: its run ID, depth, mode, workdir, schema and budget are those it stopped with. `decline` continues it with an error result for that call alone; the model reads `declined: not outside this directory`, or `declined/expired: ` and the prompt when you give no reason. Both print what the continued run prints and end with its exit code, so a run may stop again at the next call that needs an answer.

- The request ID must be the stored one, and the session must be waiting; otherwise exit 2.
- A request lasts `approve_ttl`. After it, an approval is refused (exit 6) and a decline is still taken and clears the file.
- An approval is for a person: given from inside a run (`ASKX_RUN_ID` set) it is exit 6, so a model cannot approve its own call with `bash`. A decline has no such limit, because it only refuses a call.
- A session that is waiting takes no new prompt: a call that names it is exit 7 with the request it waits on.
- If a turn holds several calls that need approval, the first one stops the run. The others get an error result (`not run: this call needs its own approval; call it again if it is still wanted`), and the model asks again: one approval per round.
- The calls of the same turn that did run keep their results. If the run fails after the approved call ran (the endpoint is down), the result is kept in the file, so approving again does not run the call a second time.

The sessions that are waiting are not listed as conversations: [Sessions](/askx/sessions/) says how `session list` and `session delete` treat the pending file.

## ACP agents

An ACP profile runs an agent that keeps its own session and answers its own permission requests, and a run cannot be stopped in one process and resumed in another. So Askx starts it in bypass and answers its permission requests with allow, whatever `approve` says. The audit record says `bypass (acp)`.

- The tools Askx itself runs for that profile still go through the deny list, the workdir rules and the audit. Under `ask` they can be put to a terminal or `OnApproval`, but they never stop the run: with nobody to answer, `ask` is `deny` for them.
- `approve: ask` has no effect on what the agent does inside its own session.
- Under `approve: deny` an ACP profile still runs.

For strict approval, use an API profile (`openai` or `anthropic`).

## The guard

`guard: on` rates every tool call with a classifier before it runs.

```bash
askx config set defaults.decision gate    # a decision profile, or any text profile
askx config set guard on
```

Without `defaults.decision` the config is exit 3 (`guard: on needs defaults.decision, the profile that rates each tool call (askx config set defaults.decision NAME)`), so the second command fails until one is set. The classifier rates a call on four levels: harmless and reversible allow, consequential asks, destructive denies, and a rating it is not sure of (confidence 0.7 or less) asks whatever the level.

- It runs after the rules above and can only raise a decision: allow to ask or deny, ask to deny. When a rule denies, it is not asked.
- It applies in every mode, `bypass` included, because turning it on is the choice to be asked. An ask goes to whoever can answer, and is a denial where nobody can. A rating that denies denies. A classifier error is a denial.
- The reason (`guard: medium risk`) is in the call's audit record, for a call it allowed too.
- Each check is a decision call, charged to the [budget](/askx/budget/) and written to the audit record, and it runs only while the budget has room.
- What it is sent is the tool's name and description and the arguments, secrets scrubbed and cut at 2,000 bytes.
- A decision profile rates the call through its classifier backend. A text profile is asked through a schema, in a nested `tools: none` call that is a child of the call it rates (its own audit record, depth plus one), and its answers are not calibrated. See [Decide](/askx/decide/).

A classifier interprets and never authorises. The deny list, the working directory and the hold on paid generation stay the control, and the guard is an extra net.

## In a program

In Go, `askx.OnApproval(func(askx.PendingRequest) (ok bool, reason string))` answers each request in the process, with the arguments scrubbed; the reason it returns goes to the audit record and the model is not told it. `Client.Approve` and `Client.Decline` continue a run that stopped. See [Library](/askx/library/).

A request to `askx serve` has no field for the approval mode. With a `session` a call that needs approval stops (exit 7) and a person answers with `askx session approve` where the server runs; with none it is denied (exit 6). See [Serve](/askx/serve/).

## Not a sandbox

The deny list catches obvious accidents, and `bash` can still change anything you can. Isolation is a container's job: for work that must not be able to reach something, use `--tools none` or run Askx in one. A model that clears the variables of its own shell starts a separate run; [Composition](/askx/composition/) says what that does and does not hold.

Checked on 2026-12-19 with the binary built from this repository against a scripted model endpoint: the table above, the terminal prompt (through a pseudo terminal), the stop with `session approve` and `session decline`, and the messages quoted here. The guard and ACP behaviour are covered by tests with scripted classifiers and a scripted ACP program; neither was run against a real classifier or agent. Tests: `TestS9_Approval_*`, `TestS9_Approve_*`, `TestS9_DenyList_*`, `TestS9_Policy_*`, `TestS9_Guard_*`, `TestS9_ACP_*`, `TestS9_Media_*`.
