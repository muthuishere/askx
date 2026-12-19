# askx next: design spec

Status: **design only, nothing here is implemented yet.** Agreed in discussion on 2026-12-19.
It replaces the current surface; there is no backward compatibility, because nobody depends on
the old one.

## 1. The idea

askx is `sh -c` for models: one call in, one result out, always inside a budget, a policy and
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
or above, no at 0.2 or below, and **unsure** in between. `askx decide` exits 0 for yes, 8 for
no and 9 for unsure, so a script never mistakes "not sure" or an error for "no". The bands
are configurable.

A `does: decision` profile names a classifier backend: `typesafe`, `openrouter`,
`cloudflare`, `vercel`, `openai` or `custom`. `defaults.decision` may also point at a text
profile; askx then gets the answer shape through a schema. That path is uncalibrated (the
probabilities are not real), and the result says so with `calibrated: false`.

### Media

Image and video go through ToolNexus media (v0.32.0, already the pinned version): API clients
for OpenAI, OpenRouter, fal, ElevenLabs and A2E, CLI clients for Grok, Codex and Google's CLI,
a JSON style for any HTTP provider, and custom clients. askx adds no provider code; it maps a
profile to a ToolNexus media client, writes the file to `-o`, and charges the budget.

ToolNexus offers media as typed calls (used for direct calls) and as model tools
(`generate_image`, `generate_video`), which a text agent gets when an image or video default
is configured.

## 4. Global config

