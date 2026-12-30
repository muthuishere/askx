---
title: Askx and other agents
description: Askx next to the subagents built into Claude Code, Codex and OpenCode, and next to Pi, llm and AIChat. What each does, from its own documentation, and when to choose the other one.
---

Askx gives the coding agent you already use other agents to call, each on the model you choose. For tools that do the same job as Askx, see [Askx and similar tools](/askx/compare/). This page is about the agents and command-line tools you may already use. It compares what they do, from their own documentation, read on 2026-12-25. It is not a benchmark: nothing here was timed or scored. "Not described" means that the pages listed at the end do not mention it, not that it is impossible.

## Next to the subagents your tool already has

Claude Code, Codex and OpenCode have subagents of their own. If those do what you need, use them: there is nothing to install.

| | Askx | Claude Code | Codex | OpenCode |
|---|---|---|---|---|
| An agent is | a markdown file | a markdown file | a TOML file | a markdown file, or an entry in its config |
| Its model | any Askx profile: Anthropic, OpenAI-compatible and local servers, Devin, or another agent's CLI | a Claude model, or one behind a gateway you set up | its own model and effort, on the provider of the main session | any provider and model you have set up in OpenCode |
| Called from | Claude Code, Codex, OpenCode, a shell, CI, HTTP, MCP and Go: one definition for all | Claude Code | Codex | OpenCode |
| Makes images and video | yes, with an image or video profile | not described | not described | not described |
| Yes, no or unsure as an exit code | yes, about text, images, audio, video and PDFs | not described | not described | not described |
| Answer in a fixed shape | yes, checked against a schema | not described | not described | not described |
| Limit | tokens or dollars, for the agent and everything it starts | a number of turns per agent | a number of agents at once | a number of steps per agent |
| Permissions | Askx's own: one approval mode and deny list for the run, which a nested call can only tighten | the session's rules; an agent may have its own mode | the session's; an agent cannot change them | each agent has its own rules |
| Shared with a team | a file in the repository, which cannot bring a key, provider or policy | a file in the repository | a file in the repository | a file in the repository |
| Shows its work while it runs | no: the answer comes back when it is done (`--stream` in a shell) | yes, in the task list and transcript | yes, as an agent thread | runs in a session of its own |

**Choose the built-in ones** when the work is reading or editing code in one tool, and its models are the ones you want. They are part of the tool: you can watch them, and Claude Code can give one its own copy of the repository.

**Choose Askx** when you want a model your tool does not offer, something it cannot make or listen to, the same agents in more than one tool, or a limit in tokens or dollars.

They work together. An Askx agent appears in your tool as one of its own subagents ([Agents in other tools](/askx/agents-export/)).

## Next to other command-line tools

| | Askx | Pi | llm | AIChat |
|---|---|---|---|---|
| Made for | being called: by an agent, a script or a program | working in a terminal with a coding agent | asking models from the command line and Python | chatting, and running commands, from the command line |
| Interactive chat | in the browser, off by default | yes, a full terminal interface | yes, `llm chat` | yes, a REPL |
| Named agents | markdown files | left out on purpose; packages add them | a saved prompt with its model, schema and tools | instructions, tools and documents together |
| Can use another agent's CLI as the model | yes: Claude, Codex, Gemini, Copilot, Devin, OpenCode | not described | not described | not described |
| Input besides text | images and PDFs; decisions also take audio and video | images | images, audio and video, when the model takes them | images and other files |
| Answer in a fixed shape | yes, with repair retries | not described | yes | not described |
| Tools | file tools, a shell, MCP, skills | file tools, a shell, MCP, extensions, skills | Python functions and plugins | scripts you write, MCP |
| Asks before a risky step | refuses by default, or asks | does not ask before every tool call; it recommends a sandbox | asks before each tool call with `--tools-approve` | not described |
| Limit in tokens or dollars | yes | not described; it shows usage and cost | not described; it can cap the number of chained tool calls | not described |
| Record of what happened | one audit line per call, without prompts unless you ask | a session file | prompts and answers in SQLite | saved messages and sessions |
| Search over your documents | no | not described | embeddings | yes |
| Use from code | Go, HTTP, MCP | TypeScript, RPC | Python | HTTP |

**Choose Pi** for a small coding agent to sit in front of, with branching sessions and extensions. **Choose llm** for exploring models by hand, for Python, and for its plugins and searchable history. **Choose AIChat** for a terminal chat with search over your own documents.

## What Askx does not do

- There is no chat in the terminal. A [chat page](/askx/serve/#chat-page) for the browser is new and off by default.
- An agent sees only what it is given: the prompt, and the files named with `-f`. It does not see the conversation of the tool that called it.
- It is not a sandbox. The policy stops accidents; untrusted work needs a container.
- When an Askx agent runs on another agent's CLI, that CLI's own steps are not seen, and its tokens are an estimate.

[All limitations](/askx/limitations/)

## Sources

Read on 2026-12-25:

- Claude Code: [subagents](https://code.claude.com/docs/en/sub-agents)
- Codex: [subagents](https://developers.openai.com/codex/subagents)
- OpenCode: [agents](https://opencode.ai/docs/agents/)
- Pi: [README](https://github.com/badlogic/pi-mono/blob/main/packages/coding-agent/README.md), [command line](https://github.com/badlogic/pi-mono/blob/main/packages/coding-agent/docs/cli.md), [usage](https://github.com/badlogic/pi-mono/blob/main/packages/coding-agent/docs/usage.md)
- llm: [README](https://github.com/simonw/llm), [schemas](https://llm.datasette.io/en/stable/schemas.html), [tools](https://llm.datasette.io/en/stable/tools.html), [logging](https://llm.datasette.io/en/stable/logging.html), [attachments](https://llm.datasette.io/en/stable/usage.html), [command reference](https://llm.datasette.io/en/stable/help.html)
- AIChat: [README](https://github.com/sigoden/aichat), [example config](https://github.com/sigoden/aichat/blob/main/config.example.yaml)

These products change quickly. If a row is out of date, [open an issue](https://github.com/muthuishere/askx/issues).
