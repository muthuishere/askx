---
title: Agents
description: An agent is one markdown file with a type, a description and instructions. Call it with @name, keep it in a repository, export it to other tools.
---

An agent is one markdown file: a few lines of frontmatter, then the instructions, which become the system prompt. You call it by name with `@name`. An agent with a `schema` is a typed function: the same shape in `data` every time.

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
| `tools` | no | Text agents only: `standard`, `none`, `freehand` or `code`. |
| `schema` | no | Text and decision agents. A JSON Schema, written inline or as a path relative to the agent file. See [Structured output](/askx/structured-output/). |
| `budget` | no | `{tokens, usd}`. May lower the budget of a run, never raise it. |

- The file starts with a `---` line, the frontmatter ends at the next `---` line, and everything after is the body. An agent with no body uses the default system prompt.
- Any other key is an error. So is a `profile` that is not in `askx.yaml` or that does something else than the agent does (a text agent cannot name an image profile, and a decision agent cannot name a text profile).
- A file that does not parse, or breaks a rule above, fails every call that names it with exit 3. The message names the file and the key and never repeats the file's text.
- Where a setting can come from several places the order is: flag, then agent, then profile, then `askx.yaml`. A `--budget` flag typed at the top has the last word over an agent's `budget`. A call made by a model inside a run can only lower the limits of that run: a flag above them is exit 3 ([Budget and cost](/askx/budget/)).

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

## Global and project agents

| Where | Path | Seen by |
|---|---|---|
| Global | `$ASKX_HOME/agents/NAME.md` | every project on the machine |
| Project | `.askx/agents/NAME.md` in a repository | whoever has the repository |

askx finds project agents by walking up from the working directory (`--workdir`, else where you ran it). It reads each `.askx/agents` it meets and stops after the first directory that holds a `.git`, or after your home directory, so a directory above a repository cannot add agents to it.

A project agent wins over a global agent of the same name, and the nearest directory wins among project agents. `askx agent list` lists both and marks the one that lost with `active: false`; `askx agent show NAME` prints the winner and, in `shadows`, the paths it hides. A broken project agent never falls back to the global agent of the same name.

## What a project agent cannot do

A project agent is part of a repository you may have only just cloned, so it must not be able to redirect your keys or loosen a rule. It can name a profile from your `askx.yaml`, but it cannot define a provider, a key, a hook or a policy:

- A key outside the table above is exit 3. This is what a project agent with `provider:` and `key_env:` in its frontmatter gets (the text is from `askx agent list`, where it is the row's `error`):

  ```text
  line 3: unknown key "provider"; line 4: unknown key "key_env" (a project agent sets only does, description, profile, model, tools, schema and budget; it cannot define a provider, key, hook or policy)
  ```

- A `schema` path must stay below the directory of the agent file: no absolute path and no `..`, so a cloned repository cannot point an agent at a file elsewhere. A global agent may use any path.
- Its `budget` can only lower the budget of the run.
- The approval mode, the deny list and the audit log are not agent keys. They are set in `askx.yaml` (the approval mode also by `--approve`), no agent can change them, and every call of an agent is audited like any other.

`askx agent add` and `askx agent remove` write and delete only global agents, so a command a model can run does not plant files in a repository. A project agent is a file you commit yourself.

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
| `agent add NAME` | Writes `$ASKX_HOME/agents/NAME.md`. Flags: `--does` and `--description` (both required), `--profile`, `--model`, `--tools`, `--schema` (JSON or a file; the agent keeps its own copy), `--budget` (repeatable: tokens, or USD with a leading `$`) and `--body TEXT` (`-` reads the text from stdin). It checks the agent as a load would before it writes, and refuses a name that exists (exit 3). |
| `agent remove NAME` | Deletes a global agent. For a project agent it says so and exits 3: delete the file in the repository. |
| `agent export [--dir D]` | Writes a definition of each agent for other coding agents, below. |

## Use your agents from other tools

`askx agent export` writes one definition per agent, named `askx-NAME` (`_` becomes `-`), that tells the host to run `askx @NAME` through the shell and return its answer. It writes one for each host whose directory exists:

| Host | File |
|---|---|
| Claude Code | `~/.claude/agents/askx-NAME.md` |
| Codex | `~/.codex/agents/askx-NAME.toml` |
| OpenCode | `~/.config/opencode/agent/askx-NAME.md` |

- Without `--dir` it covers the global agents. A project agent is not copied into your own host directories.
- `--dir D` writes into `D` instead and covers every agent visible from the working directory, project agents included. The path picks the format: `codex` in it gives TOML, `opencode` gives the OpenCode format, anything else Claude Code. In a repository, `askx agent export --dir .claude/agents` puts the project's agents where Claude Code looks for them.
- An export also deletes the `askx-*` files an earlier export left for agents that are gone. A file with that prefix that does not contain the call it makes was not written by askx, and it stays.
- Two agents whose host names would be equal (`a_b` and `a-b`) are refused before anything is written, and so is an export while any agent file is broken (exit 3).

`askx install` and `askx uninstall` take no arguments. `install` writes the askx skill, `SKILL.md`, and then runs the export for the global agents; `uninstall` removes both.

| Host directory that must exist | The skill goes to |
|---|---|
| `~/.claude` | `~/.claude/skills/askx/SKILL.md` |
| `~/.codex` | `~/.codex/skills/askx/SKILL.md` |
| `~/.config/devin` | `~/.config/devin/skills/askx/SKILL.md` |
| `~/.agents` | `~/.agents/skills/askx/SKILL.md` |

The skill is what tells a model that `askx @NAME` exists; what it loads ends with the agents visible from the working directory.

## What was checked

The commands on this page were run on 2026-12-19 against a local mock server, not a live provider, with a throwaway home directory for the export and install steps. These Go tests passed the same day: `TestS16_4_Agent_AProjectAgentOverridesAGlobalOneAndListShowsTheWinner`, `TestS16_4_Agent_AnyKeyOutsideTheTableIsExit3AndNamesTheKey`, `TestS16_4_Agent_AProjectSchemaPathCannotLeaveItsDirectory`, `TestS16_0_Agent_ExportKeepsTheHostInSyncAndLeavesOtherFilesAlone` and `TestS16_0_Install_ExportsTheGlobalAgentsAndUninstallRemovesThem`.