```yaml
# ~/.config/askx/askx.yaml   (mode 0600)
budget: { tokens: 1m, usd: none }   # per run, shared by the whole agent tree
approve: deny                       # deny | ask | bypass
approve_ttl: 1h                     # how long a stopped run waits for an approval
tools: standard                     # standard | none | freehand | code
depth: 3                            # how deep agents may call agents
audit: { content: false, keep_days: 30 }

defaults:
  text: claude
  image: fal
  video: fal-video
  decision: jev

profiles:
  claude: { does: text, provider: anthropic, model: MODEL_ID, key_env: ANTHROPIC_API_KEY,
            mcp: ~/mcp.json, skills: [~/skills] }
  local:  { does: text, provider: openai, url: http://127.0.0.1:11434/v1, model: qwen3:4b }
  codex:  { does: text, provider: codex-cli }
  fal:    { does: image, provider: fal, model: MODEL_ID, key_env: FAL_API_KEY, cost: 5k }
  jev:    { does: decision, provider: jev, url: https://..., key_env: JEV_KEY }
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
| `standard` (default) | bash, read, write, edit, grep, glob, plus MCP and skills |
| `none` | nothing; the bare model |
| `freehand` | standard plus the history tool to prune its own context |
| `code` | writes JavaScript that calls the tools |

Image, video and decision calls ignore `tools`. Whether a `native` mode (an external CLI
running its own agent, outside askx policy) survives is open; see section 14.

## 7. Composition

Every run gets the **askx skill**. It costs one line of context until needed; then the model
reads it and runs `askx @agent "..."` through the shell. Composition is the CLI calling
itself, so it is the same mechanism inside askx, inside Claude Code or Codex, in `code` mode
and in CI. `--tools none` has no shell and cannot compose.

A child askx process inherits through the environment:

- the run ID, and with it the **budget ledger** for the whole tree,
- the **policy**, which a child may tighten but never loosen,
- the **depth**, refused past the limit.

`askx serve` also exposes every agent as an MCP tool for hosts that prefer that.

## 8. Budget

**Tokens are the recommended budget.** Prices change often and differ by provider; a token
count does not. USD is optional and off by default.

```sh
askx --budget 200k "..."
askx --budget '$0.50' "..."
askx config set budget.usd 10
```

- Default: 1,000,000 tokens per run, covering every nested call.
- Metered backends use reported counts. Unmetered backends (agent CLIs, ACP, native Devin)
  are estimated from the text sent and received and marked `estimated`.
- Media profiles charge `cost` tokens per image or per second when the provider reports none.
- Reaching either limit stops the run with exit 4, keeping partial usage in the audit record.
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

Nothing is counted as free, so an unpriced profile cannot slip under a USD limit.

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
  failure in the audit log.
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
- The destructive-command deny list is separate: `bypass` skips the question, but `sudo`,
  `mkfs` and the rest stay refused unless that list is turned off on its own.
- Secure operations: destructive shell commands, writes outside the workdir, and paid
  generation.

`--approve deny|ask|bypass` sets the mode for one call. It can tighten the global setting but
not loosen it unless the caller is the user at the top of the run.

### How `ask` works

`ask` is the ToolNexus suspension protocol (section 15). askx's before-tool hook already
decides allow or deny for every tool call; under `ask` it returns a pending `approval`
request instead of a denial. The tool has not run at that point. There are two ways it is
answered.

**Inline: someone is there to answer.** askx gives the ToolNexus client a resolver.

1. **Terminal:** the resolver prompts on the TTY.
2. **Library and stream:** the resolver is the caller's `askx.OnApproval`; `--stream` emits a
   `pending` event carrying the request before waiting.

On yes, ToolNexus runs the tool itself, once, without going back through the hook. On no, the
model sees a declined result and carries on. Other tool calls in the same turn are unaffected.

**Stop and resume: nobody is there.** With no resolver the run halts with status `pending`,
the transcript and the request.

```sh
askx --session build "deploy the staging branch"
# exit 7; prints {"status":"pending","session":"build","request":{"id":"...","kind":"approval",
#                 "prompt":"Approve the call to bash?","data":{"tool":"bash","arguments":{...}}}}
askx session approve build REQUEST_ID          # or: askx session decline build REQUEST_ID "reason"
```

- A session is required; without one, `ask` with no resolver behaves as `deny` (exit 6).
- The request has a lifetime (`approve_ttl`, default 1h). After it, the approval is refused.
- The request ID must match the one stored, so a stale or misrouted approval cannot be
  applied to a different call.

What askx must do to resume correctly, because of how ToolNexus resumes (section 15):

- ToolNexus does **not** run the tool on a stored-transcript resume. The host supplies the
  output. So on `session approve`, askx runs the approved call itself, under the same workdir and
  deny-list rules, and hands the output back.
- On resume ToolNexus discards every tool result of the halted turn and rebuilds them from
  what the host supplies. Tool calls in that turn run concurrently, so siblings of the halted
  call have already run. askx must therefore **store every tool result of the turn by call
  ID** as it happens and supply all of them on resume. A missing one becomes an error result,
  and the model would likely repeat the call.
- A plain decline marks every call of the turn as declined, including siblings that
  succeeded. askx instead answers with the real sibling results and an error result for the
  declined call only.
- If a turn holds several calls needing approval, only the first halts the run. The rest
  halt again on the following resume, one approval per round.

Nothing is executed twice on this path.

MCP elicitation uses the same request and answer types, so it follows the same two paths.

### ACP agents

ACP profiles do not take part in suspend and resume. An ACP session is always started in
bypass mode and its permission requests are answered with allow, as today. This is a
deliberate limit for now: an ACP agent keeps its own context, so stopping it in one process
and resuming it in another is hard to get right.

- The tools askx itself runs for an ACP profile still go through the deny list, workdir
  rules and audit.
- `approve: ask` has no effect on what the ACP agent does inside its own session. The audit
  record marks such runs `approval: bypass (acp)` so this is visible.
- Under `approve: deny`, an ACP profile still runs. A user who wants strict approval should
  use an API profile.

### Optional risk guard

```yaml
guard: off        # off | on; uses defaults.decision
```

ToolNexus ships a ToolGuard that rates each tool call on a four-level rubric (harmless,
reversible, consequential, destructive) and returns allow, ask or deny. When `guard` is on:

- it runs after the fixed rules and can only **raise** a decision (allow to ask, ask to deny),
  never lower one;
- a classifier error counts as deny;
- each check is a decision call charged to the budget and written to the audit record.

ToolNexus is explicit that a classifier interprets and never authorises. The fixed rules
(deny list, workdir, paid generation) remain the control; the guard is an extra net.

askx is an accident guard, not a sandbox. Isolation is the container's job.

## 10. Audit

Always on. An agent cannot disable it.

```sh
askx audit                # the last run as a tree: who called whom, what each spent
askx audit list
askx audit show RUN_ID --json
```

Each record: run and parent IDs, agent, profile, type, tokens and USD with the `estimated`
flag, how the USD was priced (reported, hook, profile, default), every tool call with its
allow, deny or ask decision, approvals, files produced, exit code. Keys and base64 payloads
are never written. `audit.content` controls whether prompts and answers are logged.

## 11. Server and library

```sh
askx serve        # foreground; loopback and token auth by default
```

- HTTP: the same Ask call as the CLI.
- MCP: every agent as a tool.
- Keeps ACP and CLI sessions warm.
- A request may lower the server's budget and policy, never raise them.

```go
c := askx.New(askx.Budget(200_000))
res, _ := c.Ask(ctx, "summarize this", askx.File("notes.md"))
img, _ := c.Ask(ctx, "draw the auth flow", askx.Agent("diagram"))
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
and errors all fall to the else branch, and the code says which.

## 13. Tests

The design leans on ToolNexus behaviour that was read from source and not run. Before and
during the build, a test suite with mock backends pins that behaviour down, so nothing has to
be rediscovered or redone. No test needs a network, a key or an installed CLI.

### Mocks

