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
askx decide "does this log show a failure?" -f ci.log     # yes or no; exit 0 or 1
askx decide "which fix is safest?" --pick a.patch,b.patch
askx decide "order by urgency" --rank bug1,bug2,bug3
cat items.txt | askx decide "is this about billing?" --filter
```

Built on the ToolNexus classifier (see section 13). Mapping:

| askx | ToolNexus question | Answer |
|---|---|---|
| yes or no | noul | a probability that it is true |
| `--pick` | choice | one option, with probabilities |
| `--rank` | score per item, then sorted | an ordering |
| `--filter` | noul per item, batched | the items that pass |

A yes-or-no answer has three outcomes, not two. ToolNexus bands a probability as yes at 0.8
or above, no at 0.2 or below, and **unsure** in between. `askx decide` exits 0 for yes, 1 for
no, and a separate code for unsure, so a script never mistakes "not sure" for "no". The bands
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
running its own agent, outside askx policy) survives is open; see section 12.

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

`ask` is one mechanism, the ToolNexus suspension protocol (section 13), with three ways to
answer it:

1. **Terminal:** askx answers the suspension by prompting on the TTY.
2. **Library and stream:** the caller supplies the resolver (`askx.OnApproval`); `--stream`
   emits a `pending` event carrying the request before waiting.
3. **Stop and resume:** with no resolver the run halts with status `pending`. askx exits with
   a "needs approval" code and prints the request ID; `askx --session S --approve ID` resumes.

With no terminal, no resolver and no session, `ask` behaves as `deny`.

The request and answer use the ToolNexus shapes unchanged
(`{id, kind, prompt, url, data, expiresAt}` and `{id, ok, data, reason}`), so MCP elicitation
and ACP permission requests go through the same `approve` setting instead of being
auto-allowed.

**Resume re-runs work.** ToolNexus re-executes the suspended tool on resume, and a durable
resume replays the whole turn, so every tool in that turn runs again. askx asks *before* the
tool runs, which keeps the asked-about call safe, but sibling calls in the same turn can
repeat. The spec must either run secure calls alone in their turn or accept and document it.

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

## 12. Open

- **Daemon:** whether `askx serve` gets a background mode, or that stays with systemd,
  launchd or a container.
- **Native mode:** keep an external CLI's own agent as a fifth `tools` value, or drop it.
- **Sessions:** whether a follow-up continues the last session by default or only with
  `--session`.
- **Exit codes:** the code for "needs approval", and the full table.
- **Resume and repeated tool calls:** see section 9.
- **Resume API:** ToolNexus halts cleanly with status `pending`; the exact call askx uses to
  resume a stored conversation with an answer has not been traced yet.
- **Routing:** ToolNexus has agent-router, model-router and is-complete roles. They could pick
  an agent or the cheapest capable model automatically. Not in scope yet.

## 13. What ToolNexus already provides (read 2026-12-19, v0.32.0, source only, not run)

**Suspension (asks).** Any tool or before-tool hook can return a result carrying a pending
`Request` of kind `authorization`, `approval` or `input`. The client calls the host's
`WaitFor` resolver; on an ok `Answer` it re-executes the tool once with the answer attached.
With no resolver the run halts with status `pending` and the request, instead of hanging.
Streams emit a `pending` event first. MCP elicitation is bridged to the same two types. ACP
permission requests have their own `OnPermission` hook and are otherwise auto-allowed.

**Classifier.** A judgment call with typed questions (noul, choice, score) and calibrated
answers, no free text. Backends: TypeSafe, OpenRouter, Cloudflare, Vercel, OpenAI Decisions,
custom. Also: a custom function, a static recorded corpus for CI, a record-and-replay tape, an
answer cache, and batching. An older mode that emulates it over a chat model is deprecated.

**On top of the classifier.** `Ask` (banded answers), `Gate` and `Policy` (rules over answers;
an uncertain answer escalates as an `input` request rather than deciding), and ready-made
checks: tool guard, tool and skill relevance, tool-result filter, is-complete, plus role
prompts for agent routing, model routing and content screening.
