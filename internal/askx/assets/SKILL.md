---
name: askx
description: Call another model or a named agent from the shell, as askx @agent "prompt". One call in, one answer out, inside the run's budget and policy.
---

# askx: call a model or an agent from the shell

`askx` is `sh -c` for models. One call in, one result out. You run it like any command: the
answer is on stdout and the exit code says how it went.

## When to use it

- Hand routine text work to another model so it stays out of your context: summarize a long
  file or log, draft a file from inputs, rewrite or translate, apply a mechanical edit.
- Call a specialist. An agent is a named model with its own instructions and, often, a schema
  for its answer: `askx @reviewer "check this diff" -f change.patch`.
- Split a task into pieces, run one call for each, and use the answers.

Do not use it for work that needs your own judgement, or for what a command you can run
yourself answers.

## Call it

    askx "summarize in 3 bullets" -f notes.md
    git diff | askx "write a one-line commit message"
    askx @reviewer "check this diff" -f change.patch       # an agent, by name
    askx @triage --json "login page crashes on submit"     # the whole result; a typed answer is in data
    askx "write a README for this package" -f main.go -o README.md
    askx --schema '{"type":"object","required":["ok"],"properties":{"ok":{"type":"boolean"}}}' "is this valid? ..."
    askx --tools none "translate to French: ..."           # a plain completion: no tools, no shell
    askx -p NAME "..."                                     # another profile (askx profile list)
    askx --session notes "draft the intro"                 # the same --session continues the conversation
    askx agent list                                        # the agents you can call, and what each does

For a yes, no or "not sure", use `askx decide`. It prints `yes`, `no` or `unsure` and says which
in the exit code, so a script never takes "not sure" or an error for "no":

    askx decide "does this log show a failure?" -f ci.log     # exit 0 yes, 8 no, 9 unsure
    askx decide "which fix is safest?" --pick a.patch,b.patch  # prints one of them, or unsure (exit 9)
    askx decide "order by urgency" --rank bug1,bug2,bug3       # the items, best fit first
    cat items.txt | askx decide "is this about billing?" --filter   # the items that are yes

To make an image or a video, name the file: its extension picks which, and nothing is printed.
A generation costs money, so make one only when the task needs it:

    askx "a red fox, flat vector" -o fox.png
    askx "a fox runs through snow" -o run.mp4

An image or video call takes text only, and `-o` is required. Inside a run it is made only
where the call itself runs in `bypass`: it takes the tighter of the run's mode and its own
`askx.yaml`, so `--approve bypass` at the top is not enough when the file says `deny`; the inner
command must say `--approve bypass` too, which only a run in `bypass` allows. Otherwise it is exit 6.

The prompt is the words, then each `-f` file (text is inlined; images and PDFs are sent as
they are), then anything piped in. `askx help` lists every flag and topic.

## Read the result

By default stdout is the answer and nothing else; errors go to stderr. `--json` prints one
object: `status` (`ok`, `error`, `incomplete`, `denied`, `pending`), `answer`, `data` (the parsed value
when there is a schema), `files`, `usage`, `usd`, `tool_calls` and, on failure, `error`.

| Exit | Meaning | What to do |
|---|---|---|
| 0 | ok | use the answer |
| 1 | the model, the endpoint or a tool failed | retry once, or do the work yourself |
| 2 | bad flags or no input | fix the call |
| 3 | config or profile problem, or a call that asks for more than its run allows | fix the call; do not retry unchanged |
| 4 | a limit stopped it: budget, turns or depth | stop calling; use what you have |
| 5 | reading input or writing output failed | check the paths |
| 6 | a policy denied a tool call | do not retry the same action |
| 7 | the call is waiting for a person to approve something | stop; tell the person what it waits for |
| 8 | `askx decide`: no | the answer is no; it is not an error |
| 9 | `askx decide`: unsure | do not treat it as a yes or a no; check it yourself or ask a person |

## Permissions

- The file tools stay inside the working directory, and obviously destructive shell commands
  (`rm -rf` on `/` or `~`, `sudo`, `curl | sh`, `mkfs`) are refused before they run. A refusal
  ends the call with exit 6.
- With `--approve ask` a call that needs approval is put to a person instead of refused. With
  `--session NAME` and nobody to ask, the call stops with exit 7 and prints the request; the
  person runs `askx session approve NAME REQUEST_ID`, or `decline`. You cannot approve your own
  call: an approval from inside a run is exit 6.
- This is NOT a sandbox: bash can still reach anything the user can. For untrusted input use
  `--tools none`, which gives the model no tools at all, or a container.
- A paid generation (an image or a video) is held to the same rule: refused with exit 6 unless
  the run has `--approve bypass` and the call itself runs in `bypass` (the tighter of the run's
  mode and its own `askx.yaml` applies); you cannot give yourself a looser mode than the run's.
- Every call is written to the audit log, with secrets scrubbed from the commands.

## Inside a run

A call you start from the shell belongs to the run you are in:

- **Budget.** It is counted against the same budget as every other call of the run, so what
  it spends is no longer there for you. `--budget 50k` gives one call a smaller share; asking
  for more than the run has is exit 3. Exit 4 means the budget is used up: finish with what
  you have.
- **Policy.** It runs with at most the approval mode you have. `--approve` can tighten it and
  never loosen it. A denied action stays denied (exit 6); do not look for another way round it.
- **Depth.** Agents may call agents only so deep. Past the limit a call is refused with exit
  4: do that part yourself.
- **No shell, no calls.** `--tools none` gives the called model no shell, so it cannot call
  further agents.

Call an agent when its description fits the task, give it what it needs in the prompt and
with `-f`, and check its answer before you rely on it.
