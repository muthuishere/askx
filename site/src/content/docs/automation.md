---
title: Automation and scripting
description: Run Askx from scripts, cron, CI and git hooks, with the exit codes as the contract between the call and the script.
---

Askx is made to be called by other programs: one call in, one answer out, and an exit code that says how it ended. This page covers running it where nobody is watching. The commands were run on 2026-12-19 against a local test server that returns a fixed reply, so the model's text in the examples is an example.

## The exit code is the contract

A script decides what to do from the exit code, and every call that ends has one:

| Code | Meaning |
|---|---|
| 0 | ok. For `askx decide`, yes |
| 1 | the model, the endpoint or a tool failed |
| 2 | bad flags, or no input |
| 3 | a config or profile problem: an unknown profile, a key that is not set, a price a USD budget needs |
| 4 | a limit stopped the run: the budget, the depth, or the turn limit |
| 5 | reading input or writing `-o` failed |
| 6 | policy denied a tool call |
| 7 | the run stopped and needs an approval |
| 8 | `askx decide`: no |
| 9 | `askx decide`: unsure |

The same table is in the [reference](/askx/reference/#exit-codes). A shell `case` tells them apart; here the answer is read from `--json`, which carries the error too:

```bash
out=$(askx --json "summarize the failure" -f build.log </dev/null)
code=$?
case $code in
  0) echo "$out" | jq -r .answer ;;
  4) echo "stopped by a limit: $(echo "$out" | jq -r .error)" >&2 ;;
  *) echo "askx exited $code: $(echo "$out" | jq -r .error)" >&2; exit "$code" ;;
esac
```

A failed call is in the [audit log](/askx/audit/) too, so a job that fails still leaves a record. The fields of the object are on [Output and streaming](/askx/output/).

A profile's `fallback` list tries the next profile only after a failure with exit 1. A failure with any other code ends the call.

## Input

The prompt words, each `-f FILE` and piped stdin are joined in that order. With no prompt words, piped text is the prompt. With words, it is added after them as a `<stdin>` section:

```bash
git diff | askx "write a one-line commit message for this diff"
askx "explain the failure" -f build.log -f test.log
git diff --cached | askx decide "does this diff add a hard-coded secret?"
```

`-f -` reads stdin as an attached file.

**Close stdin when you have no input for it.** When stdin is not a terminal, Askx treats it as input and waits for it to end. A cron job, a CI step or a tool runner can hand a command a pipe that never closes, and the call then waits; after 3 seconds it says so on stderr. When stdin is a socket, as it is for a command started from Node, and the call already has a prompt or a file, Askx goes on without stdin after those 3 seconds. If the input can take longer than that to arrive, add `-f -`: Askx then waits for it. Give a command that has no piped input `</dev/null`:

```bash
askx "list the TODO comments under src" </dev/null
```

## Unattended runs

A job that nobody watches needs the same settings as any call, set so that nothing waits for a person.

| Setting | What it does for a job |
|---|---|
| the key | A profile names the environment variable that holds its key (`key_env: OPENAI_API_KEY`). Askx reads it from the process environment, then `$ASKX_HOME/.env`, then `~/.env`, then [sec](/askx/profiles/#keys-from-sec). In cron or CI, export the variable from your secret store. A key that is not set is exit 3, naming the variable, before any call. A decision profile's key is read only from the process environment |
| `--budget N` | Bounds the run: `200k`, `1m` or `none` for tokens, or `$0.50` for USD. The default is 1m tokens for each run. The run stops with exit 4 when it reaches the limit. A USD budget needs a price for every profile it may use: see [Budget and cost](/askx/budget/) |
| `--tools none` | Gives the model no tools: nothing to deny or approve, and no shell |
| `--workdir DIR` | Where the tools work and what the file tools may write. The default is the directory Askx is started in |
| `ASKX_HOME` | Where `askx.yaml`, the agents, the sessions and the audit log are. Export it when the config is not in `~/.config/askx` |

### Approvals

`--approve` is `deny` unless the config says otherwise. Under `deny`, a call that needs an approval ends the run with exit 6, so nothing in a script ever waits for an answer. Askx asks a question only when stdin and stderr are both terminals; a pipe is never asked ([Policy and approval](/askx/policy/)).

- `--approve ask --session NAME` stops the run instead, when the run has the standard tools: the exit code is 7, the object with the request in `pending` is printed on stdout, and the request is kept in the session until someone answers it with `askx session approve NAME REQUEST_ID` or `askx session decline NAME REQUEST_ID [REASON]`.
- `--approve bypass` lifts only the confinement of the file tools to the working directory. The deny list stays. `bash` is not a sandbox, so a model that has it with `bypass` can change anything you can: use a container or a throwaway checkout.

A script that meets exit 7 reads the request ID from the object:

```bash
out=$(askx --approve ask --session nightly "tidy the build output" </dev/null)
code=$?
if [ "$code" -eq 7 ]; then
  id=$(echo "$out" | jq -r .pending.id)
  echo "waiting for approval: askx session approve nightly $id" >&2
fi
```

When `.pending.partial` is `true`, a part of the request was hidden or cut (any text over 1,000 bytes is), and approving it by its ID alone is exit 6. The person adds `--show` to see all of it, which also prints the command that approves it.

`askx session approve` from inside a run is exit 6, because an approval is for a person. A decline is not limited.

### Time

Askx has no flag that limits how long a call takes. If a job must end by a deadline, run it under `timeout`. A call that is killed, by `timeout` for example, writes no audit record.

## A yes or no in a shell

`askx decide` exits 0 for yes, 8 for no and 9 for unsure, and prints the word. In an `if`, only yes is true; no, unsure and every error fall to the `else` branch:

```bash
if askx decide "does this log show a failure?" -f ci.log </dev/null >/dev/null; then
  echo "failure found"
else
  echo "no failure, or askx could not say (exit $?)"
fi
```

`$?` in the `else` branch is the exit code, so it tells no (8) and unsure (9) from an error. A `case` makes all four outcomes explicit:

```bash
askx decide "does this log show a failure?" -f ci.log </dev/null >/dev/null
case $? in
  0) echo "yes" ;;
  8) echo "no" ;;
  9) echo "unsure: someone should look" ;;
  *) echo "askx failed" >&2; exit 1 ;;
esac
```

Run against three local test servers that answered yes, no and unsure, this printed `yes`, `no` and `unsure`. `--pick`, `--rank` and `--filter` print the pick, the ranking or the kept items, one per line: `askx decide "is this test known to be flaky?" --filter -f failing-tests.txt` prints the lines of `failing-tests.txt` that pass. More in [Decide](/askx/decide/).

## A cron job

```sh
#!/bin/sh
# review-yesterday.sh: called from cron, which has a small environment
export PATH="/usr/local/bin:/usr/bin:/bin"
export ASKX_HOME="$HOME/.config/askx"
# OPENAI_API_KEY, or the variable your profile's key_env names, comes from your secret store

cd /srv/repo || exit 1
git log --since=yesterday -p |
  askx --tools none --budget 200k --json "review these commits for bugs" > /tmp/review.json
code=$?
if [ "$code" -ne 0 ]; then
  echo "askx exited $code: $(jq -r .error /tmp/review.json)" >&2
  exit "$code"
fi
jq -r .answer /tmp/review.json > /tmp/review.md
```

Run with `notes.md` in place of the git log, it left the answer in `review.md` and exit 0. With `--budget 100` it printed `askx exited 4: token budget 100 used up: 138 tokens spent over 1 turn(s)` and exited 4. Both calls are in the audit log, and `askx audit` shows what the last one spent.

## CI

```bash
askx doctor </dev/null >/dev/null || exit 3
askx --json "summarize the failure" -f test.log </dev/null > summary.json
code=$?
askx audit
exit "$code"
```

- `askx doctor` checks every profile without making a model call. It exits 0 when they are fine and 3 when one has a problem or there are no profiles, so the job fails before it spends anything.
- The key comes from the CI's secrets, exported as the variable the profile names. Do not write a key into `askx.yaml`; it holds only the name.
- `askx audit` at the end puts the tree of what the job did and spent into the job log. The files under `$ASKX_HOME/audit/` can be kept as a build artifact.

## A git hook

```sh
#!/bin/sh
# .git/hooks/pre-commit
git diff --cached | askx decide "does this diff add a hard-coded secret?" >/dev/null
case $? in
  0) echo "pre-commit: askx says the diff adds a secret" >&2; exit 1 ;;
  8) exit 0 ;;
  9) echo "pre-commit: askx is unsure; check the diff by hand" >&2; exit 1 ;;
  *) echo "pre-commit: askx failed, not blocking the commit" >&2; exit 0 ;;
esac
```

What to do on an error is the script's choice. This one lets the commit through; to block it, change the last branch to `exit 1`. A decision runs on `defaults.decision`, else on `defaults.text`: see [Decide](/askx/decide/).

## Many callers: `askx serve`

When the caller is a service, or an agent that speaks MCP, run [`askx serve`](/askx/serve/) once and send it requests. A request is the same call as the command line makes, with the same policy, and it can lower the server's budget and tools mode but never raise them. The reply is HTTP 200 with the object of `--json` whatever the exit code, so a client reads `exit_code` from it.

## From another agent's shell

An agent such as Claude Code, Codex or OpenCode can call Askx through its own shell tool, and read the exit code and `--json` as a script would:

```bash
askx @reviewer "check this diff" -f change.patch
```

- `askx init` writes the Askx skill and one exported agent for each global Askx agent into the hosts it finds, so the host knows the call and what the exit codes mean. `askx agent export --dir D` writes the agents into a directory you name, and `askx uninstall` removes them.
- A call that starts inside a shell Askx itself started is a child: it joins the run, counts against the same budget and cannot loosen the approval mode ([Composition](/askx/composition/)). A call from a shell that Askx did not start is a run of its own, at the top, with the budget and policy of the config.

Checked on 2026-12-19 against scripted local endpoints (no hosted provider): the exit codes, stdin handling and the approval stop (`TestS12_Exit_*`, `TestS3_Decide_ExitCodesFollowTheBandsAndBothEndsAreInclusive`, `TestS9_Approval_*`).
