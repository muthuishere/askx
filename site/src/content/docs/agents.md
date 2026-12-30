---
title: Agents
description: An agent is one markdown file with a type, a description and instructions. Call it with @name, keep it in a repository, export it to other tools.
---

An agent is one markdown file: a few lines of frontmatter, then the instructions, which become the system prompt. You call it by name with `@name`. An agent with a `schema` is a typed function: the same shape in `data` every time.

| Page | What it covers |
|---|---|
| This page | write an agent, call it, the `askx agent` commands |
| [Agents in a repository](/askx/agents-project/) | global and project agents, and what a project agent cannot do |
| [Agents in other tools](/askx/agents-export/) | your agents in Claude Code, Codex and OpenCode |

## The file

```markdown
---
does: text
description: Review a diff for bugs
profile: claude
tools: none
schema: {type: object, required: [ok], properties: {ok: {type: boolean}, issues: {type: array, items: {type: string}}}}
budget: {tokens: 50k}
---
You review diffs. Report only real defects.
```

Save it as `~/.config/askx/agents/reviewer.md`. The file name is the agent's name: lower case letters, digits, `-` and `_`.

| Key | Required | Notes |
|---|---|---|
| `does` | yes | `text`, `image`, `video` or `decision` |
| `description` | yes | One line. `askx agent list` shows it, and so does the skill a model reads to learn which agents it can call. |
| `profile` | no | A profile in `askx.yaml` that does the same thing as the agent. Without it the agent uses `defaults.<does>`. |
| `model` | no | Replaces the profile's model, but only while the agent runs on its own profile. With `-p` naming another profile, it is dropped. |
| `tools` | no | Text agents only: `standard`, `none`, `freehand`, `code`, or `own` with a `cli` profile. |
| `ask`, `rounds` | no | Text agents only: profiles and `@agents` that answer first, and how often. See [Ask several models](/askx/council/). |
| `approve` | no | Text agents only. `every` asks before each change, inside the folder too: each write, each MCP tool, and each command that does more than show something. It can only make things stricter. |
| `makes` | no | Text agents only. `image` or `video`: what the tool it runs makes, so the [chat page](/askx/serve/#chat-page) can word a prompt for it. |
| `schema` | no | Text and decision agents. A JSON Schema, written inline or as a path relative to the agent file. See [Structured output](/askx/structured-output/). |
| `budget` | no | `{tokens, usd}`. May lower the budget of a run, never raise it. |

- The file starts with a `---` line, the frontmatter ends at the next `---` line, and everything after is the body. An agent with no body uses the default system prompt.
- Any other key is an error. So is a `profile` that is not in `askx.yaml` or that does something else than the agent does (a text agent cannot name an image profile, and a decision agent cannot name a text profile).
- A file that does not parse, or breaks a rule above, fails every call that names it with exit 3. The message names the file and the key and never repeats the file's text.
- Where a setting can come from several places the order is: flag, then agent, then profile, then `askx.yaml`. A `--budget` flag typed at the top has the last word over an agent's `budget`. A call made by a model inside a run can only lower the limits of that run: a flag above them is exit 3 ([Budget and cost](/askx/budget/)).

## Ready-made agents

Five come with Askx. Add one by its name:

```bash
askx agent add review     # real defects in a diff or a file, worst first
askx agent add debug      # the likely cause of a failure, and the next check to run
askx agent add plan       # a goal into a short, ordered plan
askx agent add council    # several models answer, debate and settle on one recommendation
askx agent add askx-ops   # looks after your computer: what uses memory, what is slow
```

Each becomes a file in `~/.config/askx/agents/` that you can read and change; the flags of `agent add` replace what is in it. The first four have no tools: they work from the text and files you give them. `askx-ops` runs commands and asks before every change, so it is best used on the [chat page](/askx/serve/#chat-page), and it is not copied into your coding agents. `askx init` adds it. The others also go to the coding agents that `askx init` set up, and `askx serve` offers them [over MCP](/askx/serve/#mcp) as `askx_review`, `askx_debug`, `askx_plan` and `askx_council`.

## Call an agent

```bash
askx @reviewer "check this diff" -f change.patch
git diff | askx @reviewer "check this diff"
askx @reviewer --json "check this diff" -f change.patch
```

For the agent above the plain output is the answer as one line of JSON (an example reply from a mock model):

```json
{"issues":["end is one past the last item: the page is one element too long"],"ok":false}
```

With `--json` the same value is in `data`, and `agent` says which agent answered.

- `@AGENT` is the first word of the prompt when it starts with `@`. A word that starts with `@` and is not a valid agent name is exit 2, so a typo does not spend a call on the default profile. An `@` anywhere else is prompt text.
- `--system` cannot be combined with `@AGENT` (exit 2): the agent already has its own.
- `-p`, `--model`, `--tools`, `--budget` and `--schema` on the command line override what the agent sets.
- An agent that does `image` or `video` makes a file and needs `-o`, as in `askx @logo "a coffee shop" -o logo.png`: [Images and video](/askx/media/).
- An agent that does `decision` answers yes, no or unsure: [Decide](/askx/decide/).
- A model with tools can call an agent through the shell, with the same budget, policy and audit record as the run it belongs to: [Composition](/askx/composition/).

## The agent commands

```bash
askx agent list
askx agent show reviewer
askx agent add ci-judge --does decision --description "Decide whether a CI log shows a real failure" \
  --body "You read CI logs. A failure is a test, build or deploy step that ended with an error. A warning is not a failure."
askx agent remove ci-judge
```

| Command | What it does |
|---|---|
| `agent list` | One row per agent file found: `name`, `does`, `description`, `profile` (the one it will use), `source` (`project` or `global`), `path`, `active` and, for a file that is not valid, `error`. It prints every row and exits 3 if any file is not valid. |
| `agent show NAME` | The agent that wins, with `model`, `tools`, `schema`, `budget`, `body` and `shadows` as well. |
| `agent add NAME` | Writes `$ASKX_HOME/agents/NAME.md`. Flags: `--does` and `--description` (both required, except for a [ready-made agent](#ready-made-agents)), `--ask`, `--rounds`, `--profile`, `--model`, `--tools`, `--schema` (JSON or a file; the agent keeps its own copy), `--budget` (repeatable: tokens, or USD with a leading `$`), `--approve`, `--makes` and `--body TEXT` (`-` reads the text from stdin). It checks the agent as a load would before it writes, and refuses a name that exists (exit 3). |
| `agent remove NAME` | Deletes a global agent. For a project agent it says so and exits 3: delete the file in the repository. |
| `agent export [--dir D]` | Writes a definition of each agent for other coding agents: [Agents in other tools](/askx/agents-export/). |

## What was checked

The commands on this page were run on 2026-12-19 against a local mock server, not a live provider. This Go test passed the same day: `TestS16_4_Agent_AnyKeyOutsideTheTableIsExit3AndNamesTheKey`.
