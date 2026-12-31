---
title: Output and streaming
description: The three shapes Askx prints, plain text, one JSON object and a stream of JSON lines, with the fields of each and how errors reach you.
---

By default Askx prints the answer and nothing else. `--json` prints one object that holds the answer and everything around it (usage, tool calls, the exit code), and `--stream` prints the same call as one JSON line for each event. In every shape the exit code says whether the call worked.

The output on this page was produced on 2026-12-19 by the Askx binary against a local test server that returns a fixed reply. The model's text is an example; run IDs and timings are different on every run.

## Plain text

```bash
askx "summarize this" -f notes.md
```

```text
The notes list three tasks: write the spec, build the command and publish the docs.
```

The answer and a newline go to stdout and nothing else: no usage, no tool calls, no status. When the call fails, stdout stays empty and one line goes to stderr; the exit code says which kind of failure it was (see [exit codes](/askx/reference/#exit-codes)).

```bash
askx -p nope "hi"; echo "exit $?"
```

```text
askx: no profile "nope" (askx profile list)
exit 3
```

Some calls print something else:

- A run that stopped for approval (exit 7) prints its result object on stdout whether or not you pass `--json`, and says on stderr which commands answer the request. See [Policy and approval](/askx/policy/).
- `askx decide` prints the answer word (`yes`, `no` or `unsure`), or the pick, or the ranked or kept items one per line. See [Decide](/askx/decide/).
- With `-o PATH` stdout prints nothing, because the answer goes to the file. An image or video call always has `-o`. See [Images and video](/askx/media/).

## `--json`

`--json` prints the result object on one line of stdout. It prints the same object when the call fails, so a script can read the failure from the object. Here it is piped through `jq .` to fit the page:

```bash
askx --json "summarize this" -f notes.md | jq .
```

```json
{
  "status": "ok",
  "answer": "The notes list three tasks: write the spec, build the command and publish the docs.",
  "data": null,
  "files": [],
  "type": "text",
  "agent": "",
  "profile": "local",
  "model": "test-model",
  "session": "",
  "run_id": "74a12e7a23bb0d5b",
  "call_id": "539994c994e89176",
  "turns": 1,
  "duration_ms": 3,
  "usage": {
    "in": 120,
    "out": 18,
    "cached": 0,
    "total": 138,
    "estimated": false
  },
  "usd": 0,
  "usd_source": "none",
  "tool_calls": [],
  "pending": null,
  "exit_code": 0,
  "files_unsure": []
}
```

### Fields

| Field | Holds |
|---|---|
| `status` | `ok`, `error`, `incomplete`, `denied` or `pending` (next table) |
| `answer` | the text that plain mode prints. Empty for an image or video call, and when `-o` wrote the answer to a file |
| `data` | with `--schema`, the parsed answer; for `askx decide`, the decision (below); otherwise `null` |
| `files` | the paths written: the `-o` file, files a file tool changed, files a model's `generate_*` call made, and files a command made. A command's file counts when it changed while the command ran and the command, its output or the answer names it |
| `files_unsure` | other files that changed in the working directory during the run. Another run, an editor or a script that does not name its files may have made them |
| `type` | `text`, `image`, `video` or `decision` |
| `agent` | the agent named with `@AGENT`, or `""` |
| `profile`, `model` | the profile and the model that answered |
| `session` | the `--session` name, or `""` |
| `run_id` | the run this call belongs to. Every call a run starts shares it |
| `call_id` | this call |
| `turns` | the number of model turns; for `decide` the number of questions asked; for an image or video call the number of generations |
| `duration_ms` | how long the call took, in milliseconds |
| `usage` | `in`, `out`, `cached`, `total` and `estimated` (see below) |
| `usd`, `usd_source` | what the call cost and how it was priced (see below) |
| `tool_calls` | one entry for each tool call (see below) |
| `council` | what each member of a [council](/askx/council/) answered. Present only for a council |
| `pending` | the request of a run that stopped for approval, else `null` |
| `exit_code` | the exit code the process ends with |
| `error` | the reason in one line. Present when the call did not finish: `status` `error`, `incomplete` or `denied` |

### Status and exit code

| `status` | `exit_code` | Meaning |
|---|---|---|
| `ok` | 0 | the call finished. For `decide` also 8 (no) and 9 (unsure), which are answers |
| `incomplete` | 4 | a limit stopped the run: the [budget](/askx/budget/), the call depth, or the turn limit of the tool loop (10 turns without an answer, 50 on the chat page) |
| `denied` | 6 | policy refused a tool call |
| `pending` | 7 | the run is waiting for an approval |
| `error` | 1, 2, 3 or 5 | the model, endpoint or a tool failed (1), bad flags or no input (2), a config or profile problem (3), reading or writing failed (5) |

### `usage` and `usd`

- `usage.in` counts the whole prompt, the cached part included, and `usage.cached` is that cached part. `usage.total` is `in` plus `out`.
- `estimated` is `true` when the provider reported no counts and Askx estimated them from the size of what was sent and received. An estimate counts less than the provider would have (see [Limitations](/askx/limitations/)).
- `usd_source` is `reported` (the provider said), `hook` (the price hook), `profile` (the profile's `price`), `default` (`default_price`) or `none`. With a mix it is the source of the last turn that was priced.
- `usd` of `0` with a source of `none` means nothing priced the call. That is not a cost of zero. A USD budget needs prices: see [Budget and cost](/askx/budget/).
- Both numbers are what this call spent. A call that runs another Askx (see [Composition](/askx/composition/)) has the other call's spend in the other call's record, and `askx audit show RUN_ID` adds the run up ([Audit](/askx/audit/)). A decision is the exception: its `usage`, `usd` and `turns` count every question it asked.

### `tool_calls`

Each entry has `name`, `ok` and `decision` (`allow`, `deny` or `ask`). It may also have:

| Key | Holds |
|---|---|
| `command` | the command of a `bash` call, secrets redacted |
| `path` | the file a file tool changed, or the file a `generate_*` call made |
| `reason` | why the call was denied, or what it is waiting for |
| `error` | what a failed tool said |

Secrets are scrubbed from all of them. A run that stops for approval has one entry with `decision` `ask` and `reason` `waiting for approval`.

### `pending`

A run that needs an approval and has a `--session` to stop in ends with exit 7 and prints the object, with the request in `pending`. This one is the output of `askx --approve ask --session deploy ...`, where the model asked to run `ls` in `/etc`, outside the working directory:

```json
{
  "status": "pending",
  "session": "deploy",
  "tool_calls": [
    { "name": "bash", "ok": false, "decision": "ask", "reason": "waiting for approval", "command": "ls" }
  ],
  "pending": {
    "id": "39d208c413bab61a",
    "kind": "approval",
    "prompt": "Approve the call to bash? (outside working directory: /etc)",
    "data": {
      "arguments": { "command": "ls", "workdir": "/etc" },
      "reason": "outside working directory: /etc",
      "tool": "bash"
    }
  },
  "exit_code": 7
}
```

The other fields are as above and are left out here. On stderr Askx prints the two commands that answer the request:

```text
askx: waiting for approval of request 39d208c413bab61a: askx session approve deploy 39d208c413bab61a, or askx session decline deploy 39d208c413bab61a [REASON]
```

The arguments in `pending` have secrets scrubbed and long texts cut. When that left something out, `"partial": true` is there too, and the person looks at all of it with `askx session approve NAME ID --show` before approving. See [Policy and approval](/askx/policy/) for who can answer and what is asked about.

### `data` for `askx decide`

For `askx decide` the `type` is `decision`, `answer` is what plain mode prints, and `data` is:

| Question | `data` |
|---|---|
| yes or no | `{"answer":"yes","probability":0.93,"calibrated":true}`, with `answer` one of `yes`, `no`, `unsure` |
| `--pick` | `{"pick":"b.patch","probability":0.71,"probabilities":{"a.patch":0.29,"b.patch":0.71},"confidence":0.71,"sure":true,"calibrated":true}`. `pick` is the best guess even when `sure` is `false` |
| `--rank` | `{"ranking":[{"item":"bug2","score":3.6},{"item":"bug3","score":2.2}],"calibrated":true}`, best first, `score` from 0 to 4 |
| `--filter` | `{"kept":["a","d"],"items":[{"item":"a","probability":0.95,"answer":"yes"}],"calibrated":true}`, one entry in `items` for each item, in the order given |

`calibrated` is `true` only when every answer was calibrated. A decision made with a text profile is not calibrated; see [Decide](/askx/decide/).

### Reading it in a script

```bash
out=$(askx --json "summarize this" -f notes.md)
echo "$out" | jq -r '.answer'
echo "$out" | jq -r '"\(.usage.total) tokens, exit \(.exit_code)"'
echo "$out" | jq -r 'if .exit_code == 0 then .answer else "failed: " + .error end'
```

On the run above the second line prints `138 tokens, exit 0`. With `--schema`, `jq .data` is the parsed answer ([Structured output](/askx/structured-output/)). More on scripts in [Automation and scripting](/askx/automation/).

## `--stream`

`--stream` prints one JSON object on each line while the call runs: the text as it arrives, each tool call and its result, and a last line with the final object. In this run the test server asked for one `bash` command before it answered:

```bash
askx --stream "count the lines in notes.md"
```

```json
{"type":"tool_call","id":"call_1","name":"bash","args":{"command":"wc -l notes.md"}}
{"type":"tool_result","id":"call_1","name":"bash","ok":true,"output":"3 notes.md\n"}
{"type":"text","delta":"The"}
{"type":"text","delta":" file"}
{"type":"text","delta":" has"}
{"type":"text","delta":" 3"}
{"type":"text","delta":" lines."}
{"type":"done","result":{"status":"ok","answer":"The file has 3 lines.","data":null,"files":[],"type":"text","agent":"","profile":"local","model":"test-model","session":"","run_id":"d1661e9d804bb79e","call_id":"bcf97287775f758f","turns":2,"duration_ms":51,"usage":{"in":240,"out":36,"cached":0,"total":276,"estimated":false},"usd":0,"usd_source":"none","tool_calls":[{"name":"bash","ok":true,"decision":"allow","command":"wc -l notes.md"}],"pending":null,"exit_code":0,"files_unsure":[]}}
```

| `type` | Other keys | Meaning |
|---|---|---|
| `text` | `delta` | a piece of the model's reply |
| `tool_call` | `id`, `name`, `args`, and `via` (where the tool came from, such as `mcp` or `skill`) when it is not a built-in tool | the model asked for a tool. A `bash` command has secrets redacted |
| `tool_result` | `id`, `name`, `ok`, `output`, and `via` | the tool finished; `id` matches the `tool_call` |
| `denied` | `tool`, `reason` | policy refused a call |
| `pending` | `request` | the run is waiting for approval; `request` is `{id, kind, prompt, data}` as in `pending` above |
| `done` | `result` | the last line when `status` is `ok`, `incomplete`, `denied` or `pending`; `result` is the object of `--json` |
| `error` | `error`, `exit_code`, `result` | the last line when `status` is `error` |

- The last line is always `done` or `error`, and the process exit code is the `exit_code` in it. A call that fails before it starts, such as an unknown profile, is an `error` line too.
- `--stream` with `--json` is the same as `--stream`. `askx decide --stream` prints one `done` line.
- When policy refuses a call you get a `denied` line. In this run the model asked for `sudo -n true`, which is on the deny list, and the `denied` line came before the `tool_call` line of the same call. The last line is a `done` whose `result.status` is `denied` and whose `exit_code` is 6:

  ```text
  {"type":"denied","tool":"bash","reason":"denied command (privilege escalation)"}
  {"type":"tool_call","id":"call_1","name":"bash","args":{"command":"sudo -n true"}}
  ```

- A run that stops for approval prints the `pending` line and then a `done` whose `result.status` is `pending` and `exit_code` is 7.
- A one-shot `cli` profile cannot stream: exit 3. Images and PDFs cannot be sent with `--stream`: exit 2.

## `-o`

`-o PATH` writes the answer to a file. Missing parent directories are created, and stdout prints nothing:

```bash
askx "summarize this" -f notes.md -o reports/summary.md
cat reports/summary.md
```

```text
The notes list three tasks: write the spec, build the command and publish the docs.
```

With `--json` the object has `"answer":""` and `"files":["reports/summary.md"]`. If the file cannot be written the exit code is 5. For an image or video call `-o` is required, and its extension picks the type ([Images and video](/askx/media/)). `askx decide -o PATH` writes the printed answer to the file.

## Errors

| Shape | A failed call prints | Exit code |
|---|---|---|
| plain | one line on stderr, `askx: REASON`; stdout is empty | the code of the failure |
| `--json` | the object on stdout, with `status`, `error` and `exit_code`; stderr is empty | the same code |
| `--stream` | an `error` line, or a `done` line when the status is `incomplete` or `denied` | the same code |

Three things are not calls and do not follow the table:

- A flag Askx does not know is exit 2 with one line on stderr in every shape, and no object: `askx: flag provided but not defined: -bogus (askx help)`.
- `config`, `profile`, `agent`, `session`, `audit` and `serve` print a failure as `{"error":"...","status":"error"}` on stdout, with the exit code.
- `askx help` and `askx version` print text.

The exit code is the contract for a script: it decides whether the call worked, and the codes are in the [reference](/askx/reference/#exit-codes). Every call, failed ones included, is also written to the [audit log](/askx/audit/).

Checked on 2026-12-19 against scripted local endpoints (no hosted provider): the object, the stream events, `-o` and the exit codes above (`TestS16_8_*`, `TestS16_0_Out_*`, `TestS12_Exit_*`).
