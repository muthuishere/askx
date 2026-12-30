---
title: Tools and MCP
description: The --tools modes and what each gives the model, the profile's MCP servers and skills, and the Askx skill.
---

`--tools` sets what the model can use while it works on a call. The tools are Askx's own: Askx runs them, so the [policy](/askx/policy/), the [budget](/askx/budget/) and the [audit record](/askx/audit/) cover each call, whichever provider answers.

## The modes

```bash
askx "list the TODO comments under src"                  # standard, the default
askx --tools none "translate to French: good morning"    # a plain completion
askx --tools freehand "find the largest file under src and say how big it is"
askx --tools code "count the lines in every .go file"
```

| `--tools` | The model gets |
|---|---|
| `standard` (default) | `bash`, `read`, `write`, `edit`, `grep`, `glob`, `webfetch`, `apply_patch`, `todowrite`, the `skill` tool, and the profile's MCP tools and skills |
| `none` | nothing: a plain completion, with no tools and no skill |
| `freehand` | FreeHand as designed: two tools, `bash` and `history`, and FreeHand's prompt ("You have one tool, bash"). With `history` the model replaces the output of earlier tool calls by short stubs when it no longer needs them. No other builtin, no MCP tools, no skill tool and no media tools: the model does everything through `bash` |
| `code` | two tools, `REPL` and `Poll`: the model writes JavaScript, and each tool is a function `ops.NAME(args)` inside it (`ops.bash`, `ops.read`, ...); `Poll` collects scripts started with `detach` |

- The model calls a tool only when the task needs it.
- `code` runs the script with `node` or `bun`. One of them has to be on `PATH`; without one the call is exit 3.
- Relative paths, and the working directory of `bash`, are the workdir: where Askx runs, or `--workdir DIR`.
- An image, video or decision call has no tools. It accepts `--tools` and ignores it.
- A `standard` or `code` call may also be offered `generate_image` and `generate_video`: see [Images and video](/askx/media/). A `freehand` call is not, and a profile's `mcp` and `skills` are not loaded under it.
- ToolNexus's `question` builtin is not offered: a headless call has nobody to answer it, and Askx answers only the approval requests it raises itself.

