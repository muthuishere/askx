---
title: Agents in other tools
description: askx init and askx agent add put your Askx agents and the Askx skill into Claude Code, Codex, OpenCode and Devin.
---

Other coding agents can call your Askx [agents](/askx/agents/). Askx writes them a definition that runs `askx @NAME`, and a skill that says when to.

## Export the agents

`askx init` does this for you. By itself, `askx agent export` writes one definition per agent, named `askx-NAME` (`_` becomes `-`), that tells the host to run `askx @NAME` through the shell and return its answer. It writes one for each host whose directory exists:

| Host | File |
|---|---|
| Claude Code | `~/.claude/agents/askx-NAME.md` |
| Codex | `~/.codex/agents/askx-NAME.toml` |
| OpenCode | `~/.config/opencode/agent/askx-NAME.md` |

- Without `--dir` it covers the global agents. A project agent is not copied into your own host directories.
- `--dir D` writes into `D` instead and covers every agent visible from the working directory, project agents included. The path picks the format: `codex` in it gives TOML, `opencode` gives the OpenCode format, anything else Claude Code. In a repository, `askx agent export --dir .claude/agents` puts the project's agents where Claude Code looks for them.
- An export also deletes the `askx-*` files an earlier export left for agents that are gone. A file with that prefix that does not contain the call it makes was not written by Askx, and it stays.
- Two agents whose host names would be equal (`a_b` and `a-b`) are refused before anything is written, and so is an export while any agent file is broken (exit 3).

## The skill

`askx init` adds the skill and your global agents to the coding tools it finds, unless `ASKX_NO_HOSTS=1` is set. The install scripts and the first run of the npm package do it too. After that, `askx agent add` and `askx agent remove` keep those tools up to date. Run `askx init` again after you install a new coding tool. The skill tells the host how to call an agent, create one, and add, list and edit profiles.

`askx init --hosts` does only this step, with no test calls. `askx uninstall` removes the skill and the agents again.

| Host directory that must exist | The skill goes to |
|---|---|
| `~/.claude` | `~/.claude/skills/askx/SKILL.md` |
| `~/.codex` | `~/.codex/skills/askx/SKILL.md` |
| `~/.config/opencode` | `~/.config/opencode/skills/askx/SKILL.md` |
| `~/.config/devin` | `~/.config/devin/skills/askx/SKILL.md` |
| `~/.agents` | `~/.agents/skills/askx/SKILL.md` |

The skill is what tells a model that `askx @NAME` exists; what it loads ends with the agents visible from the working directory.

## What was checked

The export and the skill step were run on 2026-12-19 with a throwaway home directory. These Go tests passed the same day: `TestS16_0_Agent_ExportKeepsTheHostInSyncAndLeavesOtherFilesAlone` and `TestS16_0_Install_ExportsTheGlobalAgentsAndUninstallRemovesThem`.
