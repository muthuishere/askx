---
title: Askx and similar tools
description: Askx next to Sub-Agents Skills, Summon, acpx, PAL MCP, Coder and T3 Code, which also let one coding agent call other agents and models. What each does better, and when to choose it.
tableOfContents: false
---

Askx is not the only way to let your coding agent call other agents and models. These six projects also do that, in different ways. This page says what each is best at, from its own documentation, read on 2026-12-25. Nothing here was timed or scored.

For Claude Code, Codex, OpenCode, Pi, llm and AIChat, see [Askx and other agents](/askx/compare-agents/).

## Which one to choose

| You want | Choose |
|---|---|
| To write an agent once and run it on whichever coding CLI you like | Sub-Agents Skills, or Askx |
| Several models to answer, debate and settle on one recommendation | Askx, Summon, or PAL MCP |
| Long sessions with almost any coding agent, with one command for all | acpx |
| Ready-made review, debugging and planning agents, over MCP | Askx for one call each, PAL MCP for guided steps |
| Agents that live in Slack, GitHub and Linear, and tasks you can watch and steer | Coder |
| An app on your desktop and phone to run, watch and approve all your coding agents | T3 Code |
| Agents that also make images and video or answer yes or no, with one token or dollar limit on all of it | Askx |

## Side by side

| | Askx | Sub-Agents Skills | Summon | acpx | PAL MCP | Coder | T3 Code |
|---|---|---|---|---|---|---|---|
| Your agent reaches it by | skill, subagents, shell, MCP, HTTP | skill | skill, shell | skill, shell | MCP | skill, MCP, shell | MCP, shell; a delegate tool inside the app |
| Needs | one binary | Python | Python | Node.js | Python | npm package | its app or server, and one coding agent |
| Your own agents | markdown files | markdown files | markdown files | a launch command for an agent | role prompts for a CLI | a folder with instructions and settings | the ones your coding agent has (Copilot, Kiro) |
| Runs on coding CLIs | 8 built in, and any you name | 10 | 9 | about 30, and any you name | 3, and your own | Claude Code and Codex | 10, and any that speaks ACP |
| Calls a model API or local model directly | yes | through a coding CLI | yes | through a coding agent | yes | yes, OpenAI-compatible | through a coding agent; no local models |
| Makes images and video | yes | not described | not described | not described | not described | not described | images, through Codex or Copilot |
| Yes, no or unsure as an exit code | yes | not described | not described | a choice inside a flow | not described | not described | not described |
| Answer checked against a schema | yes | not described | yes | not described | not described | yes | in a workflow |
| Token or dollar limit | on every run, with the calls it makes | not described | on a mission; planned for single runs | not described | not described | not described | not described; it shows your usage |
| Permissions | deny, ask or bypass, for the run and its calls | read-only, safe edits or everything, passed to the CLI | the same three, passed to the CLI; refused where a CLI cannot do it | approve all, reads only or deny, and rules per tool | its CLI presets skip approval prompts | automatic or read-only, with approvals you can answer | four modes, from supervised to full access; a delegated task cannot go above its parent |
| Several models on one question | built in, as a flag or an agent | your agent does it | built in | built in, one after another | built in | in a flow | your agent delegates, or a workflow does |
| Separate git worktrees | no | not described | yes | you make them; a flow can use them | not described | each cloud task has its own workspace | yes |
| Watch or steer while it runs | no | not described | yes, for missions | yes | no: it returns the final result | yes | yes, also from a phone |

"Not described" means that we did not find it in the project's documentation. It may still be possible.

## Each one, and what it does better

### Sub-Agents Skills

The closest to Askx in idea: an agent is a markdown file, and one line in it picks the tool that runs it. It supports more coding CLIs than Askx, including Cursor, and runs GLM and Kimi models through Claude Code. It installs as a plugin in Claude Code and Codex.

**Choose it** when all your agents work on code through a CLI you already pay for. **Choose Askx** when an agent should call a model directly, make media, return checked data or stay under a limit.

### Summon

The widest set of ways to combine models. It has a council that answers, ranks and concludes, batches that can resume, missions with a coordinator, and a separate git worktree for each editing agent. It checks answers against a schema too.

**Choose it** when you want models to compete or debate. **Choose Askx** for a smaller tool where every single run has a limit.

### acpx

One command for about 30 coding agents over the Agent Client Protocol. Sessions last between calls, prompts queue, and it shows tool calls and changes as they happen. Its flows are written in TypeScript.

**Choose it** to drive full coding agents over a long piece of work. **Choose Askx** when you want named agents with their own instructions, or a model without a coding agent around it.

### PAL MCP

Formerly Zen MCP. It gives your agent ready-made tools for review, debugging, planning and consensus, and carries one conversation across several models.

**Choose it** for those built-in working methods. **Choose Askx** when you want to write your own agents, or when you want risky steps refused by default.

### Coder

By Wular. Hosted or self-hosted agents that answer in Slack, GitHub and Linear, and a local tool that takes tasks from Claude Code or Codex. You can watch, steer and stop each task.

**Choose it** for agents a whole team talks to. **Choose Askx** when you want something local with no server or account.

### T3 Code

An app for the coding agents you already have, on desktop, web and phone. You watch each thread, approve steps from your phone, review the diff and open the pull request. Inside it, one agent can hand a task to another on a different model, in its own worktree. Outside agents and scripts can start threads over MCP or with `t3 thread`. Workflows, still an experimental feature, chain agents with schedules and approvals.

**Choose it** when you want to sit with your coding agents and steer them. **Choose Askx** when you want no app at all: one command that a script or your agent calls, with your own agent files, a token or dollar limit, and models without a coding agent around them, local ones included.

They can work together: Askx is an ordinary command, so an agent that T3 Code runs can call it from its shell.

## What the others have and Askx does not

- Review, debugging and planning that lead your agent through several steps (PAL MCP). Askx's ready-made agents answer in one call.
- Separate git worktrees for agents that edit at the same time.
- A live view, and a way to steer an agent while it works.
- Agents that wait in Slack or GitHub.
- A desktop and phone app, with diffs and pull requests in it.
- Cursor and Kimi as ready-made CLIs to run on.

[All limitations](/askx/limitations/)

## Also worth knowing

[Oracle](https://github.com/steipete/oracle) sends a prompt and chosen files to a stronger model for a second opinion, through an API or your signed-in browser. It can also make images through ChatGPT. Choose it when a second opinion is all you need.

## Sources

Each project's README and documentation, read on 2026-12-25: [Sub-Agents Skills](https://github.com/shinpr/sub-agents-skills), [Summon](https://github.com/Nafjan/summon), [acpx](https://github.com/openclaw/acpx), [PAL MCP](https://github.com/BeehiveInnovations/pal-mcp-server) and its [clink tool](https://github.com/BeehiveInnovations/pal-mcp-server/blob/main/docs/tools/clink.md), [Coder](https://github.com/muzam1l/coder), [T3 Code](https://github.com/pingdotgg/t3code) and its pages on [delegation](https://github.com/pingdotgg/t3code/blob/main/docs/user/subagents.md), [outside agents](https://github.com/pingdotgg/t3code/blob/main/docs/user/outside-agents.md) and [workflows](https://github.com/pingdotgg/t3code/blob/main/docs/user/workflows.md), [Oracle](https://github.com/steipete/oracle).

These projects change quickly. If a row is out of date, [open an issue](https://github.com/muthuishere/askx/issues).