`own` is the exception to all of this: see [A CLI with its own tools](#a-cli-with-its-own-tools). Every other mode goes through the same policy. In `code` mode each `ops.NAME` call is checked as a call of its own, the deny list included. A call made inside a script cannot be paused, so under `--approve ask` it is denied rather than asked about ([Policy and approval](/askx/policy/)).

## Where the mode is set

| Where | How |
|---|---|
| one call | `--tools MODE` |
| an agent | `tools: MODE` in the agent file (text agents only) |
| a profile | `tools: MODE`, or `askx profile add ... --tools MODE` (text profiles only) |
| everything | `tools: MODE` in `askx.yaml`, or `askx config set tools MODE` |

The nearest wins: **flag, then agent, then profile, then `askx.yaml`**. Any other value is refused: exit 2 for the flag, exit 3 in a file.

```bash
askx agent add reviewer --does text --description "Review a diff for bugs" --tools none \
  --body "You review diffs. Report only real defects."
askx @reviewer "check this diff" -f change.patch                  # runs with no tools
askx --tools standard @reviewer "check this diff" -f change.patch # the flag wins over the agent
```

## A CLI with its own tools

Some command-line agents are worth calling for a tool of their own, such as web search. `tools: own` lets the program of a `provider: cli` profile use it:

```yaml
profiles:
  codex-search:
    does: text
    provider: cli
    tools: own
    command: codex
    args: [exec, --skip-git-repo-check, --ephemeral, -s, read-only, -c, 'web_search="live"', "-"]
    timeout: 9m
```

- The program gets the instructions, the conversation and your request in plain words. What it prints is the answer.
- It runs once. Askx does not ask again when a reply does not fit a `--schema`, because that would do the whole task again.
- **Askx cannot refuse what the program does.** Approval, the deny list and the guard do not reach it. Limit it with its own flags, like `-s read-only` above. The [audit record](/askx/audit/) says `bypass (own tools)`.
- It is for one profile or agent: `tools: own` for every call in `askx.yaml`, or on another provider, is exit 3.

## MCP servers and skills

A text profile keeps its MCP servers and skills. They are fields of the profile in `askx.yaml`, not of an agent file, so a repository's agents cannot add a server to the machine.

```yaml
profiles:
  claude:
    does: text
    provider: anthropic
    model: MODEL_ID
    key_env: ANTHROPIC_API_KEY
    mcp: /home/you/mcp.json      # path to an MCP config file
    skills: [/home/you/skills]   # folders of skills
```

Write the full path in `askx.yaml`: Askx does not expand `~` there, and a file that is not found is exit 3 for `mcp`. On the command line the shell expands it, so `askx profile add claude ... --mcp ~/mcp.json --skills ~/skills` stores the full path.

**MCP.** `mcp` is the path to a file in the usual format:

```json
{"mcpServers": {"demo": {"command": "node", "args": ["/home/you/mcp-demo.mjs"], "env": {"DEMO_TOKEN": "${DEMO_TOKEN}"}}}}
```

- Each tool of a server reaches the model as `SERVER_TOOL`: the tool `word_count` of the server `demo` is `demo_word_count`, and it is listed under that name in `tool_calls`.
- `${VAR}` in `command`, `args`, `env`, `url`, `cwd` and the values of `headers` is filled from Askx's environment, so the file can hold names and no secret. A variable that is not set becomes an empty string.
- A server on the network takes `url` and `headers`: `{"mcpServers": {"web": {"url": "https://example.com/mcp", "headers": {"Authorization": "Bearer ${WEB_TOKEN}"}}}}`.
- A server that does not start or does not answer is left out: the call goes on without its tools, and stderr says why. A file that is not valid is exit 3, and `askx doctor` reports it.
- A server that Askx starts as a process is given the variables of the run (`ASKX_RUN_ID` and the rest, see [Composition](/askx/composition/)), so a server that starts Askx belongs to the run.

**Skills.** Each entry of `skills` is a folder holding skills, one folder to a skill, each with a `SKILL.md` whose frontmatter gives a `name` and a `description`. The system prompt lists every skill by name and description; the model loads the text of one with the `skill` tool when a task matches.

Both need tools: `--tools none` gives the model neither. They are for text profiles only.

## The Askx skill

Every run that has tools is given one more skill, `askx`. It costs one line in the system prompt until the model needs it. Under `freehand` there is no skill tool, so the line itself tells the model to run `askx help composition` and `askx agent list` with `bash`. When the model loads it, it reads how to call another model or an agent through the shell, `askx @reviewer "check this diff"`, what the exit codes mean, and the rules for a call made inside a run. What it loads ends with the agents visible from the workdir, one line each from the agent's `description`; past 30 agents it says to run `askx agent list`.

`--tools none` has no shell and no skill, so it cannot call anything else. The same skill is what `askx init` writes into Claude Code and Codex. How a call from the shell joins the run it came from is on [Composition](/askx/composition/).

## Agent programs as providers

A `cli` or `acp` provider is an agent program. Askx still offers it the tools above and runs them, but the program may also use tools of its own that Askx does not see: an ACP session starts in bypass, and for a CLI that runs its own tool turns Askx sees only the prompt and the final answer. See [Policy and approval](/askx/policy/) and [Budget and cost](/askx/budget/). `--tools freehand` is the harness described above; `freehand-acp` and `freehand-cli` are providers that run the FreeHand program itself.

Checked on 2026-12-19 against scripted local endpoints and a local stand-in MCP server, with no hosted provider: the tool list each mode sends, the precedence above, and the MCP tool names. Tests: `TestS6_Tools_*`, `TestS7_Skill_*`.
