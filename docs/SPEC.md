# askx: specification

Agreed in discussion on 2026-12-19 and built in the milestones of section 18, where section 14
and section 16 record what the build decided. It replaced the earlier surface; there is no
backward compatibility, because nobody depended on the old one.

## 0. If you are the agent building this

Read in this order:

1. Sections 1 to 12: what askx must do.
2. Section 16: the exact formats (config fields, env vars, files, JSON shapes). Where 1 to 12
   and 16 disagree, section 16 wins, and you fix the other in the same commit.
3. Section 17: what the code was when the build started, and what became of each file.
4. Section 18: the build order. Do the milestones in order, one commit or more per
   milestone, each ending with `task check` green.
5. Section 19: the working rules.

Section 14 lists decisions the owner has not made. Each has a default; build the default and
do not stop to ask.

## 1. The idea

askx lets a coding agent, a script or a person use other agents and other models: one call in, one result out, always inside a budget, a policy and
an audit trail. Direct calls come first; agents are a thin layer on top. The same call works
from a terminal, cron, CI, another agent's shell, a server and the Go library.

Three nouns:

- **profile**: where a call goes (provider, key, model, MCP and skills).
- **agent**: what does the work (one markdown file).
- **budget**: how much a run may spend.

## 2. Command surface

```sh
askx "summarize this" -f notes.md        # direct, default text profile
askx "draw the auth flow" -o flow.png    # output type picks the capability
askx -p local "..."                      # pick a profile
askx @reviewer "check this diff"         # agent
askx decide "does this log show a failure?" -f ci.log
```

Flags: `-f` `-o` `-p` `--tools` `--budget` `--approve` `--session` `--schema` `--json` `--stream`

Nouns: `init` `doctor` `config` `profile` `agent` `session` `audit` `serve` `decide`

`@name` calls an agent. It cannot collide with a subcommand and reads the same in the CLI, in
docs and in a prompt.

### Removed

| Gone | Replaced by |
|---|---|
| 13 style names, `preset`, `type` | `provider:` on the profile |
| soul, template, catalog fields | an agent file |
| `--coretools`, `--no-tools`, `--with-tools`, `--no-bash` | `--tools` |
| `--max-cost`, `--max-tokens-budget`, cost flags | `--budget` |
| `--json`, `--full`, `--stream-json` | `--json` (always full) and `--stream` |
| the flat `Request` struct | `askx.Ask(ctx, prompt, opts...)` |
| `askx jev ...`, `type: jev` | `askx decide`, `does: decision` |
| `askx warm` | `askx serve` |

## 3. Types

| Type | Direct call | Returns |
|---|---|---|
| `text` | `askx "..."` | text, or `data` when a schema is set |
| `image` | `askx "..." -o x.png` | a file |
| `video` | `askx "..." -o x.mp4` | a file |
| `decision` | `askx decide "..."` | yes or no, a pick, a ranking, a filtered list |

`does:` may accept speech, music and transcription later; ToolNexus already has those verbs.

### Decide

```sh
askx decide "does this log show a failure?" -f ci.log     # yes, no or unsure; exit 0, 8 or 9
askx decide "which fix is safest?" --pick a.patch,b.patch
askx decide "order by urgency" --rank bug1,bug2,bug3
cat items.txt | askx decide "is this about billing?" --filter
```

Built on the ToolNexus classifier (see section 15). Mapping:

| askx | ToolNexus question | Answer |
|---|---|---|
| yes or no | noul | a probability that it is true |
| `--pick` | choice | one option, with probabilities |
| `--rank` | score per item, then sorted | an ordering |
| `--filter` | noul per item, batched | the items that pass |

A yes-or-no answer has three outcomes, not two. ToolNexus bands a probability as yes at 0.8
or above, no at 0.2 or below, and **unsure** in between; both ends are inclusive. `askx
decide` exits 0 for yes, 8 for no and 9 for unsure, so a script never mistakes "not sure" or
an error for "no". The bands are configurable. They are ToolNexus's `Thresholds`. Its `Ask`,
`Gate` and `Policy` helpers default to other bands (0.30 and 0.70, exclusive at the confident
end), so askx applies `Thresholds` itself and does not use those helpers for `decide`.

A `does: decision` profile names a classifier: `gemini`, or a ToolNexus backend: `typesafe`,
`openrouter`, `cloudflare`, `vercel`, `openai` or `custom`. `defaults.decision` may also point at a text
profile, `-p` may name one, and with no `defaults.decision` it is `defaults.text`; askx then gets the answer shape through a schema. That path is
uncalibrated (the probabilities are not real), and the result says so with `calibrated: false`.

How the four forms are called:

- The prompt is the question. `-f` files and text piped in are what it is about, except for
  `--filter`, where they are the items, one per line (blank lines are skipped). With no prompt,
  text piped in is the question; `--filter` always needs a prompt.
- `--pick A,B` takes at least two distinct options and `--rank A,B` at least two distinct
  items. A name that is a file in the working directory stands for what is in the file (read as
  `-f` reads it); any other name stands for itself. A ranking rates each item on a fixed scale
  of five levels, from "does not fit what the question asks for at all" to "fits it
  completely", and prints the items best fit first; items with equal scores keep the order
  given.
