---
name: askx
description: Run another agent or model from the shell, as askx @agent "prompt", or have several debate and settle a question, inside a budget and policy. Also create an agent; add, list or edit a model profile.
---

# askx: call a model or an agent from the shell

`askx` runs another agent, on the model it was given, and hands you its answer. You run it like
any command: the answer is on stdout and the exit code says how it went.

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

The question can be about a file that is not text: `-f shot.png`, `-f call.wav`, `-f clip.mp4`,
`-f scan.pdf`, or a URL of one. It needs a decision profile that can take it (`provider: gemini`
takes all, `typesafe` PNG and JPEG); otherwise it is exit 3 and nothing was sent.

To make an image or a video, name the file: its extension picks which, and nothing is printed.
A generation costs money, so make one only when the task needs it:

    askx "a red fox, flat vector" -o fox.png
    askx "a fox runs through snow" -o run.mp4

An image or video call takes text only, and `-o` is required. A video on a `fal` profile with an
image-to-video model can start with one picture: `-f start.png`. Inside a run it is made only
where the call itself runs in `bypass`: it takes the tighter of the run's mode and its own
`askx.yaml`, so `--approve bypass` at the top is not enough when the file says `deny`; the inner
command must say `--approve bypass` too, which only a run in `bypass` allows. Otherwise it is exit 6.

The prompt is the words, then each `-f` file (text is inlined; images and PDFs are sent as
they are), then anything piped in. When you pipe nothing in, end the command with `</dev/null`: your
shell may leave stdin open, and askx would wait for it. `askx help` lists every flag and topic.

## Have models or agents debate

When the person says "ask Claude and Codex to debate this", "get a second opinion from several models"
or "have the reviewer and the critic argue it out", make one call. The members answer side by
side, then take turns replying to each other, and one model settles it:

    askx "Postgres or SQLite for this service? Two people run it, 20 users." -f design.md \
      --ask PROFILE,PROFILE,@AGENT --rounds 2 </dev/null

1. **Who.** Match each name the person used to a profile (`askx profile list`: "Claude" may be
   `claude-cli`) or to an agent (`askx agent list`), written `@name`. 2 to 8 members. If a name matches
   nothing, say so and ask; do not put in another. If they named nobody, use `@council` when it is
   listed, else pick two or three text profiles of different makers and say which.
2. **What.** Members see only the prompt and the files, not your conversation, and have no tools. Put
   the question, the facts and the constraints in the prompt, and attach files with `-f`. Ask them
   to say when they change their mind. Do not call the options A and B: members have those names.
3. **Role.** To give a member a side ("one argues for a rewrite"), call an agent that holds it, or
   create one (below).
4. **Time and cost.** 3 members and 2 rounds are 7 calls and can take a few minutes: give the shell
   command a long timeout, and keep it for questions that deserve it.
5. **Report** use `--json`: `council` holds every turn of each member in `turns`. Give the
   recommendation first, then the debate as short turns in the order they spoke, one or two lines each
   ("Claude: ...", "Codex: ..."), saying who changed their mind and on what. Name any that failed. Do not present it as your own view, and do not
   take agreement for proof.

If they will want it again, make it an agent: `askx agent add council --ask PROFILE,@AGENT`, then
`askx @council "..."`.

## Create an agent

An agent is a named model with its own instructions. When the person asks for one ("make me an
agent that checks SQL migrations"), look at `askx agent list` first: one may exist. Otherwise
settle what it does, what it must not do and which profile it runs on, show the person the text,
and add it when they agree:

    askx agent add sql-check --does text --description "Check a SQL migration for data loss" \
      --tools none --body "You check SQL migrations. Name each statement that can lose data. If none can, say so."
    askx @sql-check "is this safe?" -f 004_drop.sql        # try it before you say it works

Five come ready-made and need only their name: `askx agent add review`, `debug`, `plan`, `council`
and `askx-ops`, which looks after the computer and asks before every change. `council` picks up to three of the person's profiles; name others with `--ask`. Tell the
person whom it will ask, because each may cost money.

- `--does` is `text`, `image`, `video` or `decision`. The description is one line and says when to
  use the agent, because that is what a model reads to choose it.
- `--profile NAME` picks where it runs, `--schema` fixes the shape of its answer, `--budget 50k`
  caps it, and `--tools none` keeps it away from the shell: give it tools only if it needs them.
- `--when "weekdays 09:00"` starts it by itself while `askx serve --chat` runs, and `--step TEXT`, repeated,
  gives it messages that are sent one after another in that run. Only add a start when the person asked.
- To share it with a repository, write the same file as `.askx/agents/NAME.md` instead.
- To change one, edit the file that `askx agent show NAME` names. `askx agent remove NAME` deletes it.

## Profiles: which model a call goes to

    askx profile list                                      # every profile: provider, model, what it is the default for
    askx profile show NAME                                 # one, as written
    askx profile add claude --does text --provider anthropic --model MODEL_ID --key-env ANTHROPIC_API_KEY
    askx profile add local --does text --provider openai --url http://127.0.0.1:11434/v1 --model qwen3:4b
    askx profile test NAME                                 # one small live call: does it work?
    askx config set profiles.NAME.model MODEL_ID           # edit one field of a profile
    askx config set defaults.text NAME                     # the profile a call uses when none is named
    askx profile remove NAME

- `--key-env` is the NAME of an environment variable. A key that is not set is found by that name in
  `sec`, if the person has it. Never ask for a key, print one or put one in a command: the person
  sets the variable or runs `sec set NAME`.
- Do not guess a model ID: `askx profile models NAME` lists them for an `openai` server, else ask.
- Adding, editing or removing a profile changes where the person's calls and money go, so do it
  when they asked for it. `askx help profiles` has the providers and every field.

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
  person runs `askx session approve NAME REQUEST_ID`, or `decline`. When a part of
  the request was hidden or cut (`"partial": true`), the person adds `--show` first, which prints all of it,
  secrets too, and the command that approves it. You cannot approve your own call: an approval from
  inside a run is exit 6.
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
