---
title: Composition
description: A model calls another model or an agent through the shell with Askx; the variables a call is given, the budget and depth it shares, what a child can only tighten, and the Askx skill.
---

A run with tools has a shell, and Askx is a command, so a model can call another model or an agent the way you do: `askx @reviewer "check this diff"` in its `bash` is the same call as in your terminal. What the call is told through the environment makes it part of the run it came from, with one budget, one depth limit and a policy it can only tighten.

```bash
askx "have the reviewer check this diff"
# the model's bash runs:  askx @reviewer "check this diff"
askx audit
```

```text
run 83cb31645ade41e5  2 calls  565 tokens  $0.0022
877f82fa6aad72c3  local  text  ok(0)  12ms  499 tokens  $0.0020 (profile)
|  tool bash  allow  askx @reviewer "check this diff"
\- d59265a20dbd3b9e  @reviewer (local)  text  ok(0)  1ms  66 tokens  $0.0003 (profile)
```

(An example from a scripted model.) The child is a call of its own with its own record, and the line above the tree is the sum. The [audit](/askx/audit/) page says how to read it.

## What a call is told

Askx sets these for every tool it runs and every process it starts, and a child Askx reads them:

| Variable | Meaning |
|---|---|
| `ASKX_RUN_ID` | the ID of the top run; it names the ledger |
| `ASKX_PARENT_ID` | the ID of the call that started this one |
| `ASKX_DEPTH` | 0 at the top; a child refuses to start at `depth` or above (exit 4) |
| `ASKX_APPROVE` | the parent's effective approval mode; a child may only tighten it |
| `ASKX_HOME` | passed through |
| `ASKX_CALL_FILE` | set by `askx serve`, for a warm process only: the file that holds the variables above for the call it is serving |

A run at the top has none of them and is at depth 0. A call sets, for what it starts, `ASKX_RUN_ID` to its run, `ASKX_PARENT_ID` to its own call ID, `ASKX_DEPTH` to its own depth plus one, `ASKX_APPROVE` to the mode it runs in and `ASKX_HOME` to its home. This is what a model's shell printed with `env | grep ASKX_`, with example values:

```text
ASKX_APPROVE=deny
ASKX_DEPTH=1
ASKX_HOME=/home/you/.config/askx
ASKX_PARENT_ID=000c4a67272723ea
ASKX_RUN_ID=a4fe5ab6209532fd
```

- The variables belong to the call: on Unix the shell that runs a tool's commands is started with them, so nothing else in the process has them. `ops.bash` in `code` mode gets them too, and so do the adapters of `cli` and `acp` profiles and the stdio servers of an MCP config.
- A value that makes no sense is exit 3 naming the variable, never a run at the top: a run or call ID is letters, digits, `-` and `_`, at most 64 long; a depth is a whole number of at least 0; a mode is `deny`, `ask` or `bypass`. A call that names a run with no ledger starts one with its own limits.
- On Windows there is no `env` utility, so a call holds the variables in the process environment until it ends, and calls of one process that need them run one at a time. Askx builds for Windows; nothing here was checked there.

## One budget

The first call of a run writes the limits, 1,000,000 tokens and no USD limit by default, as the first line of `$ASKX_HOME/runs/RUN_ID.ledger`. Every call below appends a line for each turn it spends, and checks the total of all lines before each turn, so the whole tree stops at the limit. [Budget and cost](/askx/budget/) has the file and the exit code.

A child can be given a smaller share and never a larger one. A model may write `askx --budget 20k @reviewer "check this diff"` in its shell, and an agent file may carry a `budget`:

```markdown
---
does: text
description: Review a diff for bugs
tools: none
budget: {tokens: 50k}
---
You review diffs. Report only real defects.
```

A share counts what the child and the calls it starts spend, not the whole run, so an agent with a budget of 50k still works when its parent has already spent 600k. The limits of the run hold the total.

When `ASKX_RUN_ID` is set, `--budget` can only lower. A flag above the limit of the run, or `none` where the run has one, is exit 3 whatever room is left:

```text
$ askx --budget 5m "hi"      # from a model's shell, in a run limited to 1m tokens
askx: --budget 5m would raise the budget of the run this call belongs to, which is 1m tokens: a child may only lower it
$ echo $?
3
```

The `budget` in `askx.yaml` is the budget of a run at the top, so it is not applied again in a child.

## Policy: tighten only

`ASKX_APPROVE` carries the mode of the run. A child's own `--approve` may be that mode or stricter (`deny`, `ask`, `bypass`, tightest first). A looser one is exit 3:

```text
askx: --approve bypass would loosen the run this call belongs to, which runs with approve deny: a child may only tighten
```

A setting that comes from a file is not a request, and the tighter of the two wins without a word: the config's `approve` never loosens a child, and a child whose file says `deny` under a run in `bypass` runs in `deny` unless its own command says `--approve bypass`. The deny list, the working directory and the hold on paid generation apply in each call as at the top: a model's shell reaches a paid generation as much as its tool does ([Policy and approval](/askx/policy/), [Images and video](/askx/media/)). An approval is for a person, so `askx session approve` from inside a run is exit 6.

## Depth

`depth` in `askx.yaml` (default 3) says how deep calls may nest. The top is depth 0 and what it starts is depth 1. A call refuses to start when its depth is `depth` or more, so with the default the top may start a child and the child may start one, and a call at depth 3 is refused with exit 4:

```text
askx: depth limit reached: this call is nested 3 deep and the limit is 3 (askx.yaml depth); do the work in the call above instead of starting another askx
```

Each process applies its own `depth`; the limit is not handed down. `depth: 0` refuses every child and still runs the top.

## The skill

Every run with tools is given the `askx` skill (under `freehand`, as a line that says to run `askx help composition` and `askx agent list`): one line in the system prompt, and when the model needs it the text of how to call an agent, what the exit codes mean and the rules for a call made inside a run. What it loads ends with the agents visible from the workdir, one line each from the agent's `description`, at most 30, and then it says to run `askx agent list`. A project agent's description reaches the model, as any file of the repository it can read does. `--tools none` has no shell and no skill, so it cannot compose. See [Tools and MCP](/askx/tools/).

`askx install` writes the same skill into Claude Code and Codex, and each global agent as an `askx-NAME` definition into Claude Code, Codex and OpenCode, wherever that host's directory exists; `askx uninstall` removes them. From a host that is not Askx each `askx` call has no run to join: it is a call at the top, with the budget and mode of your config. `askx serve` also lists every agent as an MCP tool ([Serve](/askx/serve/)).

## What this does not hold

`bash` is not a sandbox. The variables hold for calls made as written. A model that runs `env -i askx ...`, or `unset ASKX_RUN_ID` in its own shell, starts a run at the top with a budget of its own: the deny list does not try to catch it, and the keys it would need are in its environment already. For work that must not be able to do that, use `--tools none` or a container.

Checked on 2026-12-19 with the binary built from this repository against a scripted model endpoint: the audit tree and ledger above, the variables in a model's shell and in `code` mode, a stdio MCP server's environment, the refusals quoted here, and `env -i` starting a separate run. Tests: `TestS7_Composition_*`, `TestS7_Skill_*`.