- A pick is **sure** when its confidence is 0.6 or more and its probabilities are not flat
  (ToolNexus's `Thresholds` do not demote a flat pick, so askx reads `NearUniform` itself). A
  pick that is not sure prints `unsure`, exits 9, and keeps its best guess in `data`. A ranking
  and a filter exit 0. A filter keeps the items that are yes: a no and an unsure are both
  dropped, and `data` says which each was.
- An image, audio, a video or a PDF is what a question is about, an option or an item, as text
  is, when the provider takes it: `gemini` takes all of them and a URL of one with `-f`; the
  ToolNexus backends that take images take PNG and JPEG; a text profile takes none. A file the
  profile cannot take is exit 3 before anything is sent. The audit holds a marker, never bytes.
- At most one of `--pick`, `--rank` and `--filter`. `--session`, `--schema` and `--system` are exit 2, because a decision
  has no conversation, answer shape or system prompt of its own; `--tools` and `--approve` are
  accepted and do nothing, because a decision has no tools.
- Each item is a question to the classifier, so a ranking or filter takes at most 1,000 items
  and a pick at most 255 options (ToolNexus's limit), at most 16 questions are in flight, each
  answer is counted in the budget as it arrives, and a spent budget stops the rest (exit 4).
  Any one question that fails fails the call (exit 1), naming the item by its number.
- An agent that does `decision` is called as `askx @NAME "..."` (a yes or no) or `askx decide
  [flags] @NAME "..."`. Its body is the role of the classifier.

### Media

Image and video go through ToolNexus media (v0.32.0, already the pinned version): API clients
for OpenAI, OpenRouter, fal, ElevenLabs and A2E, CLI clients for Grok, Codex and Google's CLI,
a JSON style for any HTTP provider, and custom clients. askx adds no provider code; it maps a
profile to a ToolNexus media client, writes the file to `-o`, and charges the budget.

ToolNexus offers media as typed calls (used for direct calls) and as model tools
(`generate_image`, `generate_video`), which a text call that has tools gets when an image or
video default is configured.

A direct call (`askx "a red fox" -o fox.png`):

- The type is the agent's `does`, else the `does` of the profile named with `-p`, else the
  extension of `-o`: `.png` `.jpg` `.jpeg` `.webp` `.gif` make an image and `.mp4` `.mov` `.webm`
  a video, in any case. The profile is `-p`, else the agent's, else `defaults.image` or
  `defaults.video`.
- `-o` is required, and its extension must be one of the type; a call that disagrees with
  itself (`-p` of an image profile with `-o x.mp4`) is exit 2 and generates nothing. A text call
  or a decision with `-o` of an image or video extension is exit 2 too (name the profile with
  `-p`, or call an image agent), never a text answer written to a file with a picture's name.
- The prompt is text: the prompt words, then each `-f` file, then the text piped in, with a
  blank line between, and no frame or file name round them. The body of an image or video agent
  goes in front of it, since an image model has no system prompt. An image or a PDF (`-f`,
  `Attach`, `Media`, stdin) is exit 2, and so are `--session`, `--schema` and `--system`;
  `--tools` and `--approve` are accepted and have no effect.
- The file is written to `-o` whole or not at all (a temporary file beside it is moved into
  place; a directory that is not there is made). A reply that is only a URL is exit 1: askx
  does not fetch URLs.
- The result has `type` `image` or `video`, an empty `answer`, `files` with the path written and
  `turns` 1 (16.8). A plain call prints nothing on success: the file is the result.

A model's call (`generate_image`, `generate_video`): a text call that has tools gets the tool
of each of `defaults.image` and `defaults.video` that can be used, that is, whose key is set and
which has a price when a USD limit is in force. A profile that cannot be used is not offered,
and the audit record says why, so a model is not given a tool that could only fail. A model's
call is a paid generation, which the policy holds to a decision (section 9); the files are kept
in `$ASKX_HOME/media/RUN_ID/` (16.1) and named in the tool's result, in `files` and in the audit
record. The tools make what the profile makes: `--model` names the model of the text profile and
does not reach them.

## 4. Global config

```yaml
# ~/.config/askx/askx.yaml   (mode 0600)
budget: { tokens: 1m, usd: none }   # per run, shared by the whole agent tree
approve: deny                       # deny | ask | bypass
approve_ttl: 1h                     # how long a stopped run waits for an approval
tools: standard                     # standard | none | freehand | code (own: a profile or agent only)
depth: 3                            # how deep agents may call agents
audit: { content: false, keep_days: 30 }
chat: { enabled: false }            # the chat page of askx serve --chat

defaults:
  text: claude
  image: fal
  video: fal-video
  decision: gate

profiles:
  claude: { does: text, provider: anthropic, model: MODEL_ID, key_env: ANTHROPIC_API_KEY,
            mcp: ~/mcp.json, skills: [~/skills] }
  local:  { does: text, provider: openai, url: http://127.0.0.1:11434/v1, model: qwen3:4b }
  codex:  { does: text, provider: codex-cli }
  fal:    { does: image, provider: fal, model: MODEL_ID, key_env: FAL_API_KEY, cost: 5k }
  gate:   { does: decision, provider: typesafe, url: https://..., key_env: TYPESAFE_KEY }
```

- One profile is one provider, one key, one model and one type.
- A profile keeps its MCP and skills config.
- Keys are env var names only.
- Precedence, everywhere: **flag, then agent, then profile, then global.**

### Config verbs

```sh
askx config                          # show everything
askx config get budget.tokens
askx config set budget.tokens 2m
askx config set defaults.image fal

askx profile list | add | show | remove | test
askx profile add fal --does image --provider fal --key-env FAL_API_KEY --model MODEL_ID

askx agent list | add | show | remove
```

`askx init` writes the first config by detecting installed CLIs, local servers and key env vars.

## 5. Agents

One markdown file. It replaces soul, template and the catalog fields.

```
~/.config/askx/agents/*.md    # global
.askx/agents/*.md             # project, committed with the repo; wins over global
```

```markdown
---
does: text
description: Review a diff for bugs
tools: none
schema: { type: object, required: [ok],
          properties: { ok: { type: boolean }, issues: { type: array, items: { type: string } } } }
---
You review diffs. Report only real defects.
```

Frontmatter: `does`, `description`, and optional `profile`, `model`, `tools`, `schema`,
`budget`. The body is the instructions.

- `does:` alone uses the default profile for that type; `profile:` or `model:` overrides it.
- An agent with a schema is a typed function: the same shape in `data` every time.
- A project agent may name a profile but never define a provider, key, hook or policy, so
  cloning a repo cannot redirect keys or loosen rules.

## 6. Tools (harness)

| `tools` | The model gets |
|---|---|
| `standard` (default) | bash, read, write, edit, grep, glob, webfetch, apply_patch, todowrite, plus MCP and skills (the ToolNexus toolkit; its `question` builtin is not offered, because a headless call has nobody to answer it) |
| `none` | nothing; the bare model |
| `freehand` | FreeHand as designed: `bash` and `history` (to prune its own context) and nothing else, with FreeHand's own prompt; no other builtins, no MCP, no skill tool, no media tools |
| `code` | writes JavaScript that calls the tools |
| `own` | nothing from askx; the program of a `provider: cli` profile works with its own tools |

Image, video and decision calls ignore `tools`; a text call with `standard` or `code` tools may
also be given `generate_image` and `generate_video` (section 3). Under `freehand` a profile's
`mcp` and `skills` and the media tools are not offered: the model reaches what it needs through
`bash`, and the askx skill is one line in the system prompt that says to run
`askx help composition` and `askx agent list`.

`own` is for a CLI whose own tools are the point, such as one with web search. It is refused (exit
3) on any other provider and as the global `tools:`. The program gets the system prompt, the earlier
conversation and the request in plain words, and what it prints is the answer. It runs exactly once:
no reply repair and no second try for a schema, since that would do the task again. askx's approval,
deny list and guard do not reach what the program does; the audit record's `approve` is
`bypass (own tools)`. A request to `askx serve` cannot ask for it, only step down from it to `none`.

## 7. Composition

Every run gets the **askx skill**. It costs one line of context until needed; then the model
reads it and runs `askx @agent "..."` through the shell. Composition is the CLI calling
itself, so it is the same mechanism inside askx, inside Claude Code or Codex, in `code` mode
and in CI. `--tools none` has no shell and cannot compose.

A child askx process inherits through the environment (16.5):

- the run ID, and with it the **budget ledger** for the whole tree,
- the **policy**, which a child may tighten but never loosen,
- the **depth**, refused past the limit.

The skill reaches the model as ToolNexus's `skill` tool, from the text of `SKILL.md` compiled
into askx: the system prompt carries one line for it, and the model loads the rest when it
needs it. What it loads ends with the agents visible from the workdir, one line each from their
`description`, so it knows which `@name` it can call; past 30 the list says to run
`askx agent list`. The same file is what `askx init` puts into the hosts. The first install does it too: the
install scripts and the npm package run `askx init --hosts`, the same step, `ASKX_NO_HOSTS=1` stops
them, and a failure there is reported and does not fail them.

`askx serve` also exposes every agent as an MCP tool for hosts that prefer that.

## 8. Budget

**Tokens are the recommended budget.** Prices change often and differ by provider; a token
count does not. USD is optional and off by default.

```sh
askx --budget 200k "..."
askx --budget '$0.50' "..."
askx config set budget.usd 10
```

- Default: 1,000,000 tokens per run, covering every nested call. A child may be given a
  smaller share (`--budget`, an agent's `budget`); a share counts what the child and the calls
  it started spend, while the limits of the run still hold the total (16.6).
- Metered backends use reported counts. Unmetered backends (agent CLIs, ACP, native Devin)
  are estimated from the text sent and received and marked `estimated`.
- A generation is counted when it is made, as a turn. Tokens: the provider's count when it gave
  one, else the profile's `cost` times the units (1 per image; for a video the seconds asked
  for, else the length in its MP4 or MOV header, rounded up, else 1 with a warning), marked
  `estimated`, else 0 with a warning in the audit record. USD: the cost the provider reported,
  used as it is, else the profile's price `unit` (or the hook's) times the units. A generation
  that failed is not counted. There must be room before one starts, and one that ends over a
  limit is delivered (written to `-o`, or handed to the model) and stops the run with exit 4.
- Reaching either limit stops the run with exit 4, keeping partial usage in the audit record.
  The total is checked before each turn (a total already at the limit leaves no room for
  another) and after it (a turn that ends over the limit stops the run before its tools run).
- A limit is unlimited only when set to `none` explicitly.

Known gap: when an external CLI runs its own tool turns, askx sees only the prompt and the
final answer, so the estimate can undercount heavily.

### USD and the price hook

askx ships no price table. The user supplies prices; askx asks for them, caches them and does
the arithmetic.

The rate for a call is resolved in this order, first match wins:

1. the cost the provider reported for that call (used as is),
2. the **price hook**, through the cache,
3. the profile's `price`,
4. the global `default_price`.

Nothing is counted as free, so an unpriced profile cannot slip under a USD limit. A rate of
zero is not a price: `default_price` as shipped and a profile left at placeholder zeros price
nothing. A call that nothing prices reports `usd: 0` with `usd_source: none`, and when a USD
limit is in force askx refuses it before the first turn (exit 3, naming the profile), even
where the provider would report a cost, because it could not otherwise know that the limit
holds. Every profile of a `fallback` chain is checked. The cost a provider reports is read
from the reply to a call that is not streamed, on the OpenAI wire (the `usage.cost` field some
gateways add); a streamed call and the Anthropic wire show askx no cost, so they are priced
from rates. A turn costs `(in - cached) x in-rate + cached x cached-rate + out x out-rate`
per 1M tokens, and cache writes count as input.

```yaml
price_hook: ~/.config/askx/price.sh        # global config only
price_ttl: 24h                             # how long a hook answer is cached
default_price: { in: 0, out: 0 }           # USD per 1M tokens; set real numbers yourself
profiles:
  claude: { ..., price: { in: 0, out: 0 } }
  fal:    { ..., price: { unit: 0 } }       # per image or per second
```

The hook is any executable the user writes. askx writes one JSON object to its stdin saying
what it is about to price, and reads the rates from its stdout:

```json
{"provider":"anthropic","model":"MODEL_ID","does":"text","profile":"claude","url":""}
```

```json
{"in":3.00,"out":15.00,"cached":0.30}
```

For image and video the answer is `{"unit":0.04}`: USD per image or per second. Token rates
are USD per 1M tokens; `cached` is optional and defaults to `in`. (Numbers here are examples.)

- **Cache:** the answer is stored per provider, model and type for `price_ttl`, so the hook
  runs once per model, not once per call. `askx config price --refresh` clears it;
  `askx config price` shows what is cached and where each rate came from.
- **Failure:** the hook has a short timeout. On error, timeout or bad output askx uses the
  last cached answer if there is one, otherwise falls through to step 3, and records the
  failure in the audit log. A failure is not cached, so the next call asks again.
- **Trust:** it can only be set in the global config, never by an agent or a project file.
- **Library:** the same thing as a function,
  `askx.Price(func(Model) (Rates, bool))`, with the same cache.

## 9. Policy and approval

Global, in one place.

- `deny` (default): a secure operation ends the run with exit 6. Safe for scripts.
- `ask`: pause and ask first.
- `bypass`: allow without asking; still audited.

Rules:

- Agents and child runs can tighten but never loosen.
- The destructive-command deny list is separate and is refused in every mode: `ask` does not
  put it to anyone and `bypass` does not lift it. `sudo`, `mkfs` and the rest stay refused
  unless that list is turned off on its own.
- Secure operations, which is what `ask` asks about: a file tool that reaches outside the
  workdir (a read as much as a write, and a `bash` call whose `workdir` is outside it) and paid
  generation, which is a model's call to `generate_image` or `generate_video`, or an `askx` image
  or video call that a model's shell started inside a run (the run ID of section 16.5 is set).
  A person's own `askx ... -o x.png` at the top is the person's command and is not held to this.
  A destructive shell command is the deny list's: under `ask` it is refused, not asked.
  Under `deny` each of these ends the run (status `denied`, exit 6), a `read`, `grep` or `glob`
  outside the workdir as much as a write: it is never left to the model as a tool error.

`--approve deny|ask|bypass` sets the mode for one call. It can tighten the global setting but
not loosen it unless the caller is the user at the top of the run.

### How `ask` works

`ask` is the ToolNexus suspension protocol (section 15). askx's before-tool hook already
decides allow or deny for every tool call; under `ask` it returns a pending `approval`
request instead of a denial. The tool has not run at that point. There are two ways it is
answered.

Under `ask` ToolNexus's own confinement of the file tools is off, because it would refuse an
approved call before it ran. askx holds `read`, `write`, `edit`, `multiedit`, `grep`, `glob`,
`apply_patch`, `notebook_edit` and the `workdir` of `bash` to the workdir itself: a call that
reaches outside it (symlinks resolved) is asked about, and a call inside it is allowed without a
question. A call a script makes inside code mode cannot be paused, so it is never asked: it is
denied.

**Inline: someone is there to answer.** askx gives the ToolNexus client a resolver.

1. **Terminal:** when stdin and stderr are both terminals, the resolver prompts on stderr: the
   request, the arguments, whole, with secrets scrubbed, and `approve? [y/N]`. When a part was
   scrubbed, `show` prints it, and only then is `y` taken. `y` or `yes` approves;
   anything else, and end of input, declines. A pipe is not a terminal, so a script is never
   asked, and a call that belongs to a run (16.5) has no terminal of its own.
2. **Library and stream:** the resolver is the caller's `askx.OnApproval`; `--stream` emits a
   `pending` event carrying the request before waiting.

Questions are put one at a time. The wait ends at the request's lifetime: past `approve_ttl`
the call is declined as expired. Everything that leaves the process (the prompt, the `pending`
event, the request given to the callback, the result object) holds the arguments with secrets
scrubbed. The audit record holds the answer (`approved`, `declined` or `expired`) and who gave it
(`terminal`, `callback` or `session`).

On yes, ToolNexus runs the tool itself, once, without going back through the hook. That holds
because the hook raised the request; a request raised from inside a tool would run the tool a
second time. On no, the model sees a declined result (`declined/expired: ` and the request's
prompt) and carries on; the reason a person typed is not passed to the model on this path.
Other tool calls in the same turn are unaffected.

**Stop and resume: nobody is there.** With no resolver the run halts with status `pending`,
the transcript and the request.

```sh
askx --session build "deploy the staging branch"
# exit 7; prints the object of 16.8, without --json too, with the request in "pending":
#   {"status":"pending","session":"build","pending":{"id":"...","kind":"approval",
#    "prompt":"Approve the call to bash?","data":{"tool":"bash","arguments":{...}}},...}
askx session approve build REQUEST_ID          # or: askx session decline build REQUEST_ID "reason"
```

- A session is required, and so is a run that can stop: `tools: standard`, not an ACP profile.
  Anywhere else, and for a call inside code mode, `ask` with no resolver behaves as `deny`
  (exit 6), and the refusal says how to get an answer. It names `--session` only for a run that
  a session would stop (`tools: standard`, not an ACP profile).
- The request has a lifetime (`approve_ttl`, default 1h). After it, an approval is refused
  (exit 6); a decline is still taken and clears the file.
- The request ID must match the one stored, so a stale or misrouted approval cannot be
  applied to a different call (exit 2, as for a session that is not waiting).
- What the run printed has secrets scrubbed and each text argument cut at 1,000 bytes, and the call
  that runs has neither. So a request that was not printed whole (`"partial": true` in `pending`) is not
  approved by its ID alone: exit 6, nothing runs and it still waits. `askx session approve NAME ID
  --show` prints all of it, secrets too, runs nothing, and ends with the command that approves it:
  the same with `--seen CODE`. The code stands for the request ID and its arguments as they are
  stored; a wrong one is exit 6 for any request. From inside a run `--show` is exit 6. A request that was
  printed whole is approved by its ID.
- An approval is for a person: given from inside a run (`ASKX_RUN_ID` is set) it is exit 6, so
  a model cannot approve its own call with `bash`. A decline has no such limit.
- A session that is waiting takes no new prompt: a call that names it is exit 7 with the request
  it is waiting on.
- The pending file keeps the real arguments (mode 0600), because the approved call must run as
  asked; every view of it that leaves the process has secrets scrubbed, except where a person asks
  for all of it to decide (`show` in the terminal, `--show`, the chat page). The run is continued as
  the same run: the run ID, depth, mode, workdir, schema and budget are those it stopped with.

What askx must do to resume correctly, because of how ToolNexus resumes (section 15):

- ToolNexus does **not** run the tool on a stored-transcript resume. The host supplies the
  output. So on `session approve`, askx runs the approved call itself, under the same workdir and
  deny-list rules, and hands the output back.
- On resume ToolNexus discards every tool result of the halted turn and rebuilds them from
  what the host supplies. The calls of a turn run in the order the model emitted them
  (consecutive read-only calls may overlap), and the whole turn finishes before the run
  halts, so siblings both before and after the halted call have already run. The saved
  transcript keeps only the results up to and including the halted call. askx must therefore
  **store every tool result of the turn by call ID** in the after-tool hook, which does not
  run for the halted call, and supply all of them on resume. A missing one becomes an error
  result, and the model would likely repeat the call.
- A plain decline marks every call of the turn as declined, including siblings that
  succeeded. askx instead answers with the real sibling results and an error result for the
  declined call only: `declined: REASON` when the person gave a reason, else
  `declined/expired: ` and the request's prompt.
- If a turn holds several calls needing approval, only the first halts the run, and the
  others get no result. askx supplies an error result of its own for each ("not run: this
  call needs its own approval; call it again if it is still wanted") instead of ToolNexus's
  "no result supplied" text. The model then issues the call again under a new call ID, and
  that call halts as its own request: one approval per round. An approval names one call ID,
  so it cannot be reused for the repeat; ToolNexus refuses the mismatch.
- The deny list is checked again when the approved call runs, so a pending file edited by hand
  cannot carry a refused command: that call is not run and the run ends as denied (exit 6).

Nothing is executed twice on this path. If the run fails after the approved call has run
(the endpoint is down), the result is kept in the pending file, so approving again continues
without running the call a second time.

MCP elicitation uses the same request and answer types, so it follows the same two paths.

### ACP agents

ACP profiles do not take part in suspend and resume. An ACP session is started in
bypass mode when the agent has one (an agent that lists no modes, such as OpenCode, Freehand
or Grok, refuses `session/set_mode` with -32601 or -32602 and is started again without a mode)
and its permission requests are answered with allow, as today. This is a
deliberate limit for now: an ACP agent keeps its own context, so stopping it in one process
and resuming it in another is hard to get right.

- The tools askx itself runs for an ACP profile still go through the deny list, workdir
  rules and audit. Under `ask` they can be put to a resolver but never stop the run: with none,
  `ask` is `deny` for them.
- `approve: ask` has no effect on what the ACP agent does inside its own session. The audit
  record marks such runs `"approve":"bypass (acp)"` (16.10) so this is visible.
- Under `approve: deny`, an ACP profile still runs. A user who wants strict approval should
  use an API profile.

### Optional risk guard

```yaml
guard: off        # off | on; uses defaults.decision
```

ToolNexus ships a ToolGuard that rates each tool call on a four-level rubric (harmless,
reversible, consequential, destructive) and returns allow, ask or deny: harmless and
reversible allow, consequential asks, destructive denies, and a rating the classifier is not
sure of (confidence of 0.7 or less) asks whatever the level. When `guard` is on:

- it runs after the fixed rules and can only **raise** a decision (allow to ask or deny, ask
  to deny), never lower one. If the fixed rules deny, the guard is not consulted;
- a classifier error counts as deny (askx builds the guard fail-closed; ToolNexus refuses a
  guard that is given no setting);
- each check is a decision call charged to the budget and written to the audit record. The
  verdict carries no token counts; they come from the classifier's `OnMetric` event, and a
  classifier that reports none is charged an estimate from what was sent. A check runs only
  while the budget has room: a run whose budget is spent stops (exit 4) before the next one;
- it applies in every mode, `bypass` included, because turning it on is the choice to be asked:
  a rating that asks goes to a resolver or stops the run, and is denied where nobody can
  answer; a rating that denies denies. The reason (`guard: medium risk`) is in the call's
  record, for a call it allowed too;
- what is sent to the classifier is the tool's name and description and its arguments, with
  secrets scrubbed and cut at 2,000 bytes. A decision profile is rated through the ToolNexus
  classifier; a text profile is asked for the answer through a schema in a nested `tools: none`
  call that is a child of the call it rates (its own audit record, depth plus one), and its
  answer is not calibrated.

`guard: on` needs `defaults.decision`: without it the config is exit 3, and `askx config set
guard on` fails until one is set.

The ordering is askx's to enforce. ToolNexus's `AsHook(next)` runs the guard first, an ask
never reaches `next`, and an approved call then runs without going through the before-tool
hook again, so a fixed rule placed in `next` would be skipped. askx calls the guard's `Check` itself, after
its own rules, and turns an ask into its own approval request.

ToolNexus is explicit that a classifier interprets and never authorises. The fixed rules
(deny list, workdir, paid generation) remain the control; the guard is an extra net.

askx is an accident guard, not a sandbox. Isolation is the container's job.

## 10. Audit

Always on. An agent cannot disable it.

```sh
askx audit                # the last run as a tree: who called whom, what each spent
askx audit list           # the last 20 runs, one line each, the newest last
askx audit show RUN_ID    # one run as a tree; the ID may be that of any call in it
askx audit show RUN_ID --json
```

Each record: run and parent IDs, agent, profile, type, tokens and USD with the `estimated`
flag, how the USD was priced (reported, hook, profile, default), every tool call with its
allow, deny or ask decision, approvals, files produced, exit code. Keys and base64 payloads
are never written. `audit.content` controls whether prompts and answers are logged.

A call writes its record when it ends, so the records of the calls below it come before its
own. A run is the records that share a `run_id`, and a call is the child of the call whose ID is
its `parent_id`, so a run is a tree. `askx audit` draws it, the top call first and under each
call the calls it started. Each call shows what its own record says it spent, and the line above
the tree is the sum:

```
run 4f2a9c01d3b7e855  3 calls  ~5,020 tokens  $0.0190
8c1d0e2fa77b3a40  @review (claude)  text  ok(0)  12.4s  3,800 tokens  $0.0150 (profile)
|  tool bash  allow  askx @lint src/main.go
|  tool bash  allow  askx -p claude --tools none "is this safe"
+- 1d7b44a0c2e9f301  @lint (cheap)  text  ok(0)  2.1s  ~900 tokens  $0.0040 (profile)
\- 9a30c5d1e8f24b67  claude  text  error(6)  1.5s  320 tokens  usd -
      error policy denied: sudo -n true
```

A `~` says the token count is an estimate (16.7). `usd -` says nothing priced the call, which
is not a cost of zero (section 8); in the line above the tree it says nothing priced any call
of the run. Below a call, one line each: its tool calls with the decision about each and the
reason, its approvals, its files, a fallback that was followed, its warnings and its error. A
call whose parent wrote no record (it is still running, or was killed) is drawn as a top call.
With no records, `askx audit` says `no audit records yet` and exits 0. The `--json` shapes are in
16.10.

## 11. Server and library

```sh
askx serve        # foreground; loopback, and always a bearer token
```

- HTTP: the same Ask call as the CLI.
- MCP: every agent as a tool.
- Keeps ACP and CLI sessions warm: one process for each askx session, closed after 10 minutes
  with no call, when a call on it fails or is cancelled, and when the server stops. A call with
  no `session` starts its own process, as on the command line.
- A request may lower the server's budget and `tools` mode, never raise them. It has no field
  for the approval mode, the deny list or the working directory, so it cannot loosen policy, and
  it names files only inside the directory the server was started in.

```go
c, err := askx.New(askx.Budget(200_000)) // ErrConfig when askx.yaml cannot be used
res, _ := c.Ask(ctx, "summarize this", askx.File("notes.md"))
img, _ := c.Ask(ctx, "draw the auth flow", askx.Agent("diagram"), askx.Out("flow.png"))
ok,  _ := c.Decide(ctx, "does this log show a failure?", askx.File("ci.log"))
```

One client holds config, budget, policy and the price function, so nested calls share them.

## 12. Exit codes

| Code | Meaning |
|---|---|
| 0 | ok; for `decide`, yes |
| 1 | model, endpoint or tool failure |
| 2 | bad flags or no input |
| 3 | config or profile problem |
| 4 | a limit stopped the run (budget, turns, depth) |
| 5 | reading input or writing output failed |
| 6 | policy denied a tool call |
| 7 | needs approval; resume with `askx session approve` or `decline` |
| 8 | `decide`: no |
| 9 | `decide`: unsure |

0 to 6 are unchanged from today. `if askx decide ...; then` is true only for yes; no, unsure
and errors all fall to the else branch, and the code says which. A `--pick` that is not sure is
9; a ranking and a filter are 0 (an empty filter is 0 with nothing printed).

The turn limit of exit 4 is the one ToolNexus has, 10 turns of the tool loop; askx sets none of
its own. A run that reaches it ends with status `incomplete` and the error
`stopped by limit maxTurns before an answer`, and keeps the calls it made.

## 13. Tests

The design leans on ToolNexus behaviour that was first read from source. A test suite with
mock backends (milestone 0) pins that behaviour down, so nothing has to be rediscovered or
redone. No test needs a network, a key or an installed CLI.

### Mocks

| Mock | What it is | Used for |
|---|---|---|
| Mock LLM | a local HTTP server that speaks the OpenAI and Anthropic wire formats and replays a script of turns (text, tool calls, usage numbers) | every loop, budget, approval and schema test |
| Mock ACP | a child process speaking ACP JSON-RPC over stdio, scripted the same way, able to send permission requests | ACP bypass, estimates, warm sessions |
| Mock CLI | a small executable that prints a scripted answer | unmetered estimates, child-process inheritance |
| Mock classifier | ToolNexus's static recorded-answers mode | `decide`, the risk guard |
| Mock media | a ToolNexus custom media client that returns a fixed file and optional usage | image and video, per-unit cost |
| Mock price hook | a script that returns fixed rates and counts its calls | price order and cache |

The kit is `internal/askx/testkit`. The fake ACP agent and fake CLI in `adapter_test.go` now
run on it; the older scripted HTTP servers in other tests move onto it as each of those tests
is rewritten. The kit imports ToolNexus and the standard library only, never `internal/askx`.
A helper process is the test binary started again with `testkit.Main` in its `TestMain`, so it
needs no build step and works on Windows.

### Layer 1: ToolNexus contract tests

These test ToolNexus only. They confirm each claim in section 15 and fail loudly when a
ToolNexus upgrade changes one. They run against both wire formats wherever the claim is about
a model loop.

- A before-tool hook returning a pending request halts the run with status `pending`, the
  request and the transcript, when no resolver is set.
- With a resolver and a yes, the tool runs exactly once and the hook is not consulted again;
  a request raised from inside a tool, by contrast, runs the tool twice.
- With a resolver and a no, the model receives a declined result and the run continues.
- `RunWithAnswer` refuses an answer whose ID does not match.
- `RunWithAnswer` does not run the tool; a yes with no output is an error.
- A single output lands on the first call of the turn, not the halted one.
- Results supplied per call ID land on the right calls; a missing one becomes an error result.
- Sibling calls in the halted turn, before and after the halted call, have already run by the
  time the run halts, and the after-tool hook saw their results.
- A plain decline marks every call of the turn as declined.
- Two approval-needing calls in one turn halt one at a time: the second halts only when the
  model repeats it, and the first approval cannot be reused for it.
- A stream emits `pending` before the resolver is asked.
- The stored-conversation path (`AskWithAnswer`) replaces the placeholder result on resume.
- An ACP permission request is auto-allowed when no handler is set, and a mode set on the
  session reaches the agent.
- Classifier: a yes-or-no answer bands to yes, no and unsure at the documented thresholds,
  inclusive, and `Ask` bands differently; choice and score answers decode; a flat pick is
  flagged; the static mode needs no network; a batch keeps its order, fails as a whole and
  bounds its concurrency; an invalid reply fails closed; the calibrated flag survives.
- Tool guard: each rubric level maps to allow, ask or deny; a rating that is not sure asks; a
  classifier error is deny when set to fail closed; `AsHook` runs the guard before the hook it
  wraps; the cost of a check arrives through `OnMetric`.
- Media: a custom client's file comes back through the typed call and through the
  `generate_image` tool; reported usage is passed through, and is nil when none was reported;
  "unavailable" falls to the next client and an error does not; an argument that is not
  canonical is refused; a media failure through a tool is an error result.

### Layer 2: askx behaviour tests

One group per spec section, written against the new surface as it is built.

- **Config and profiles (4):** precedence of flag, agent, profile, global; `config get/set`;
  a project agent cannot define a provider, key, hook or policy.
- **Agents (5):** `@name` resolution, project over global, `does:` picking the default
  profile, schema returned in `data`.
- **Tools (6):** each of `standard`, `none`, `freehand`, `code` gives the model the expected
  tool list.
- **Composition (7):** a child process shares the parent's ledger; a child cannot loosen
  policy; depth past the limit is refused; a shell call to `askx` cannot escape the budget.
- **Budget (8):** token limit stops at exit 4 with partial usage kept; unmetered backends are
  estimated and marked; media charges per unit; USD order is reported, hook, profile, default;
  the hook is cached for `price_ttl` and survives a hook failure; nothing is priced as free.
- **Approval (9):** deny exits 6; terminal and callback approve inline; stop exits 7 and
  `session approve` resumes with the tool run once and sibling results intact; decline affects
  only the declined call; an expired or mismatched ID is refused; ACP runs in bypass and is
  marked so in the audit record.
- **Decide (3):** exit 0, 8 and 9; `--pick`, `--rank`, `--filter`; `calibrated: false` on the
  text-profile fallback.
- **Audit (10):** the run tree with parent IDs; `list` and `show`; every decision recorded;
  keys and base64 never written; an agent cannot disable it.
- **Server (11):** loopback and token by default; a request can lower but not raise budget and
  policy; agents listed as MCP tools; one warm process for each session, closed when idle, when
  a call on it fails or is cancelled and when the server stops, and a call it makes belongs to
  the run of the call it is serving.

### Rules

- Layer 1 is written first, before any askx code changes. If a test contradicts the spec, the
  spec is corrected, not the test.
- Every spec statement about behaviour gets at least one test, named after the section:
  `TestS<section>_<Area>_<Claim>`, for example `TestS9_Guard_UnsureAsks`. Layer 1 lives in
  `internal/askx/testkit`; the mocks have their own tests there (`TestMock...`).
- The suite runs in the existing local gate (`task check`).

## 14. Undecided, with the default to build

| Question | Default to build |
|---|---|
| Does `askx serve` get a background mode? | No. Foreground only. |
| Does an external CLI's own agent ("native" mode) survive? | Yes, since 0.7.3, as `tools: own`, and only where a `cli` profile or its agent asks for it (section 6). Otherwise CLI profiles run askx's tools. |
| Does a follow-up continue the last session? | No. Only with `--session`. |
| Automatic agent or model routing? | Not built. |
| `default_price` numbers | Ship none (0), and document that a USD budget needs prices or a hook. |

If the owner overrules one, it is a follow-up change, not a blocker.

Decisions taken while building, each the safer reading of the text above:

| Question | Built |
|---|---|
| What `approve: bypass` lifts | Only workdir confinement for the file tools. The deny list stays unless `deny_list: off`. |
| A profile's `budget` against the config's | The lower of the two; a flag overrides both, except inside a run tree (16.5). |
| `askx config set` of a value that breaks the config | Exit 3 and no write; an unknown key is exit 2. |
| An ACP agent's permission mode | askx starts it in `bypass` so it never waits on a prompt nobody can answer; askx's own policy still applies to the tools it hosts. The audit record's `approve` is `bypass (acp)` (16.10). |
| What `ask` asks about | A file tool that reaches outside the workdir (a read as much as a write, symlinks resolved, and a `bash` `workdir` outside it), a destructive tool's write to a hardlinked file, a call the guard rates as ask, and paid generation (a model's `generate_*` call, or an image or video call its shell starts inside a run). The deny list is never asked: `ask` does not put it to anyone and `bypass` does not lift it. Less access over convenience. |
| ToolNexus's confinement of the file tools under `ask` | Off, because it would refuse an approved call before it ran; askx's gate holds the same tools to the workdir and asks instead. Under `deny` ToolNexus still confines them, and askx's gate decides first: any file tool that reaches outside the workdir, a read as much as a write, ends the run as denied (exit 6). Under `bypass` nothing confines them (section 9). |
| `ask` where nobody can answer | `deny` (exit 6), and the refusal says what would give an answer (`--session` only where the run could stop on one). Someone can answer when stdin and stderr are both terminals, or the library has `OnApproval`, or the run is `tools: standard` with `--session`, where it stops. An ACP profile, a freehand or code run and a call inside code mode never stop. |
| A request of another kind than `approval` | Not answered: exit 1, "a tool asked for input (KIND): askx answers only the approvals it raises". MCP elicitation (section 9) is not built. |
| A reason given when declining | On the stop path the model reads `declined: REASON`, and `declined/expired: PROMPT` with none. Inline, ToolNexus drops the reason and the model reads `declined/expired: PROMPT` (section 9). |
| `session approve` from inside a run | Exit 6: an approval is for a person, and `ASKX_RUN_ID` set is how askx knows it is not one. A decline is not limited, because it only refuses a call. |
| A session with nothing pending, another request ID, or an expired request | Exit 2 for the first two; an approval of an expired request is exit 6, and a decline is still taken and clears the file. A prompt to a session that is waiting is exit 7 with its request (once it expired, the message names `session decline`). |
| A session named `NAME.pending` | Refused (exit 2) as `--session` and by every session subcommand except `approve` and `decline`: the pending file is not a conversation. `session list` skips pending files and `session delete` removes the one of the session it deletes. |
| What the pending file holds beyond 16.9's first fields | What a run in another process needs to go on as the same run: `parent_id`, `depth`, `approve`, `model` (the one asked for), `workdir`, `system`, `schema`, `out`, and `result` once the approved call has run (so an approval retried after a failed continuation does not run it twice). 16.9 lists them. |
| The deny list when an approved call runs | Checked again, because the pending file may have been edited and the list is the one rule nobody can waive. |
| The guard under `bypass` | It raises there too (section 9): turning it on is the choice to be asked. Where nobody can answer, an ask is a denial. |
| `guard: on` without `defaults.decision` | Exit 3 when the config is read, naming the key, so `config set guard on` fails until a decision profile is set. |
| The key of a decision profile | Read from the process environment by name, as ToolNexus's classifier reads it, so a key that is only in askx's `.env` is not found: exit 3 before any call, naming the variable. `askx doctor` and `profile test` look in the same place, so they never call a profile healthy that a call would refuse. |
| A guard check on a text profile | A nested `tools: none` call under a schema, a child of the call it rates (its own audit record, depth plus one), so it needs room in `depth`; its answer is not calibrated. A check that cannot run is a denial. |
| An image or a PDF for a profile that cannot take one (a one-shot `cli` profile other than `claude-cli` and `codex-cli`, or `devin`) | Exit 3 naming the profile, before the CLI or any model is called, so nothing is sent and nothing is spent. It is a profile problem, not a model failure, so a `fallback` is not tried. |
| The instructions of a call in a `--session` | The call's own: the body of its agent, `--system`, or the default. The stored system prompt is replaced, because an agent that joins a conversation must work as itself; the messages and their IDs stay. A run that continues after an approval keeps the one it had. |
| A call in a `--session` that fails | The session is left as the call found it: a call that ends with any exit but 0 or 7 stores neither its prompt nor a part of its work, and a session its first call would have started is not created. So the next call does not carry a prompt that got no answer, and a `fallback` does not find the prompt there twice. A run that stops for approval (exit 7) is stored, because it continues; a run continued by `session approve` is not rolled back. |
| A call stopped by SIGINT or SIGTERM (Ctrl-C, `timeout`) | The signal cancels the call, which ends as exit 1 with status `error` and the error `cancelled before an answer ...`, prints its result and writes its audit record, because every call is recorded (section 10). Exit 1 and not 4: 4 is a limit of askx that stopped the run, and a signal is not one. No fallback is tried. A second signal ends the process at once, with no record. The same holds for a library call whose context is cancelled. |
| What `askx doctor` reaches over the network | No hosted provider, unless `--live` is given. For a profile whose `url` is on localhost it sends one `GET {url}/models` to see that the local server answers; nothing else is sent anywhere, and no model is called. |
| A profile that fails its checks (a `cli`, `acp` or `claude-acp` with no `command`) | `profile add` and every command that loads the config refuse it with exit 3, naming the key. |
| How far up the walk for project agents goes | To the first directory with a `.git`, or the home directory (16.1). Less reach than "to the root". |
| Which agents `agent export` and `install` write into the person's own host directories | The global ones. A project agent is exported only with `--dir`, into the directory named (16.0). |
| `agent add` and `agent remove` on project agents | Not built: they write only global agents. A command that a model can run does not plant files in a repository. |
| A word starting with `@` that is not an agent name | Exit 2 (16.0), not a prompt. |
| What makes a call an image or a video | An agent's `does`, else the `does` of the profile named with `-p`, else the extension of `-o` (section 3). The profile never changes what `-o` says, and `-o` never changes what the profile does: a disagreement is exit 2 and generates nothing. Less spend over a guess. |
| `-o` on a call that is not image or video, with a picture's extension | Exit 2: a text answer is not written to a file that looks like a picture. |
| What a media prompt is made of | The words, each `-f` file and the text piped in, joined by a blank line, with no `<file>` frame and no name, so nothing that names a local file is sent to a provider. The body of an image or video agent goes first, because an image model has no system prompt to put it in. |
| An image or a PDF given to an image or video call | Exit 2: ToolNexus's image and video calls take text. One picture given with `-f` to a video call is what the video starts with; only a `fal` profile whose model is not a text-to-video one can take it, any other is exit 3 before anything is paid for. `--session`, `--schema` and `--system` are exit 2; `--tools` and `--approve` are accepted and ignored, as for a decision. |
| Where a direct call's file goes | Only to `-o`, written whole or not at all. The call asks ToolNexus for the bytes inline, so nothing else is saved anywhere. A reply that is only a URL is exit 1: askx makes no request of its own to an address a provider names. When a reply holds more than one file the first is written and the audit record says how many there were; one of another MIME type than the call's is written with a warning. |
| Where the files of a model's `generate_*` call go | `$ASKX_HOME/media/RUN_ID/`, mode 0700, made when the run's first generation starts (a call that makes none leaves nothing) and never in the working directory, because nobody asked for a file there. What a client saved elsewhere stays where it is. The directories that nothing has been written to for `audit.keep_days` days are deleted when a run makes one, as the audit files are. |
| When a media tool is offered | When the profile of `defaults.image` or `defaults.video` can be used: its key is set, its client can be built and, with a USD limit in force (the call's own or its run's), a price resolves for it. If not, it is not offered, and `warnings` says why, so a model is not given a tool that could only fail. A call with `--tools none` has none. |
| Paid generation under each mode | A model's `generate_*` call is denied under `deny` (exit 6, `paid generation: generate_image` and what would allow it), put to a person under `ask` (and a denial where nobody can answer, as for any call), and allowed under `bypass`. A direct image or video call that starts inside a run was started by a tool of that run, so a model's shell reaches a generation as much as its tool does: it is made only under `bypass` (exit 6 before anything is made otherwise, and under `ask` it says nobody can be asked inside a run). A person's own call at the top is not held to it. Less spend over convenience. |
| The units of a video | The `seconds` the call asked for (the argument of a tool call), else the length in the movie header of an MP4 or MOV file, rounded up to a whole second, else 1 second and a warning. askx reads no other format. |
| A generation that ends over a limit | It is delivered, and the run stops with exit 4. The check is before it starts: with no room it is not made. Throwing away a file that was paid for would be paying twice. |
| A generation that fails | Not counted, because nothing was reported. Exit 1, so a `fallback` is tried; a key that is not set is exit 3 and is not tried elsewhere. Neither the error nor the record holds a key. |
| `profile test` of an image or video profile | No live call, because a generation is paid for: it runs the checks that cost nothing, exits 0 when they pass, and prints the command that makes one. |
| A media key | Read by name, from the process environment and then `$ASKX_HOME/.env`, as `key_env` says, else the variable the provider's client reads (`OPENAI_API_KEY`, `OPENROUTER_API_KEY`, `FAL_API_KEY`, `A2E_API_KEY`). The CLI providers need none. Exit 3 naming the variable, before any call. |
| Video from `openrouter`, `codex-cli` and `agy-cli` | Not offered: their ToolNexus clients make images only, so 16.3 lists them for images and `does: video` with them is exit 3 when the config is read. |
| `askx decide @AGENT` | Built, for a `does: decision` agent only (a text agent is exit 2), because the library has `Decide` with `Agent` and `Pick` together and the CLI has no other way to pick with an agent (16.0). |
| What a name given to `--pick` or `--rank` stands for | A name that is a regular file in the working directory stands for its text, read as `-f` reads it (an image, a PDF or a file that is not text is exit 2); any other name stands for itself. A choice question tells its options apart only by their descriptions, so a plain name is described as `Pick "NAME": it is the answer.` and not left as its own id (ToolNexus warns that such a choice ranks at chance). |
| How many items a decision takes | At most 1,000 for `--rank` and `--filter`, 255 for `--pick` (ToolNexus's limit), at least two distinct for `--pick` and `--rank`. Each item is a call, so the cap is the number of calls one command can make; the budget stops a run sooner. Less spend over convenience. |
| When a pick is sure | Confidence of 0.6 or more (ToolNexus's `Thresholds`) and probabilities that are not flat (`NearUniform`, which `Thresholds` ignores). Anything else is exit 9 with the best guess in `data`, never a pick presented as certain. |
| What a filter keeps | The items that band as yes. A no and an unsure are both dropped; `data.items` says which each was, so a script that wants the unsure ones can have them. |
| What `-f` and stdin are to a decision | What the question is about, except for `--filter`, where they are the items. With no prompt words, text piped in is the question. An image, audio, a video or a PDF is one piece of evidence, or one item of a filter. |
| `--session`, `--schema` and `--system` on a decision | Exit 2. A decision has no conversation, no answer shape of its own to validate and no system prompt to replace: its role is the body of the decision agent. `--tools` and `--approve` are accepted and ignored (section 6). |
| A decision agent's `schema` | Not used: a decision answers in the shape of its question. The audit record has a warning saying so, so it does not look as if it were applied. |
| How a ranking and a filter are run | askx runs its own fan-out of at most 16 questions in flight (the bound `EvaluateBatch` has) and counts each answer as it arrives, because `EvaluateBatch` returns only when all are done and could not stop a spent budget; the answers are still checked fail closed with `ValidateDecision`. In-flight answers are still counted when one stops the run, so a call can pass its limit by at most 16 questions. |
| A decision on a text profile | One nested `tools: none` call per question, under a schema in the shape of the question, joined to the run of the decision (depth plus one, so it needs room in `depth`, and exit 4 when it has none). Its tokens, turns and cost are adopted into the decision's own result and record, and it writes no audit record of its own; a guard check on a text profile keeps its record (above). Not calibrated. |
| A rate of zero as a price | Not a price (section 8): a USD limit with only zeros to price a profile by is exit 3, so a placeholder cannot make a call free. To run a free local model, run without a USD limit. |
| A USD limit and a profile no step prices | Exit 3 before any call, even where the provider would report a cost on the reply. Less spend over convenience. |
| The ledger cannot be created, locked or written | The call does not run unmetered: exit 5 before the model is asked (16.6). |
| When a ledger is deleted | Never at the end of a run, because a detached child or a run resumed after approval may still write to it. A run that starts deletes ledgers that nothing has written to for `audit.keep_days` days (16.6). |
| `price_hook` as a bare name | Exit 3 when the config is read: an absolute path or `~/` only, so the hook is never looked up on `PATH` (16.11). |
| What a failing hook costs a call | Up to the 5 s timeout on every call that has no fresh cached answer, because a failure is not cached. |
| A call that mixes sources of price (some turns reported by the provider, some priced from rates) | `usd_source` is that of the last turn that was priced; `usd` is the sum. |
| What an estimate counts | The JSON of the messages and tool definitions of each turn, plus the system prompt where the wire sends it separately (with the skill list ToolNexus ends it with), and what the model said (16.7). The framing an adapter wraps around the request, and the prompt a harness adds, are not counted, so the estimate is a floor. |
| What `ASKX_DEPTH` holds | The depth of the process that reads it: nothing at the top, which is depth 0; a call sets its own depth plus one for what it starts; a child is refused at `depth` or above, so the default 3 allows a chain of three calls, one below another. Each process applies its own `depth`; the limit is not handed down. `depth: 0` refuses every child and still runs the top (16.5). |
| What a child's `--budget`, agent `budget` and profile `budget` hold | A share: what the child and the calls below it spend, not the total of the run, because an agent with a budget of 50k must work when its parent has already spent 600k. The limits of the run still hold the total. The config's budget is the budget of a run at the top, so it is not applied again in a child. A flag above the limit of the run, or `none` where it has one, is exit 3 whatever room is left (16.5). |
| A mode handed down that is looser than the file's, and a file looser than the mode handed down | The tighter wins. A flag looser than `ASKX_APPROVE` is exit 3; a config looser than it is tightened silently; `ASKX_APPROVE` unset means nothing is handed down. |
| A run ID, call ID, depth or mode in the environment that makes no sense | Exit 3 naming the variable, never run as if at the top: a run ID names a file, and a call that cannot be placed in its run cannot be held to its budget. |
| Warm ACP and CLI sessions | A warm process is started before the call it serves, so it cannot be given that call's variables. `askx serve` keeps one process for each askx session (an ACP agent, or a CLI that streams `stream-json`), started with `ASKX_HOME` and `ASKX_CALL_FILE`: the file the server rewrites with the variables of each call before it starts and removes when it ends (16.5). The calls of one session take turns on its process; a call with no session starts its own, as it always did. A process is kept under a key that holds the profile with its command, arguments, model and environment, the working directory, the session and the session's revision, so an edit of the profile or of the session starts a new process and the old one closes when it has been idle. It is closed after 10 minutes with no call, when a call on it fails or is cancelled, and when the server stops. An ACP agent is given only `GenerateStream`: the in-process transport uses a `Generate` that takes no context whenever there is one, and a call cancelled inside a turn that nothing can end would hold its process and its request for good. |
| Windows | There is no `env` utility, so a call holds its variables in the process environment until it ends and the calls of one process that need that run one at a time. It builds for Windows; no Windows runner exists here to run it. |
| A model that clears the variables | `env -i askx ...` or `unset ASKX_RUN_ID` in its own shell starts a run at the top with a budget of its own. `bash` is not a sandbox (section 9), the deny list does not try to catch this, and the keys the model would need are in its environment already. The contract holds for calls made as written; use `--tools none` or a container for work that must not be able to. |
| What the skill's list of agents holds | The agents that win by name and have no problem, at most 30, one line each, the description cut at 200 characters with control characters removed. A project agent's description reaches the model, as any file of the repository the model reads does. |
| A run with no `tools` | It gets no skill: there is no shell, so it cannot compose. A run that has tools sends the skill line after the system prompt, so the system prompt as a test sees it is the prompt, then ToolNexus's skill list. |
| The token of `askx serve` | Required, on a loopback address too, except by the chat page on this machine (16.12). 16.12 said none was needed on loopback with no `--token-env`, while sections 11 and 19 say that a loopback server has a token; the reading that gives less access wins. With none set it is exit 3 naming the variable. It is read from the variable `--token-env` names (default `ASKX_SERVE_TOKEN`), removed from the server's own environment at once, so nothing a call starts can read it with `env`, and printed nowhere. |
| The address of `askx serve` | A loopback address by default. Another address, a bare `:7711` included, is served, and the banner on stderr says that this is plain HTTP, that the token is the only protection and that TLS belongs in front of it. Nothing is printed on stdout while it runs. A usage error and a failure to start are JSON on stdout like any other command's (exit 2, 3 or 5). SIGINT or SIGTERM stops it: it takes no more requests, waits up to 10 seconds for the calls that are running, cancels what is left, closes every warm process and exits 0. |
| What a request to `askx serve` may name | A prompt, an agent or a profile, files, a schema, a `tools` mode, a budget and a session, and nothing else: a field the server does not know is HTTP 400, so a misspelt `budget` is not a call with none. There is no field for the approval mode, the deny list, the working directory, a model, a key or a command. `tools` and `budget` may only lower what the call would have had from its agent, its profile and the config: one that would raise it is exit 3 saying what it would raise. A `schema` is the JSON Schema itself (an object, or a string holding one), never a path, because a path would make the server read a file for whoever asks. A body is at most 1 MiB: files are named, not sent. |
| Which files a request to `askx serve` may name | Those inside the working directory the server was started in, symlinks resolved; a `pick` or `rank` item that is a file stands for its text (as on the command line), so it is held to the same. A path outside is exit 6 with an audit record, as a denied call is. `-`, an empty name, a name with a NUL byte or with a `$` is exit 2: the server has no stdin and no shell. Less reach over convenience. |
| What a request that needs an approval gets | What the command line gets: with a `session` the run stops (exit 7) and the object carries the request, which a person answers with `askx session approve` or `decline` where the server runs; with none, nobody can be asked and the call is denied (exit 6). |
| The reply of `/v1/ask` and `/v1/decide` | HTTP 200 with the object of 16.8 whatever its exit code: the status says the request was understood, the object says how the call ended. 400 is a body askx cannot read, 401 a token that is missing or wrong, 404 and 405 a route or a method that is not served, 413 a body over 1 MiB. A stream is `application/x-ndjson`, and a request that ended before its call could send its own `done` or `error` event ends with one `error` line. |
| What `/v1/ask` can call | What `askx` can on the command line: an agent with `does: decision` decides as `askx @gate "..."` does, and an image or video agent is exit 2 saying that a file needs `-o`, because the server writes no file to a path that a caller names. `GET /v1/agents` and the MCP tools list the agents that win by name, have no problem and make text or a decision. |
| When `askx serve` reads the config | At start, so a config that does not load is exit 3 and a server that could answer nothing does not run, and again for each request, so a profile, an agent or a budget changed while it runs is what the next call has. |
| MCP over HTTP | `POST /mcp` speaks JSON-RPC 2.0 in the plain form of the Streamable HTTP transport: one JSON answer to each message (an array for a batch), `202` and no body for a notification, no stream and no `Mcp-Session-Id`, and `GET /mcp` is 405. `initialize` answers with the protocol version the client named when it is 2025-06-18, 2025-03-26 or 2024-11-05, else 2025-06-18, and offers tools only. An `Origin` header that is not a loopback one is 403. An `MCP-Protocol-Version` header that names another version is 400 with -32600 and a message that lists the versions served; it is not -32022, which tells a client not to fall back to `initialize`. `initialize` itself is answered whatever that header says, and in a batch the other messages are refused one by one. A call that ran and did not succeed is a result with `isError: true` and the error as its text; an unknown tool or an argument that the tool does not take is a protocol error (-32602), an unknown method is -32601 and a message that is not JSON-RPC 2.0 is -32600 (-32700 with HTTP 400 when it is not JSON). A decision's no and unsure are answers, not errors, and an answer that is a JSON object is also `structuredContent`. A tool name longer than 64 characters is not listed. |
| The Go name of the option that overrides the model | `ModelID`. 16.13 listed an option `Model` and a type `Model` (what `Price` is given), which cannot both be named `Model` in one Go package; the type keeps the name that sections 8 and 16.13 use for it, and the option takes the name of `--model ID`'s argument. `Attach` is the option for an image or a PDF named by a path, a URL, a data URI, `-` or `b64:FILE` (as `--attach` was), and `Media` the one for bytes in memory, because 16.13 refers to both. |
| When a call that cannot use an attachment is refused | Before the profile and its key are looked at: an image or video call that has an `Attach` or a `Media` is exit 2 whatever the config holds, as `--session`, `--schema` and `--system` already were. A decision depends on the provider, so a file it cannot take is a profile problem (exit 3). A usage error is about the call, and fixing the config would not change it. |
| `askx audit list` | The last 20 runs, not 20 records (16.0 first said records): a run is what a person asks about, and one run of many calls would fill the list. A run is shown with the agent, profile, type, status and exit of its top call, and with the tokens and USD of all its calls. |
| What `freehand` offers | FreeHand as its authors designed it: one shell tool, `bash`, and `history`. Section 6 first said "standard plus history"; the owner asked on 2026-12-19 for only bash and history, so MCP, skills, the skill tool and the media tools are left out too, and a profile's `mcp` and `skills` are not loaded under it. |
| What each call of the audit tree shows | What its own record says it spent, and the run's total is their sum, so nothing is counted twice: a call that ran another has the other's spend in the other's record, not in its own. A `~` marks a token count that is an estimate and `usd -` a call that nothing priced, so no call that was not priced is shown as free. |

## 15. What ToolNexus already provides (read 2026-12-19, v0.32.0; each claim has a Layer 1 test)

**Suspension.** Any tool or before-tool hook can return a result carrying a pending `Request`
(`{id, kind, prompt, url, data, expiresAt}`; kind is `authorization`, `approval`, `input` or
`tool_call`). It is answered with an `Answer` (`{id, ok, data, reason}`). Three resume paths
exist, and they behave differently:

| Path | Entry point | Who runs the tool | Repeats work |
|---|---|---|---|
| Inline | `ClientOptions.WaitFor` | ToolNexus, once, after a yes | no |
| Stored transcript | `Client.RunWithAnswer(ctx, toolkit, history, request, answer)`; `Client.AskWithAnswer` for a ToolNexus conversation store | the host; the answer carries the outputs | no |
| Agent runtime | `agents.Runtime.Resume(answer)` | ToolNexus replays the whole turn | yes, every tool in the turn |

askx uses the first two. It does not use the agent runtime, because composition is a child
process (section 7), so the replay behaviour does not apply.

Details of the stored-transcript path that shape section 9:

- With no resolver, `Run` returns status `pending`, the request and the transcript so far. A
  streaming run emits a `pending` event first (with or without a resolver) and ends with a
  `done` event whose status is `pending`.
- The calls of the halted turn all run before the run halts, in the order the model emitted
  them; consecutive read-only calls may overlap. The after-tool hook sees every result except
  the halted call's. The transcript holds the turn up to and including the halted call, whose
  result is a placeholder; the results of later calls are not in it.
- The answer must echo the request ID or the resume is refused.
- A yes must carry outputs: `AnswerOutput(id, output)` for one call, or
  `RelayAnswer(id, results)` with one result per call ID. A yes with no output is an error.
  ToolNexus does not run the tool.
- All results after the halted assistant turn are dropped and rebuilt from the answer. A
  single output is applied to the **first** call of the turn, not to the call that halted, so
  askx always uses the per-call form. A call with no result gets the error
  `no result supplied on resume for CALL_ID`.
- `AnswerDeclined(id, reason)` gives every call of the turn a declined result.
- The run then continues from the transcript with no new user message. If the model repeats
  a call that needs approval, that is a new call ID and so a new request.
- On the inline path, ToolNexus runs the tool once after a yes, for a request the hook
  raised (a request raised from inside a tool runs the tool twice). A no gives the model
  `declined/expired: ` and the prompt; the reason is dropped.

All askx backends, including agent CLIs, ACP and native Devin, run through this same client
loop. ACP permission requests are separate: an inline `OnPermission` hook. When it is unset,
ToolNexus answers with the agent's first allow option (cancelled if there is none), and a hook
that fails rejects. askx leaves ACP in bypass (section 9).

**Usage.** `RunResult.Usage` sums every round trip. For OpenAI, `PromptTokens` includes the
cached part and `CacheReadTokens` repeats it. For Anthropic, `PromptTokens` is `input_tokens`,
which leaves out cache reads and writes, and `TotalTokens` is input plus output only, so a
cached run looks smaller than it is; the context actually sent is `PromptTokens +
CacheReadTokens + CacheWriteTokens`. Section 16.7 says how askx counts.

**Hooks around a model call.** `BeforeLLM` runs before every model call with the transcript so
far (on the OpenAI wire the system prompt is its first message; on the Anthropic wire it is
carried outside the messages, so the hook does not see it) and the tool definitions; an error
it returns ends the run before the model is asked. The usage metric of a call is emitted
before that call's `AfterLLM`, and an error from `AfterLLM` ends the run without undoing the
metric, so what the turn spent has been reported. `AfterLLM` gets the decoded provider reply
for a call that is not streamed (on the OpenAI wire its `usage` may carry a `cost`) and only
`{"streamed": true}` for a streamed one. An in-process client (CLI, ACP, native Devin) is
OpenAI-shaped to the hooks, reports no usage, and gives `AfterLLM` the assistant message.

**Classifier.** A judgment call with typed questions (noul, choice, score) and calibrated
answers, no free text. Backends: TypeSafe, OpenRouter, Cloudflare, Vercel, OpenAI Decisions,
custom. Also: a custom function, a static recorded corpus for CI, a record-and-replay tape, an
answer cache, and batching. An older mode that emulates it over a chat model is deprecated.

What askx relies on:

- Two banding systems exist. `Thresholds` is inclusive (yes at or above 0.8, no at or below
  0.2; a pick or score is confident at 0.6 or above) and does not demote a pick whose
  probabilities are flat. `Bands` is exclusive (default 0.30 and 0.70) and does demote it; it
  is the default of `Ask`, `Gate` and the batteries. askx uses `Thresholds`, and reads the
  answer's `NearUniform` flag itself.
- `State(...).Evaluate` checks the reply fail-closed: it must answer exactly the questions
  asked, with valid numbers. Plain `Evaluate` does not check. askx uses the first.
- The static mode answers only from recordings, matched on the exact questions and state. A
  request with no recording is an error, and nothing touches the network.
- A batch returns one decision per state, in order, with at most 16 in flight. One failure
  fails the batch and names the state. askx keeps the bound and runs the fan-out itself, so
  each answer can be charged as it arrives (section 14).
- `Calibrated` is true unless the backend, or a custom evaluator, says otherwise.

**On top of the classifier.** `Ask` (banded answers), `Gate` and `Policy` (rules over answers;
an uncertain answer escalates as an `input` request rather than deciding), and ready-made
checks: tool guard, tool and skill relevance, tool-result filter, is-complete, plus role
prompts for agent routing, model routing and content screening.

The tool guard maps the four levels to allow, allow, ask and deny, with score cut-points at 1.5
and 2.5. It asks when it is not sure (confidence of 0.7 or less), and on a classifier error it
denies (fail closed) or allows (fail open). Its `AsHook` runs the guard before the hook it
wraps; section 9 says why askx calls `Check` itself.

**Media.** See section 3. A custom client's file comes back inline, as a path or as a URL.
Usage is what the provider reported and nil when it reported none; ToolNexus never estimates
it. "Unavailable" falls to the next client and any other error does not. An argument that is
not canonical for the verb is refused before any client is called. Through the
`generate_image` and `generate_video` tools the file lands in `RunResult.Files` with the tool
name and call ID, the usage rides in the call's metadata, and only image bytes are sent to
the model. A media failure through a tool is an error result, not a failed run. The built-in
clients make: OpenAI image and video, OpenRouter image, fal image and video, A2E image and
video, the Grok CLI image and video, the Codex CLI image and Google's CLI image only. A key left
out of the config is read by the client from its own variable, and is never in an error.

## 16. Exact formats

Names here are final. Use them as written.

### 16.0 Commands and flags

```
askx [flags] [@AGENT] PROMPT          askx decide [flags] [@AGENT] PROMPT
askx init | doctor | version | help [TOPIC]
askx config [get KEY | set KEY VALUE | price [--refresh]]
askx profile list | add NAME | show NAME | remove NAME | test NAME | models NAME
askx agent   list | add NAME | show NAME | remove NAME | export [--dir D]
askx session list [--long] | show ID [--whole] | delete ID | path
askx session rewind ID --turn T [--yes] | drop ID --id T [--id T] [--yes]
askx session branch ID NEW_ID [--to T] | backups ID | restore ID [--backup NAME]
askx session approve ID REQUEST_ID [--show | --seen CODE] | decline ID REQUEST_ID [REASON]
askx audit [list | show RUN_ID] [--json]
askx serve [--addr A] [--token-env NAME] [--chat [--origin URL]...]
askx uninstall                        take the skill and exported agents out of the hosts
```

| Flag | Meaning |
|---|---|
| `-p NAME` | profile |
| `-f PATH` | attach a file (text, image, PDF); repeatable; `-` is stdin |
| `-o PATH` | write the answer or the generated file; with no agent or `-p` naming the type, the extension picks image or video (section 3) |
| `--tools MODE` | `standard` `none` `freehand` `code` `own` |
| `--budget N` | tokens (`200k`, `1m`), or USD with a leading `$`, or `none` |
| `--approve MODE` | `deny` `ask` `bypass` |
| `--session ID` | continue or start a stored conversation |
| `--schema FILE\|JSON` | validate the answer; result in `data` |
| `--model ID` | override the profile's model |
| `--system TEXT` | replace the system prompt (ignored with `@AGENT`, which is an error) |
| `--workdir DIR` | working directory for tools |
| `--json` | print the object in 16.8 |
| `--stream` | NDJSON events |
| `--pick A,B` `--rank A,B` `--filter` | `decide` only; at most one (section 3) |

Prompt text also comes from stdin when piped. Session subcommands other than `approve` and
`decline` keep today's behaviour. Nothing else is a command or a flag.

Details the table does not show:

- `askx config` with no argument prints the effective config, every default filled in and no
  secret value. `config get KEY` prints a scalar bare and a mapping as YAML; a key that is
  valid and not set prints its default. `config set KEY VALUE` reads VALUE as YAML (`10` is a
  number, `2m` a string, `[a, b]` a list), keeps the file's comments and mode, and writes
  nothing when the result would be invalid. An unknown KEY is exit 2; a VALUE that breaks the
  config is exit 3.
- `profile add NAME` takes one flag per profile field, in kebab case: `--does`, `--provider`,
  `--model`, `--url`, `--key-env`, `--mcp`, `--skills` (repeatable), `--tools`, `--budget`
  (repeatable: tokens, or USD with a leading `$`), `--price in=3,out=15,cached=0.3` or
  `--price unit=0.04`, `--cost`, `--fallback` (repeatable), `--timeout`, `--command`, `--arg`
  (repeatable), `--env K=V` (repeatable) and `--description`. The profile is checked before
  anything is written. The first profile of a type becomes `defaults.<does>`. Changing a
  profile later is `config set profiles.NAME.KEY VALUE`; `profile remove` refuses a profile
  that a default or another profile's `fallback` still names.
- The session subcommands that read or edit a stored conversation print one JSON object.
  `session list` names each session with its last change, and `--long` adds the message count.
  `session show ID` (also spelled `session messages ID`) prints the messages with the session's
  revision, each text cut at 200 characters unless `--whole` is given. `session delete ID` (also
  spelled `session remove ID`) removes the session and a request waiting in it. `session path`
  prints the directory the sessions are kept in. `session rewind ID --turn T` removes turn T and
  what follows; `session drop ID --id T` (repeatable; `--turn T` adds one more) removes the named
  turns. Both only preview the edit until `--yes` is given. `session branch ID NEW_ID` copies the
  session under a new name, with `--to T` only up to turn T. `session backups ID` lists the
  backups kept of the session and `session restore ID` puts one back: the newest, or the one
  `--backup NAME` names. T is a turn number or a message ID. A usage error is exit 2 and a
  session or turn that cannot be read or edited is exit 3.
- `askx session approve ID REQUEST_ID [--show | --seen CODE]` and `askx session decline ID REQUEST_ID [REASON]`
  continue a run that stopped for approval (section 9). They are the session subcommands that
  call a model, so they print what a call prints: the answer, or with `--json` the object of
  16.8 (with `--show` and `--seen` of section 9 the only flags they take, because they have no prompt, tools or mode of their own: the run
  keeps the ones it stopped with). The exit code is that of the run that was continued, so one
  that needs another approval is exit 7 with a new request. A name ending in `.pending` is not a
  session (16.1): every other session subcommand refuses it with exit 2.
- `askx decide` takes the flags of an ask. `--session`, `--schema` and `--system` are exit 2;
  `--tools` and `--approve` are accepted and have no effect; `-f` and stdin are what the
  question is about, or the items of `--filter` (section 3). It prints the answer word (`yes`,
  `no` or `unsure`; the pick, which is `unsure` when not sure; the items of a ranking or a
  filter, one per line) and exits 0, 8 or 9 (section 12); with `--json` it prints the object of
  16.8, with `--stream` one `done` line. `-o PATH` writes the printed answer to the file.
  `--pick` and `--rank` take a comma-separated list, and each may be given more than once.
  `askx profile test NAME` of a decision profile asks one yes-or-no question and says the profile
  works when it answers yes, no or unsure.
- `askx init` is idempotent: run again with nothing new it changes no file. It drops a default or a
  fallback that names no profile of that type, replaces its own starter profile as the default once
  a model answers, and restores the skill and the agents in the hosts. A profile the person wrote or
  edited is not changed, and a config it cannot put right is left as it is (exit 3).
- `askx init` makes one small call to each server, CLI and key it finds, adds the ones that answer,
  lists the rest under `not_added` and never overwrites a profile; `--no-test` makes no call.
  `askx doctor --live` makes the same call with each text and decision profile in askx.yaml.
  `askx doctor` checks every profile without calling a hosted provider (a local endpoint is
  only asked whether it answers, `GET {url}/models`); `profile test NAME` checks one
  and makes one live call, except for an image or video profile, which makes none (section 14).
- `askx audit` prints the last run as a tree (section 10), `askx audit list` the last 20 runs,
  one line each (run ID, when its last call ended, status and exit, calls, tokens, USD, type
  and who), and `askx audit show RUN_ID` one run, the ID being a run's or that of any call in
  it. `--json` prints the object of 16.10 for each. An unknown flag, subcommand or argument is
  exit 2, an ID that no record has is exit 1, and a log with no record is an answer, not a
  failure.
- `askx config price [--refresh]` prints one object: `hook` (the configured path, or ""),
  `ttl`, `cache` (one entry per cached answer: `provider`, `model`, `does`, `rates`,
  `fetched_at`, `expires_at`, `fresh`), `profiles` (one row per profile: `profile`, `does`,
  `provider`, `model`, `source` of `hook`, `profile`, `default` or `none`, and the `rates` a
  call would be charged at) and, when the hook failed for a model, `warnings`. A model with
  no fresh cached answer is asked of the hook, as a call would be. `--refresh` clears the
  cache first. Any other argument is exit 2.
- `@AGENT` is the first word of the prompt when it starts with `@`. A word that starts with
  `@` and is not a valid agent name is exit 2, not a prompt: a typo must not spend a call on
  the default profile. An `@` anywhere else is prompt text.
- `askx agent list` prints one row per agent file found: `name`, `does`, `description`,
  `profile` (the one the agent will use: the one it names, else the default for its type),
  `source` (`project` or `global`), `path`, `active` (false for a file that a project agent
  overrides) and, for a file that is not valid, `error`. It exits 3 when any file is not valid,
  after printing every row. `agent show NAME` prints the agent that wins, with the same fields
  plus `model`, `tools`, `schema`, `budget`, `body` and `shadows` (the paths it overrides).
- `askx agent add NAME` takes `--does`, `--description`, `--profile`, `--model`, `--tools`,
  `--schema` (JSON or a file; the agent keeps its own copy), `--budget` (repeatable, as for
  `profile add`) and `--body TEXT` (`-` reads the text from stdin). It writes
  `$ASKX_HOME/agents/NAME.md`, checks the agent as a load would before writing, and refuses a
  name that exists (exit 3). `agent remove NAME` deletes a global agent. A project agent is a
  file in the repository, so no command writes or deletes it.
- `askx agent export` writes one definition per agent, named `askx-NAME` (`_` becomes `-`),
  that runs `askx @NAME`: `~/.claude/agents/*.md` (Claude Code), `~/.codex/agents/*.toml`
  (Codex) and `~/.config/opencode/agent/*.md` (OpenCode), for each host whose directory
  exists, covering the global agents (a project agent is not copied into the person's own
  host directories). `--dir D` writes into `D` instead, covering every agent visible from the
  working directory, in the format the path names (`codex` in it: TOML; `opencode`: OpenCode;
  otherwise Claude Code). An export also deletes the `askx-*` files an earlier export left
  for agents that are gone; a file with that prefix that does not contain the call it makes
  was not written by askx and stays. Two agents whose host names would be equal (`a_b` and
  `a-b`) are refused before anything is written. `install` is the skill plus this export;
  `uninstall` removes both.

### 16.1 Files

```
$ASKX_HOME/                      default ~/.config/askx (or $XDG_CONFIG_HOME/askx)
  askx.yaml                      config, mode 0600
  agents/NAME.md                 global agents
  sessions/                      ToolNexus file conversation store (unchanged)
  sessions/NAME.pending.json     a stopped run waiting for approval (16.9), mode 0600
  audit/YYYY-MM-DD.jsonl         audit records
  runs/RUN_ID.ledger             budget ledger of one run tree
  media/RUN_ID/                  files a model's generate_image and generate_video made, mode 0700
  cache/prices.json              price hook cache
  warm/KEY.call                  the variables of the call a warm process is serving (16.5), mode 0600
<project>/.askx/agents/NAME.md   project agents, found by walking up from the workdir
```

The walk up from the workdir (`--workdir`, else the current directory) reads each
`.askx/agents` it meets and stops after the first directory that holds a `.git`, or after the
home directory, whichever comes first, so a directory above a repository cannot add agents to
it. The nearest directory wins for a name; any project agent wins over a global one.

`profiles.yaml`, `config.json`, `styles/`, `souls/` and `templates/` are no longer read.
If `askx.yaml` is missing and `profiles.yaml` exists, fail with exit 3 and one line telling
the user to run `askx init`. Do not migrate.

### 16.2 `askx.yaml`

| Key | Type | Default | Notes |
|---|---|---|---|
| `budget.tokens` | size or `none` | `1m` | sizes accept `k` and `m` |
| `budget.usd` | number or `none` | `none` | |
| `approve` | `deny` `ask` `bypass` | `deny` | |
| `approve_ttl` | duration | `1h` | |
| `tools` | `standard` `none` `freehand` `code` | `standard` | `own` only on a `cli` profile or its agent |
| `depth` | int | `3` | |
| `guard` | `off` `on` | `off` | `on` needs `defaults.decision` (section 9) |
| `deny_list` | `on` `off` | `on` | the destructive-command list |
| `audit.content` | bool | `false` | |
| `audit.keep_days` | int | `30` | `0` keeps everything: no audit file, ledger or media directory is ever deleted. A negative number is exit 3 |
| `chat.enabled` | bool | `false` | whether `askx serve --chat` may serve the chat page; without it `--chat` is exit 3 |
| `chat.events` | bool | `false` | whether agents with `when` start by themselves while the chat page is served |
| `chat.agent` | string | `defaults.text` | who a new conversation on the chat page starts with: `@AGENT` or a profile; one that is gone counts as not set |
| `price_hook` | path | none | absolute, or starting with `~/`; run as given (16.11) |
| `price_ttl` | duration | `24h` | |
| `default_price` | `{in, out}` | `{0, 0}` | USD per 1M tokens; zero prices nothing (section 8) |
| `decide.yes` / `decide.no` | number | `0.8` / `0.2` | bands |
| `defaults.text` `.image` `.video` `.decision` | profile name | none | |
| `profiles.NAME` | profile | | see below |

Profile fields:

| Key | Type | Notes |
|---|---|---|
| `does` | `text` `image` `video` `decision` | required |
| `provider` | string | required; see 16.3 |
| `model` | string | |
| `url` | string | base URL; required for `openai`-compatible and `custom`. A `custom` decision profile with no `url` is refused when the config is loaded and by `profile add` (exit 3), because it has no endpoint of its own. The other decision providers have one and use it when `url` is left out: `typesafe` calls `https://api.typesafe.ai/v1` with model `jev-latest`, and its key is read from `key_env`, else from `TYPESAFE_API_KEY`, which ToolNexus sends only to that host. |
| `key_env` | string | env var NAME, or `sec:NAME` / `sec:PROJECT@ENV:NAME`; a raw key is never stored; a key found nowhere else is taken from `sec` by restarting the command once as `sec run NAME -- askx ...`, before input is read or anything is recorded (`ASKX_SEC=off` stops it), and is kept from the programs the call starts, except a decision profile's; for image and video, the provider's own variable when left out (section 14) |
| `mcp` | path | text only; `${VAR}` is expanded, then a leading `~/` (or a lone `~`) is the home directory, as for `price_hook` |
| `skills` | list of paths | text only; expanded as `mcp` is |
| `tools` | as above | text only |
| `budget` | `{tokens, usd}` | may lower the run budget, never raise |
| `price` | `{in, out, cached}` or `{unit}` | USD |
| `cost` | size | tokens charged per image or per second |
| `fallback` | list of profile names | same `does` only |
| `timeout` | duration | for image and video, how long ToolNexus waits for a generation; for a text profile, how long a call to the provider may take; for a decision profile, how long the classifier call may take. Not set, the provider's client keeps its own default |
| `command`, `args`, `env` | | only for provider `cli` and `acp` with a custom command |
| `description` | string | shown in `profile list` |

Unknown keys are an error (exit 3) naming the key. Precedence is flag, agent, profile, global.

### 16.3 Providers

| `does` | `provider` values | Today's equivalent |
|---|---|---|
| text | `openai`, `anthropic` | styles `openai`, `anthropic` |
| text | `devin` | style `devin` (native) |
| text | `claude-cli`, `codex-cli`, `gemini-cli`, `copilot-cli`, `devin-cli`, `opencode-cli`, `freehand-cli`, `cli` | style `cli` plus preset; `cli` takes `command` and `args` |
| text | `devin-acp`, `opencode-acp`, `freehand-acp`, `grok-acp`, `claude-acp`, `copilot-acp`, `acp` | style `acp` plus preset; `claude-acp`, `copilot-acp` and `acp` take `command` and `args` |
| image, video | `openai`, `fal`, `a2e`, `grok-cli` | ToolNexus media clients and CLI styles |
| image | `openrouter`, `codex-cli`, `agy-cli` | the same; their ToolNexus clients make no video |
| decision | `gemini` | Google's Decisions API, model `gemini-decision-2`; askx speaks its wire (`gemini.go`), because ToolNexus v0.32.0 has no backend for it. Key from `key_env`, else `GEMINI_API_KEY` when `url` is left out |
| decision | `typesafe`, `openrouter`, `cloudflare`, `vercel`, `openai`, `custom` | ToolNexus classifier backends |
| decision | any text profile named in `defaults.decision` or with `-p` | schema fallback, `calibrated: false` |

Keep the existing adapter code for each text provider; only the naming and config change.

### 16.4 Agent file

Markdown with YAML frontmatter. The name is the file name (`[a-z0-9][a-z0-9_-]*`).

| Key | Type | Notes |
|---|---|---|
| `does` | type | required |
| `description` | string | required; one line; used by the skill and `agent list` |
| `profile` | profile name | optional; else `defaults.<does>` |
| `model` | string | optional override |
| `tools` | harness value | optional; text only |
| `schema` | JSON Schema, inline or a path | optional; text and decision |
| `budget` | `{tokens, usd}` | may lower, never raise |
| `makes` | `image`, `video` | optional; text only: what the tool that the agent runs makes. The chat page words a rewrite for it |
| `approve` | `every` | optional; ask before every change. No other value: an agent may only tighten |
| `when` | event, or a list | optional; global text agents only; starts it under `serve --chat` (16.12), and implies `approve: every` |
| `steps` | list of strings | optional; global text agents without `ask` only; at most 10 messages for a run that `when` or the page starts (16.12); implies `approve: every` |

Any other key is an error. A project agent that sets a key outside this table, or names a
profile that does not exist in `askx.yaml`, fails with exit 3. The body is the system prompt.
A project agent overrides a global agent of the same name; `agent list` shows which won.

Rules the table does not show:

- A file that does not parse, or breaks a rule above, fails every call that names it, with exit
  3, and never falls back to a global agent of the same name. The message names the file and
  the key, and never repeats the file's text.
- `profile` must exist in `askx.yaml` and do the same thing as the agent (a text agent cannot
  name an image profile). `tools` is text only; `schema` is text and decision only.
- A `schema` path is relative to the agent file's directory. A project agent's path must stay
  below that directory (no absolute path, no `..`), so a cloned repository cannot point an
  agent at a file elsewhere; a global agent may use any path.
- `approve: every` asks about each tool call that is not known to only look: reading tools inside the
  folder and a fixed list of commands (`gate_looks.go`) with no shell syntax are let through, all else
  is put to someone or, where nobody can answer, refused, in every approve mode. A profile whose tools
  askx does not run (ACP, `tools: own`) is exit 3, a council is refused, and the agent is not exported
  to coding agents.
- Frontmatter then body: the file starts with a `---` line, the frontmatter ends at the next
  `---` line, and everything after is the body. An agent with no body uses the default system
  prompt. `--system` and `@AGENT` together are exit 2.
- The agent's `model` replaces the profile's model only while the agent runs on its own
  profile. With `-p` naming a different profile, the agent's `model` is dropped, because it
  belongs to the provider the agent chose.

### 16.5 Environment contract

Set by askx for every tool it runs and every child process, and read by a child askx:

| Variable | Meaning |
|---|---|
| `ASKX_RUN_ID` | ID of the top run; names the ledger |
| `ASKX_PARENT_ID` | ID of the call that started this one |
| `ASKX_DEPTH` | 0 at the top; a child refuses to start at `depth` or above (exit 4) |
| `ASKX_APPROVE` | the parent's effective mode; a child may only tighten |
| `ASKX_HOME` | passed through |
| `ASKX_CALL_FILE` | set by `askx serve`, for a warm process only: the file that holds the variables above for the call the process is serving |

Read from the process environment only, never set by askx and never from a `.env` file; they
bound what `-f` takes:

| Variable | Meaning |
|---|---|
| `ASKX_MAX_IMAGE_MB` | the largest image or PDF an attachment may be, in MB; default 20. A value that is not a whole number above 0 leaves the default |
| `ASKX_FETCH_TIMEOUT_S` | how long the download of an `http(s)` attachment may take, in seconds; default 20. A value that is not a whole number above 0 leaves the default |
| `ASKX_ALLOW_PRIVATE_URLS` | `1` lets an attachment URL resolve to a private, loopback or link-local address; any other value, or none, refuses the connection |

Every variable is written for the process that reads it. A run at the top has none of them and
is at depth 0. A call sets, for what it starts, `ASKX_RUN_ID` to the ID of its run,
`ASKX_PARENT_ID` to its own call ID, `ASKX_DEPTH` to its own depth plus one, `ASKX_APPROVE` to
the mode it runs in and `ASKX_HOME` to its home. A call that finds `ASKX_RUN_ID` set is a
child: its `run_id` is that one, its `parent_id` and `depth` are what it reads, and it is
refused with exit 4 when its depth is `depth` or more (the child's own config says how many;
`depth: 0` refuses every child and still runs the top). It appends to the ledger of the run
and reads the limits of the run from it.

When `ASKX_RUN_ID` is set, `--budget` and `--approve` flags may lower or tighten only. An
attempt to raise or loosen is exit 3, not silently ignored: `--budget` is above, or is `none`
where the run has a limit, or `--approve` is looser than `ASKX_APPROVE` (deny, ask, bypass,
tightest first). A setting that comes from a file and is looser than the run's is not a request:
the run's wins without a word. So the config's `approve` never loosens a child, and the
config's `budget` is the budget of a run at the top, not of a child.

A value that makes no sense (a run or call ID that is not letters, digits, `-` and `_` and at
most 64 long, since a run ID names a file; a depth that is not a whole number of at least 0; a
mode that is not one of the three) is exit 3 naming the variable. A call that names a run with
no ledger starts one with its own limits.

Delivery. On Unix the shell that runs a tool's commands is `env NAME=value ... sh -c`, so the
variables belong to that call and to nothing else in the process. The adapters of `cli` and
`acp` profiles and the stdio servers of an MCP config get them in the environment of the
process askx starts (a process that stays up between calls gets the file below instead). Where
there is no `env` utility (Windows), the call holds them in the process environment until it
ends, and calls of one process that need that run one at a time.

A warm process. `askx serve` keeps some ACP and CLI processes up between calls (section 11), so
such a process is started before the call it serves and cannot be given that call's variables.
It is started with `ASKX_HOME` and `ASKX_CALL_FILE` instead: the path of
`$ASKX_HOME/warm/KEY.call`, which the server replaces whole before each call starts (mode 0600,
one `NAME=value` line for each variable above) and removes when the call ends. An askx that
finds `ASKX_RUN_ID` unset and `ASKX_CALL_FILE` set reads the variables from that file, so what
the process runs through the shell belongs to the call it is serving, as the child of any call
does. A set `ASKX_RUN_ID` wins and the file is not read. A file that is not directly under
`$ASKX_HOME/warm/` with a name that ends in `.call`, one larger than 4096 bytes, and one that is
not there (the process is between calls) are exit 3 naming `ASKX_CALL_FILE`, never a run at the
top outside every budget. What the file holds is held to the rules above.

### 16.6 Ledger

`runs/RUN_ID.ledger` is an append-only JSONL file. Each call appends one line when it
finishes an LLM turn, a media generation or a decision:

```json
{"ts":"...","call":"CALL_ID","parent":"PARENT_ID","tokens":3498,"usd":0.0112,"estimated":false}
```

The total is the sum of all lines. Take an exclusive file lock (flock on Unix, LockFileEx on
Windows) to append and to read the total. Check the total before each LLM turn and each
generation; over either limit is exit 4. The limits are written once, in the first line of
the ledger, by the top run: `{"limits":{"tokens":1000000,"usd":null}}`. A call that joined the
run checks those limits against the total of every line. A smaller share it was given counts
the lines of the call and of every call below it (`parent` links them), so what its parent
and its siblings spent does not use it up.

`null` is no limit. The file is created, limits line first, when the first turn is about to
start, so a call that never reaches a model leaves none. A call that cannot create, lock or
write the ledger does not run unmetered: it stops with exit 5 before the model is asked. A
total at the limit leaves no room for a new turn; a turn that ends over the limit stops the
run before its tools run (section 8). `call` is the call that spent the line and `parent` the
call that started that one (empty at the top). Nothing deletes a ledger when a run ends,
because a detached child or a run resumed after approval may still write to it; a run that
starts deletes the ledgers that nothing has written to for `audit.keep_days` days.

### 16.7 Token counts

- Metered: prompt plus completion tokens, where prompt counts the cached part on both wires:
  as reported for OpenAI, and input plus cache read plus cache write for Anthropic (ToolNexus's
  `PromptTokens` leaves the cache out there; section 15). `usage.in` is that prompt count,
  `usage.cached` the cache-read part, and `usage.total` is `in + out`.
- Unmetered (provider reports zero): `ceil(utf8_bytes / 4)` of everything sent in the turn
  plus everything received, `estimated: true`; a provider is never counted as zero. Sent is
  the JSON of the messages and the tool definitions the turn carries, plus the system prompt
  where the wire carries it outside the messages (Anthropic); the framing an adapter wraps
  around a request is not counted. Received is the text of the reply and the names and
  arguments of its tool calls. A turn is charged for what it sent when it ends, and for what
  it received when the transcript shows it: at the next turn, or, for the last turn, from the
  final text. (A streamed reply is not shown to the hooks, so the transcript is the one way
  to see it that works on every path.) A run is stopped by an estimate as by a count.
- Media: provider-reported tokens if present (`in` and `out` as given), else the profile's
  `cost` times the unit count, as `out` and `estimated: true`, else 0 with a warning in the
  audit record. Units are 1 per image; for a video the seconds the call asked for, else the
  length of the file from its MP4 or MOV header rounded up, else 1 with a warning. A generation
  is one turn. Its USD is the cost the provider reported, else the price `unit` times the
  units.

### 16.8 Result JSON (`--json`)

```json
{"status":"ok","answer":"...","data":null,"files":[],"type":"text",
 "agent":"reviewer","profile":"claude","model":"...","session":"",
 "run_id":"...","call_id":"...","turns":2,"duration_ms":2020,
 "usage":{"in":3465,"out":33,"cached":1738,"total":3498,"estimated":false},
 "usd":0.0112,"usd_source":"profile",
 "tool_calls":[{"name":"bash","ok":true,"decision":"allow","command":"wc -l < notes.txt"}],
 "pending":null,"exit_code":0,"files_unsure":[]}
```

`files` are the files the run made or changed, relative to the working directory: what a file tool
wrote, `-o`, a generation, and what a command made. A command does not say what it writes, so after
a run that used a tool other than a file tool, or that went to a CLI or ACP agent with tools of its
own, askx looks once at the working directory. A file is the run's own when it changed while one of
its commands ran and that command, its output or the answer names it. For an agent with its own
tools the whole run counts as the command and the answer must name the file. A name in the answer
counts only when no other run of the same process was at work in that directory. Every other file
that changed during the run is in `files_unsure`: another run, an editor or a silent script may have
made it. A file of which only the metadata changed, such as a copy that keeps its date, is the run's
own only when the command or its output names it. The look stops after 2 seconds or 100,000 entries, and each list holds at most 100 files; a
limit that was met is a warning in the audit record. Hidden files and directories, `node_modules`
and `$ASKX_HOME` are skipped, links are not followed, and in a home directory only its own files are
looked at. What the members of a council made counts too.

A failed call adds `"error":"..."`, the reason in one line. A `tool_calls` entry may also carry
`reason` (why a call was denied), `path` (the file a file tool changed) and `error` (what a
failed tool said), all with secrets scrubbed. `status` is `ok`, `error`, `incomplete`,
`denied` or `pending`. A call that ends `pending` (exit 7) prints this object on stdout whether or
not `--json` is given, with the request in `pending` as `{id, kind, prompt, data}` (secrets
scrubbed), and says on stderr which commands answer it. For `decide`, `type` is `decision`, `answer` is what is printed (section 3), and `data` is, for a yes or no,
`{"answer":"yes|no|unsure","probability":0.93,"calibrated":true}`; for `--pick`
`{"pick":"b.patch","probability":0.71,"probabilities":{"a.patch":0.29,"b.patch":0.71},"confidence":0.71,"sure":true,"calibrated":true}`
(`pick` is the best guess even when `sure` is false); for `--rank`
`{"ranking":[{"item":"bug2","score":3.6},{"item":"bug3","score":2.2}],"calibrated":true}` (best
first, `score` from 0 to 4); for `--filter`
`{"kept":["a","d"],"items":[{"item":"a","probability":0.95,"answer":"yes"}],"calibrated":true}`
(one entry in `items` for each item, in the order given). `calibrated` is true only when every
answer was. `turns` is the number of questions asked, and `usage` and `usd` count all of them. `usd_source` is `reported`, `hook`, `profile`, `default` or `none`: the source of the last
turn that was priced.
For an image or video call `type` is `image` or `video`, `answer` is empty, `files` holds the
path written to `-o` and `turns` is the number of generations. A model's `generate_*` call is a
`tool_calls` entry whose `path` is the file it made, and that file is in `files`, as a path
under `$ASKX_HOME/media/RUN_ID/`.
`--stream` emits NDJSON events `text` (`{"type":"text","delta":"..."}`), `tool_call`,
`tool_result`, `denied` and `pending`, and ends with one more line. For status `ok`,
`incomplete`, `denied` or `pending` that line is `{"type":"done","result":{...}}`; when the call
failed (status `error`) it is `{"type":"error","error":"...","exit_code":N,"result":{...}}`.
`result` is the object above. `--stream` with `--json` is the same as `--stream`.

### 16.9 Pending file

`sessions/NAME.pending.json`:

```json
{"request":{"id":"...","kind":"approval","prompt":"...",
            "data":{"tool":"bash","arguments":{},"reason":"outside working directory: /etc/hosts"}},
 "call_id":"TOOL_CALL_ID","expires_at":"...","run_id":"...","profile":"claude","agent":"",
 "parent_id":"","depth":0,"approve":"ask","model":"...","workdir":"/abs/dir",
 "system":"","schema":"","out":"",
 "turn_results":[{"id":"TOOL_CALL_ID","output":"...","isError":false}],
 "result":{"id":"TOOL_CALL_ID","output":"...","isError":false}}
```

The first group is what the request is; the second is what a process that continues the run
needs to continue it as the same run (the run ID, depth, parent, mode, the model that was asked
for, the absolute workdir, and the system prompt, schema and output path of the call, which are
omitted when empty). `result` appears only after an approval has run the halted call, so that
an approval retried after the run failed (the endpoint was down) does not run the call a
second time. The `arguments` in it are the real ones, because the approved call is run with
them; the file is mode 0600, and askx prints only the scrubbed copy of the request, unless a person
asks for all of it (`session approve --show`).

`turn_results` holds every result of the halted turn except the halted call, captured in the
after-tool hook. `session approve` runs the halted call, appends its result, and calls
ToolNexus `RunWithAnswer` with `RelayAnswer(request.id, all results)`. `session decline`
does the same with an error result for the halted call. A call of the turn that needed approval
itself has no stored result; it is supplied as an error result ("not run: this call needs its
own approval; call it again if it is still wanted"). The file is deleted on success.

### 16.10 Audit record

One JSONL line per call:

```json
{"ts":"...","run_id":"...","call_id":"...","parent_id":"","depth":0,"session":"",
 "agent":"","profile":"claude","provider":"anthropic","model":"...","type":"text",
 "tools":"standard","approve":"deny","duration_ms":2020,"status":"ok","exit":0,
 "turns":2,"usage":{"in":3465,"out":33,"cached":1738,"total":3498,"estimated":false},
 "usd":0.0112,"usd_source":"profile",
 "tool_calls":[{"name":"bash","ok":true,"decision":"allow","reason":"","command":"..."}],
 "approvals":[{"id":"...","answer":"approved","by":"terminal"}],
 "files":[],"error":""}
```

`decision` is `allow`, `deny` or `ask`. `approve` is the mode the call was given, and
`bypass (acp)` for a run of an ACP profile (section 9). A call that was asked about has `decision`
`ask`, and `reason` `approved`, `declined` (with `: ` and the person's reason, scrubbed, when one
was given) or `expired`; one that stopped the run has `waiting for approval`; the guard's opinion
of a call is a `reason` of the form `guard: medium risk`, for a call it allowed too. `approvals`
has one entry per request that was answered: `answer` is `approved`, `declined` or `expired`, and
`by` is `terminal`, `callback` or `session`. `prompt` and `answer` are added only with
`audit.content: true`. `warnings`, a list of one-line strings, is added only when something
went wrong that did not stop the call: a price hook that failed, a media generation with no
cost, a video whose length was not known, a reply of another type or with more than one file,
a media tool that was not offered and why. It is how section 8 and 16.7 "record the failure in the audit log". When a profile's `fallback` was followed, the record names the profile
that answered and adds `"fallback_attempts":[{"profile","model","error"}]`, one entry for each
profile that failed first (all of them when none answered). Keep today's secret and base64
scrubbing; an attachment appears as its name and MIME type, never its bytes.

`askx audit --json` and `askx audit show RUN_ID --json` print one object:
`{"status":"ok","run_id","records":[...],"total":{"calls","turns","usage","usd"}}`. `records` are the
lines above for the run, in the order they were written, and `total` is their sum (`usd` is 0 when
no call was priced; the text says `usd -`). With no record in the log, `run_id` is `""` and
`records` is `[]`. `askx audit list --json` prints
`{"status":"ok","runs":[{"run_id","ts","status","exit","calls","agent","profile","type","usage","usd"}]}`, one
entry for each of the last 20 runs, the newest last: `ts` is when the run's last call ended,
`status`, `exit`, `agent`, `profile` and `type` are those of its top call, and `usage` and `usd` are
sums over its calls. An error is the object of any noun command (`{"status":"error","error"}`).

### 16.11 Price hook

`price_hook` is an absolute path, or one that starts with `~/`. It is run as given and never
looked up on `PATH`; any other value is exit 3 when the config is read. Input on stdin is one
JSON object: `{"provider","model","does","profile","url"}`, where `url` is the profile's `url`
as written (empty for a default endpoint). Output on stdout is one JSON object of at most 64
KB: `{"in","out","cached"}` for text and decision models (`in` and `out` required, `cached`
optional) or `{"unit"}` for image and video, all non-negative numbers. Timeout 5s. Run with a
clean environment plus `PATH` and `HOME`. Cache key is `provider|model|does`; cache file
`cache/prices.json` maps key to `{rates, fetched_at}`. An answer of all zeros is cached and is
not a price, so the next step applies. A failure is not cached.

### 16.12 `askx serve`

```
askx serve [--addr 127.0.0.1:7711] [--token-env ASKX_SERVE_TOKEN] [--chat [--origin URL]... [--sign-in]]
POST /v1/ask      body: {"prompt","agent","profile","files","schema","tools","budget","session","stream"}
                  reply: the object in 16.8; with "stream":true, NDJSON
POST /v1/decide   body: {"prompt","files","pick","rank","filter"}
                  reply: the object in 16.8
GET  /v1/agents   reply: {"status":"ok","agents":[{"name","does","description"}]}
POST /mcp         MCP server; one tool per agent, named askx_<agent>
```

A bearer token is required, on a loopback address too; the chat page on this machine is the one
exception (below). It is the value of the variable
`--token-env` names; with none set, `askx serve` is exit 3 and says which variable. A request
without `Authorization: Bearer TOKEN` (the scheme in any case) is 401 with
`WWW-Authenticate: Bearer realm="askx"`, whatever route it asks for. The server removes the
variable from its own environment once it has read it, so nothing a call starts can read it, and
prints it nowhere. The address is loopback by default; another one, a bare `:7711` included, is
served, with a warning on stderr that the token is the only protection and that TLS belongs in
front. The banner goes to stderr and nothing goes to stdout. A usage error, a config that does
not load and a failure to listen are JSON on stdout, exit 2, 3 and 5. SIGINT or SIGTERM stops the
server: it takes no more requests, waits up to 10 seconds for the calls that are running,
cancels what is left, closes every warm process and exits 0.

A request is one JSON object of at most 1 MiB with only the fields above; an unknown field, a
second value or an empty body is HTTP 400. `files` are paths inside the working directory the
server was started in. `schema` is the JSON Schema itself, as an object or a string holding
one, never a path. `tools` is a mode name. `budget` is a whole number of tokens or a string as
`--budget` takes it (`"200k"`, `"$1"`, `"none"`). `session` is a session name. `stream` asks for
the NDJSON of `--stream`, with one `error` line at the end if the call ended before it could send
its own end. `/v1/decide` takes `pick` and `rank` (lists of strings) and `filter` (a boolean) as
`askx decide` takes them, with `files` what the question is about, or the items of a filter. A
request has no field for the approval mode, the deny list, the working directory, a model or a
key. A `tools` or a `budget` that would raise what the call would have had is exit 3 (section
14). The reply is HTTP 200 and the object of 16.8 whatever its exit code; a body that cannot be
read is 400, a token that is missing or wrong 401, a route or method that is not there 404 or
405, a body over the limit 413. The config is read for each request.

`POST /mcp` is JSON-RPC 2.0 in the plain form of the Streamable HTTP transport (section 14). It
answers `initialize`, `ping`, `tools/list` and `tools/call` and offers tools only. An agent is a
tool named `askx_<agent>` with an input schema that allows its own fields and no others:
`prompt` (required) and `files` for every agent, `schema`, `tools`, `budget` and `session` for a
text agent, and `pick`, `rank` and `filter` for a decision agent. A call is the request of
`/v1/ask` or `/v1/decide` for that agent. Its result is the answer as text, and also as
`structuredContent` when the answer is a JSON object; a call that ended with any exit code but 0,
8 and 9 is `isError: true` with the error as its text and, for a run that is waiting for an
approval, the request and the two commands that answer it. Image and video agents are not
offered.

`--chat` adds a chat page at `/chat/`. It is off for everyone by default: it needs `chat.enabled: true`
in `askx.yaml` as well as the flag, else exit 3 with the command that turns it on. The setting alone
serves no page, and it is read when the server starts. Without the page nothing under `/chat` exists.

- **Sign-in.** The page's files are public. A request from this machine needs no sign-in: the
  connection and the Host are both loopback and no proxy header (`Forwarded`, `X-Forwarded-*`,
  `X-Real-Ip`, `Via`, `Cf-*`, `Tailscale-*`) is there. Every other request to `/chat/api/` does, this
  machine by its network address or a name included, and `--sign-in` asks here too, for a machine
  that other people also use or a tunnel that hides itself.
- **JWT.** The token is exchanged for a JWT (HS256, 30 days) in a cookie (HttpOnly, SameSite=Strict,
  path `/chat/api/`, Secure over https). Its key is derived from the token, so it outlives a restart
  with the same token and another token ends it. A sign-out is kept in `chats/.signed-out.json`. The
  bearer token does not open these routes and the JWT opens no other. An address may try 5 times a
  minute (429). A token shorter than 20 characters is exit 3.
- **Without a token** `--chat` runs only on a loopback address, with no `--origin` or `--sign-in` (else
  exit 3), and `/v1` and `/mcp` answer 401 to everything.
- **Addresses.** Host must be a loopback name, an `--origin` or, when the server listens on more than
  this machine, the number of a private IP address (a number cannot be rebound). A POST must have the
  matching Origin and `application/json`; else 403 or 415. `--origin` must be https unless it is
  loopback. Over a private IP address the page is plain HTTP, and the banner says so.
- **Runs** belong to the server and go on when the page closes; a page that returns gets what
  changed. One run at a time in a conversation. Stopping the server stops its runs, and they are
  marked as interrupted. A run is the call of `/v1/ask` with the same policy, budget and audit.
- **Attachments.** `POST /chat/api/uploads?name=NAME` takes one file as `application/octet-stream`, at most
  100 MB, under the same sign-in and Origin rules; its type is told from its content. A message names up
  to 10 uploads, or files of an earlier message, and they become `in-N.EXT` in the folder of the
  conversation: copied by a branch, removed by undo. An upload that is not sent goes after a day. A
  picture, a PDF and a text of up to 200 KB go into the message where the model can take them. An agent
  with tools is also told the path of every file, for a command that takes one, and its read tool may
  open these files and nothing else in that folder. An image profile takes no file, a video profile one
  picture (section 14). A file that nobody could use is 400, and nothing is sent.
- **Rewrite.** `POST /chat/api/rewrite` gives a better wording of a message and sends nothing. It is one
  call to the profile of the default agent, without that agent's instructions and with no tools. What it
  asks for depends on what comes out of the agent the message is for: an answer, an image or a video.
- **Agents.** A conversation has one agent or profile, the one it began with; another one is another
  conversation, and a message that names one is 400. A council and an image or video agent keep no
  memory: each message stands alone. Decision agents are not offered.
- **Settings.** `GET /chat/api/settings` lists the agents and profiles. `POST /chat/api/settings/default`
  sets `chat.agent`, `/agent` writes a global agent and `/remove` moves its file to `agents/removed/`.
  `when` and `steps` in `/agent` replace those of the file; absent, they stay. A start is refused on a
  profile that uses tools of its own, which cannot be held to `approve: every`.
  The page cannot loosen anything: a new agent has no tools or those of its profile, a mode is never
  taken by name, and `approve`, budgets, profiles and project agents are not changed here. What the
  form does not show stays as it is in the file.
- **Events.** With `chat.events: true` the server starts global agents by their `when`: `startup` (of
  the server), `every D` (5m or more), `daily|weekdays|mondays… HH:MM`, `cron M H D M W` in local time
  (no two starts less than 5 minutes apart; a time slept through, or passed while the server was off,
  runs once, none older than a day), and the machine conditions of the
  `events` package of aos. A level fires when it is reached and again only after it recovered; network
  and screen fire on a change. Each start is a new conversation. An agent whose last one works, or
  waits for an answer that can still be given, is not started; a machine event has a pause of 30 minutes
  and an agent at most 24 starts a day, whatever starts it; only those the person starts do not count. A
  notification says that it waits, failed, or is done and offers buttons, unless a page is in front, and a click opens the conversation: on macOS
  through a small app askx makes in `$ASKX_HOME/notify`, on Linux through `notify-send --action`, on
  Windows through the icon in the notification area, for a minute. A conversation that a person began
  tells the same way, unless a page is in front of them: the page says so on its event stream
  (`stream`, `front`) and with `POST /chat/api/front`, and what it said ends with that stream. `/settings/notify` posts a test.
  On macOS and Windows a question is a card instead (below), and a notification where the card does not open. Agent files and the setting are read again
  every 15 seconds, and `POST /chat/api/settings/events` sets it.
- **Runs.** Each start, and `POST /chat/api/schedule/run {name}`, is a run: one conversation, whose first
  message is the first of `steps`. When a message ends well the next step is sent; a failure, a stop, a
  declined request (once the agent has heard of it) or a spent budget ends the run, and the rest is not
  sent. The steps are those of the start. The agent's `budget` holds for all of them together. A run
  that waits for an approval goes on after a restart of the server; one that was working is `cut` and is
  not resumed. `$ASKX_HOME/schedule.json` keeps who is paused, when each start last happened, and the
  last 20 runs of each agent (`running`, `waiting`, `finished`, `failed`, `blocked`, `unanswered`, `stopped`,
  `cut`, `skipped`); a run whose request expires (`approve_ttl`) is `unanswered`, and the next may start. A start while the last run is not over is `skipped`, and several in a row are one entry. A
  file that cannot be read, or that another version wrote, is moved to `schedule.json.bad`. Who was paused is
  lost with it, so nothing starts by itself (`held` says why) until `POST /chat/api/settings/events {on: true}`,
  the switch on the page; a restart does not lift it. `finished` says that every step ended
  without an error, not that the work is right. `GET /chat/api/schedule` lists the agents with a start
  or steps, `POST /chat/api/schedule/pause {name, on}` pauses one: a time that passes meanwhile is not
  made up for, and neither is one while `chat.events` is off. An agent of the folder with the same name
  does not run in its place: the start is refused.
- **The card.** On macOS and Windows a request that waits, in any conversation, is asked on the desktop with the
  `show` package of aos: Chat, Block and Allow once, for a minute. Each card is a second copy of the
  program, there only while it shows. The answer returns in the process and is one of
  `…/answer`, with the same checks: the request still waits and has not expired, and the deny list is
  looked at again when the call runs. Allow is there only when the card shows exactly the stored arguments:
  nothing hidden, printable ASCII or Latin-1 letters only, no space at the end of a line, one argument
  only when it has several lines, and all of it on the card. It is off for the first second, no key
  presses it, and before it counts the stored arguments are compared with those the card showed. Time
  running out, Esc, a card that breaks or does not open, and Chat, which opens the conversation, are no
  answer. One card shows at a time, in the order of the questions. None opens while a page is in front or the screen
  is locked, and one goes when its question is answered elsewhere or a page comes to the front.
- **Buttons.** An answer may end with a fenced `buttons` block, one `LABEL | COMMAND` a line, at most
  8. `POST …/{id}/do {turn, action}` presses one of the last answer; the server reads the command from
  the saved answer, never from the request. It is a message, and under `approve: every` it approves
  that exact `bash` command once, in that run. The deny list, the working directory rule and the guard
  still apply. A line that cannot be shown whole (control characters, over 500 bytes) is left out.
- **Branching** copies the turns up to an answer, their files and the askx session up to there into
  a new conversation, which whoever gave that answer goes on with.
- **What an agent runs on.** Next to an agent the page shows the product and, where the owner of the mark
  allows it, its logo. The server reads it from the profile: the provider when it names one program, for
  `cli` and `acp` the last part of `command`, for an API the host of `url`. Speaking OpenAI's API does not
  make it OpenAI. Names and models are not looked at. Another product askx knows gets two
  letters of askx's own. What it does not know gets one icon with the command, the host, "Local server"
  or "Unknown". An answer keeps that of the profile that gave it, also after a fallback.
  Sources and terms: `internal/askx/chat_logos.md`.
- **Images and videos.** A message to an image or video agent or profile, and `/image`, is the direct
  call of section 3 with the same budget and audit. The server names the file.
- **Files.** An answer shows `files`; `files_unsure` is behind a closed line. A file is served by an
  ID and only from the conversation that lists it, with byte ranges, and its type is read from its
  first bytes. Images, video, audio and PDF are shown. SVG is shown only inside `<img>`: its own
  address is a download under `default-src 'none'; sandbox`. Everything else, HTML included, is only a
  download, with the start of a text shown as text. Links are resolved, and a file outside the
  working directory (or `$ASKX_HOME/media`) is not listed. Files are copied into the conversation up
  to 64 MB each and 200 MB a run. A larger one, one that looks like it holds a secret and one of
  `files_unsure` is left where it is and served from there while it has not changed. A file that
  looks like it holds a secret has no preview. At most 40 files of a run are shown.
- **Approval.** With `approve: ask` a run waits as in section 9 and the page shows the tool and its
  arguments, whole, with obvious secrets hidden; an answer runs that one call. What looks like a secret can
  hold a command, so a request with a hidden part is approved only after it was shown:
  `POST …/{id}/show` with `{request}` returns the arguments as they are and `seen`, which the approval
  brings along; without it the answer is 409. An expired request, or one with an argument over 100,000
  characters, can only be declined (409). A character that is not seen or turns the direction of the text
  (a control, a zero-width space, U+202E) is written out as `\u{202E}` by the server; a line break and a
  tab stay. What runs is the request as it is. The page cannot change
  the approval mode.
- **Records.** `$ASKX_HOME/chats/ID/chat.json` (0600), with the files made; the memory is the askx
  session `chat-ID`. `POST …/{id}/delete` deletes both, the session's
  backups and a request that waits; it is 409 while a run works. What a run wrote in the folder, the audit
  log and a history that an agent's own program keeps stay. One server with `--chat` at a time for an `ASKX_HOME`.
- **Untrusted text.** Answers are markdown rendered by the server with no raw HTML and no remote
  image, under a Content-Security-Policy that allows no inline script.
- A CLI profile's answer arrives in one piece, and a council has no memory between messages.

`askx warm` is removed. The server keeps ACP and `stream-json` CLI sessions warm (sections 11
and 14, and 16.5 for how their calls are told which run they belong to).

### 16.13 Library

```go
package askx

func New(opts ...Option) (*Client, error)
func (c *Client) Ask(ctx context.Context, prompt string, opts ...Option) (*Result, error)
func (c *Client) Decide(ctx context.Context, prompt string, opts ...Option) (*Result, error)
func (c *Client) Approve(ctx context.Context, session, requestID string, opts ...Option) (*Result, error)
func (c *Client) Decline(ctx context.Context, session, requestID, reason string, opts ...Option) (*Result, error)
func (c *Client) Show(session, requestID string) (req *PendingRequest, seen string, err error)
func Seen(code string) Option // with Approve, for a request that is Partial: what Show gave

// Options: Home, Workdir, Agent, Profile, ModelID, Tools, Budget, BudgetUSD, Approve,
// Session, Schema, File, Attach, Media, Out, System, OnEvent, OnApproval, Price,
// Pick, Rank, Filter.
// ModelID overrides the profile's model (Model is the type Price is given). Attach(src string)
// takes an image or a PDF as a path, an http(s) URL, a data: URI, "-" or b64:FILE;
// Media(MemMedia) takes one held in memory. For Decide both also take audio and video.
// Pick(options ...string), Rank(items ...string) and Filter() belong to Decide: Ask with one of
// them is ErrUsage, and so is Decide with Session, Schema, System, Attach or Media.
// An image or video call (an Agent or Profile that does image or video, or an Out with a
// picture's extension) needs Out, and Session, Schema, System, Attach and Media are ErrUsage.

type PendingRequest struct {
	ID, Kind, Prompt string
	Data             map[string]any // for an approval: tool, arguments (secrets scrubbed), reason
	Partial          bool           // a part of the arguments is hidden or cut
}
func OnApproval(fn func(PendingRequest) (ok bool, reason string)) Option

type MemMedia struct {
	Name string // a label
	Data []byte // the image or PDF
	MIME string // sniffed from Data when empty
}

type Model struct{ Provider, Model, Does, Profile, URL string }
type Rates struct{ In, Out, Cached, Unit float64 } // USD per 1M tokens, or per image or second
func Price(fn func(Model) (Rates, bool)) Option    // in place of the price hook, same cache
```

`Price` returns false for a model it cannot price, which falls through to the profile's price.
A `Cached` of 0 means the `In` rate; zero rates are not a price (section 8).

`OnApproval` is the resolver of section 9: it is called, one request at a time, for each call
that needs approval, with the arguments scrubbed, and returns whether to run it. The reason it
returns is for the audit record only; the model is not told it (section 9). A run that has one
never stops for approval. `OnEvent` is called for one event at a time, in order, and the two can
run at the same time on different goroutines, so state they share needs a lock.

`Approve` and `Decline` continue a run that stopped (`Result.Pending` set, `ErrPending`); they
take the options of `Ask`, because the continued run may stream, or need another approval, and
its `Result` says so. `ErrPending` is the error of a run that stopped.
`Approve` refuses a request that is `Partial` (`ErrDenied`) without `Seen`; `Show` gives the whole request
and that code. An `OnApproval` callback is given the scrubbed copy too, and `Partial` says so.

`Result` is the object in 16.8. A `Decide` that answers no (exit 8) or unsure (exit 9) returns the
`Result` and a nil error: those are answers, and `Result.ExitCode` says which. `Ask` always returns the `Result`; its error wraps the sentinel
of the exit code (`ErrUsage` for 2, `ErrConfig` for 3, `ErrIncomplete` for 4, `ErrIO` for 5,
`ErrDenied` for 6, `ErrPending` for 7) so `errors.Is` works; exit 1 has no sentinel and its
error carries the reason. `New` fails with `ErrConfig` when `askx.yaml` cannot be used. A
relative path given to `File` or `Out` is resolved against the process working directory, as
`-f` and `-o` are; a caller that sets `Workdir` passes absolute paths. The old `Request`,
`Ask(ctx, Request)` and the template, catalog and warm functions in `askx.go` are deleted.

## 17. The code at the start of the build

Module `github.com/muthuishere/askx`, Go, one main package at `internal/askx` (about 6,600
lines without tests). `task check` is the gate and was green on the starting commit. The right
hand column says what became of each file.

On the starting commit **the ask path existed twice.** `ask()` in `cli.go` and
`executeSingle()` in `api.go` were parallel implementations with their own hooks. Milestone 1
collapsed them into one function that the CLI, the library and the server all call.

| File | What it is | What happens |
|---|---|---|
| `cli.go` | command dispatch, flags, the CLI ask path | dispatch and flags rewritten; ask path removed in favour of the shared one |
| `api.go` | library ask path, `Request`, `Result` | becomes the single ask path; `Request` becomes internal |
| `config.go`, `profile.go`, `profile_ext.go`, `profile_sync.go` | `profiles.yaml`, profile commands | rewritten for `askx.yaml` and section 16.2 |
| `importcfg.go`, `stylefile.go` | config import, user style files | deleted |
| `template.go`, `catalog.go` | templates, catalog, subagent export | deleted; replaced by `agent.go`; keep the host-agent export, fed from agents |
| `coretools.go` | harness selection, `soul` loading | keep harness selection with the new names; drop soul and native |
| `adapter.go`, `devin.go` | CLI, ACP and Devin backends | kept; ACP always bypass |
| `warm*.go`, `session_warm.go` | warm daemon | the daemon, its socket and the `warm` command are deleted; the ACP and CLI session adapters stay, and `warm_pool.go` keeps them for `serve` |
| `budget.go` | per-call budget | replaced by the ledger (16.6) and estimates (16.7) |
| `permissions.go` | deny list, workdir rules | kept; gains the `ask` decision |
| `audit.go` | audit records | new record shape (16.10), run tree view |
| `session.go`, `session_hist*.go` | sessions | kept; gains `approve` and `decline` |
| `fallback.go` | fallback chains | kept; same `does` only |
| `schema.go`, `stream.go`, `attach*.go`, `image*.go`, `input.go`, `envfile.go` | schema repair, streaming, attachments | kept; event and field names updated |
| `init_doctor.go`, `models.go` | init, doctor, model listing | kept; write and check the new config |
| `install.go`, `assets/SKILL.md`, `assets/help.txt` | skill install, embedded skill and help | rewritten text; see section 7 |
| `jev.go`, `internal/jev/`, `cmd/jevx/` | the JevX port | deleted; `decide` uses the ToolNexus classifier directly |
| `askx.go`, `askx_session_api.go` (repo root) | public library | rewritten to 16.13 |

`skills/askx/SKILL.md` must stay byte-identical to `internal/askx/assets/SKILL.md`
(`task skill:sync`); `task check` compares them.

## 18. Build order

Each milestone ends with `task check` green and its tests from section 13 passing. Delete
old tests with the code they test; do not keep a test for removed behaviour.

**M0. Test kit and ToolNexus contract tests.** Build the mocks of section 13 in
`internal/askx/testkit` (reuse the fake ACP in `adapter_test.go` and the scripted servers in
the existing tests). Write every Layer 1 test. No product code changes.
*Done when:* all Layer 1 tests pass, or each failure has led to a correction of sections 9
and 15 in the same commit.

**M1. One ask path, new config, new CLI skeleton.** Collapse the two ask paths. Load
`askx.yaml`. Implement `config`, `profile`, `init`, `doctor`, the new flags, `--tools` with
four values, the result JSON of 16.8 and the exit codes of section 12. Delete jev, templates,
catalog, style files, import, native mode.
*Done when:* `askx "hi"`, `askx -p NAME "hi"`, `--json`, `--stream`, `--schema`, `-f`, `-o`
and `--session` work against the mock LLM for `openai` and `anthropic`, and against the mock
CLI and mock ACP.

**M2. Agents.** Agent files, `@name`, project over global, `agent list|add|show|remove`,
the trust rules of 16.4, host-agent export from agents.
*Done when:* the Agents and Config groups of Layer 2 pass.

**M3. Budget.** Ledger, estimates, `--budget` in tokens and USD, price order, hook and
cache, `askx config price`.
*Done when:* the Budget group passes, including two concurrent children writing one ledger.

**M4. Composition.** Environment contract, depth, policy inheritance, the rewritten skill
that teaches `askx @agent`, skill installed into every text run.
*Done when:* the Composition group passes, including a mock LLM whose scripted bash call runs
the real `askx` binary as a child and is stopped by the shared budget.

**M5. Approval.** `ask` mode, terminal and callback resolvers, stop with exit 7, pending
file, `session approve` and `decline`, expiry, ACP bypass marking, the optional guard.
*Done when:* the Approval group passes.

**M6. Decide.** `askx decide` on the ToolNexus classifier, bands, `--pick`, `--rank`,
`--filter`, the text-profile fallback.
*Done when:* the Decide group passes.

**M7. Media.** Image and video profiles through ToolNexus media, `-o` by extension,
media tools for text agents, per-unit cost.
*Done when:* an image and a video are produced through the mock media client by a direct
call and by a text agent's tool call, and both are charged to the ledger.

**M8. Audit and server.** New record, `askx audit` tree, `list`, `show`; `askx serve` with
HTTP, MCP and warm sessions.
*Done when:* the Audit and Server groups pass.

**M9. Library and docs.** Public package per 16.13, `examples/`, README, `site/` docs,
`docs/` (remove or rewrite PROFILES, SESSIONS, IMAGES, LIBRARY, JEVX-CONSOLIDATION, `jevx/`),
the embedded help and skill. Remove the "Status: design only" line from this file and move
it to `docs/SPEC.md`.
*Done when:* no doc, help text or example mentions a removed flag, command or file, checked
by grep for: `--coretools`, `profiles.yaml`, `askx jev`, `askx warm`, `--max-cost`,
`--stream-json`, `soul`, `template`.

## 19. Working rules

- **No compatibility code.** No aliases for old flags, keys or commands, no migration.
- **Do not invent surface.** If a flag, key, command or field is not in this file, do not
  add it. If the build needs one, add it to section 16 in the same commit and say why in the
  commit message.
- **Do not guess ToolNexus behaviour.** Read the source in the Go module cache
  (`go list -m -f '{{.Dir}}' github.com/muthuishere/toolnexus/golang`) or add a Layer 1 test.
  Stay on v0.32.0 unless a milestone cannot be done without an upgrade; then say so and stop.
- **No network in tests.** No real keys, no installed CLIs. Everything goes through the kit.
- **No secrets in files.** Config stores env var names. Never print a key; keep the existing
  redaction.
- **Security defaults do not move.** `approve: deny`, deny list on, workdir confinement on,
  server on loopback with a token, audit always on. A test that needs otherwise sets it
  explicitly.
- **No claims.** No performance, benchmark or "first" claims in docs; state what was tested
  and on what date, as the current README does.
- **Windows.** `task check` cross-compiles for Windows; file locking, process spawning and
  IPC need a Windows implementation, even if untested.
- **When stuck.** If two parts of this file conflict and section 16 does not settle it, pick
  the safer reading (less access, less spend), note it under section 14, and continue.

