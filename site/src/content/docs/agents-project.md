---
title: Agents in a repository
description: Where askx finds agents, which one wins when two have the same name, and what an agent that comes with a repository cannot do.
---

An [agent](/askx/agents/) can live on your machine or in a repository, where everyone who has the repository can call it.

## Global and project agents

| Where | Path | Seen by |
|---|---|---|
| Global | `$ASKX_HOME/agents/NAME.md` | every project on the machine |
| Project | `.askx/agents/NAME.md` in a repository | whoever has the repository |

askx finds project agents by walking up from the working directory (`--workdir`, else where you ran it). It reads each `.askx/agents` it meets and stops after the first directory that holds a `.git`, or after your home directory, so a directory above a repository cannot add agents to it.

A project agent wins over a global agent of the same name, and the nearest directory wins among project agents. `askx agent list` lists both and marks the one that lost with `active: false`; `askx agent show NAME` prints the winner and, in `shadows`, the paths it hides. A broken project agent never falls back to the global agent of the same name.

## What a project agent cannot do

A project agent is part of a repository you may have only just cloned, so it must not be able to redirect your keys or loosen a rule. It can name a profile from your `askx.yaml`, but it cannot define a provider, a key, a hook or a policy:

- A key outside the [table of agent keys](/askx/agents/#the-file) is exit 3. This is what a project agent with `provider:` and `key_env:` in its frontmatter gets (the text is from `askx agent list`, where it is the row's `error`):

  ```text
  line 3: unknown key "provider"; line 4: unknown key "key_env" (a project agent sets only does, description, profile, model, tools, schema and budget; it cannot define a provider, key, hook or policy)
  ```

- A `schema` path must stay below the directory of the agent file: no absolute path and no `..`, so a cloned repository cannot point an agent at a file elsewhere. A global agent may use any path.
- Its `budget` can only lower the budget of the run.
- The approval mode, the deny list and the audit log are not agent keys. They are set in `askx.yaml` (the approval mode also by `--approve`), no agent can change them, and every call of an agent is audited like any other.

`askx agent add` and `askx agent remove` write and delete only global agents, so a command a model can run does not plant files in a repository. A project agent is a file you commit yourself.

## What was checked

These Go tests passed on 2026-12-19: `TestS16_4_Agent_AProjectAgentOverridesAGlobalOneAndListShowsTheWinner` and `TestS16_4_Agent_AProjectSchemaPathCannotLeaveItsDirectory`.