| Mock | What it is | Used for |
|---|---|---|
| Mock LLM | a local HTTP server that speaks the OpenAI and Anthropic wire formats and replays a script of turns (text, tool calls, usage numbers) | every loop, budget, approval and schema test |
| Mock ACP | a child process speaking ACP JSON-RPC over stdio, scripted the same way, able to send permission requests | ACP bypass, estimates, warm sessions |
| Mock CLI | a small executable that prints a scripted answer | unmetered estimates, child-process inheritance |
| Mock classifier | ToolNexus's static recorded-answers mode | `decide`, the risk guard |
| Mock media | a ToolNexus custom media client that returns a fixed file and optional usage | image and video, per-unit cost |
| Mock price hook | a script that returns fixed rates and counts its calls | price order and cache |

askx already has a fake ACP agent and scripted HTTP servers in its tests; these extend them
into one shared test kit rather than starting over.

### Layer 1: ToolNexus contract tests

These test ToolNexus only. They confirm each claim in section 15 and fail loudly when a
ToolNexus upgrade changes one.

- A before-tool hook returning a pending request halts the run with status `pending`, the
  request and the transcript, when no resolver is set.
- With a resolver and a yes, the tool runs exactly once and the hook is not consulted again.
- With a resolver and a no, the model receives a declined result and the run continues.
- `RunWithAnswer` refuses an answer whose ID does not match.
- `RunWithAnswer` does not run the tool; a yes with no output is an error.
- A single output lands on the first call of the turn, not the halted one.
- Results supplied per call ID land on the right calls; a missing one becomes an error result.
- Sibling calls in the halted turn have already run by the time the run halts.
- A plain decline marks every call of the turn as declined.
- Two approval-needing calls in one turn halt one at a time.
- The same halt and resume work on the Anthropic wire format.
- An ACP permission request is auto-allowed when no handler is set.
- Classifier: a yes-or-no answer bands to yes, no and unsure at the documented thresholds;
  choice and score answers decode; the static mode needs no network.
- Tool guard: each rubric level maps to allow, ask or deny; a classifier error is deny when
  set to fail closed.
- Media: a custom client's file comes back through the typed call and through the
  `generate_image` tool; reported usage is passed through; "unavailable" falls to the next
  client.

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
- **Audit (10):** the run tree with parent IDs; every decision recorded; keys and base64 never
  written; an agent cannot disable it.
- **Server (11):** loopback and token by default; a request can lower but not raise budget and
  policy; agents listed as MCP tools.

### Rules

- Layer 1 is written first, before any askx code changes. If a test contradicts the spec, the
  spec is corrected, not the test.
- Every spec statement about behaviour gets at least one test, named after the section.
- The suite runs in the existing local gate (`task check`).

## 14. Open

- **Daemon:** whether `askx serve` gets a background mode, or that stays with systemd,
  launchd or a container.
- **Native mode:** keep an external CLI's own agent as a fifth `tools` value, or drop it.
- **Sessions:** whether a follow-up continues the last session by default or only with
  `--session`.
- **Routing:** ToolNexus has agent-router, model-router and is-complete roles. They could pick
  an agent or the cheapest capable model automatically. Not in scope yet.

## 15. What ToolNexus already provides (read 2026-12-19, v0.32.0, source only, not run)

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

- With no resolver, `Run` returns status `pending`, the request and the transcript so far.
- The answer must echo the request ID or the resume is refused.
- A yes must carry outputs: `AnswerOutput(id, output)` for one call, or
  `RelayAnswer(id, results)` with one result per call ID. A yes with no output is an error.
- All results after the halted assistant turn are dropped and rebuilt from the answer. A
  single output is applied to the **first** call of the turn, not to the call that halted, so
  askx always uses the per-call form.
- `AnswerDeclined(id, reason)` gives every call of the turn a declined result.
- The run then continues from the transcript with no new user message.

All askx backends, including agent CLIs, ACP and native Devin, run through this same client
loop. ACP permission requests are separate: an inline `OnPermission` hook, auto-allowed when
unset. askx leaves ACP in bypass (section 9).

**Classifier.** A judgment call with typed questions (noul, choice, score) and calibrated
answers, no free text. Backends: TypeSafe, OpenRouter, Cloudflare, Vercel, OpenAI Decisions,
custom. Also: a custom function, a static recorded corpus for CI, a record-and-replay tape, an
answer cache, and batching. An older mode that emulates it over a chat model is deprecated.

**On top of the classifier.** `Ask` (banded answers), `Gate` and `Policy` (rules over answers;
an uncertain answer escalates as an `input` request rather than deciding), and ready-made
checks: tool guard, tool and skill relevance, tool-result filter, is-complete, plus role
prompts for agent routing, model routing and content screening.

**Media.** See section 3.
