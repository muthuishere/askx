---
title: Ask several models
description: A council - several models answer the same question, read each other, and one settles on a recommendation. As a flag, or as an agent you call from anywhere.
---

For a hard choice, one model's opinion is thin. Name several, and they answer the question side by side, read each other's answers, answer again, and one model settles it:

```bash
askx "Postgres or SQLite for a 20-user internal tool?" --ask claude,gemini,@critic --rounds 2
```

`--ask` takes 2 to 8 names. A plain name is a [profile](/askx/profiles/), and `@name` is one of your [agents](/askx/agents/).

## Ask your coding agent

With the Askx skill in Claude Code, Codex, OpenCode or Devin (`askx install`), you don't type the command. Say who and what:

- "Ask Claude and Grok to debate whether we need a queue here, and settle on one."
- "Get a second opinion on this design from two other models."
- "Have the reviewer and the security agent argue about this change."

It matches the names to your profiles and agents, passes the question with the facts and files, and reports the recommendation and where they disagreed.

## What happens

1. Every member gets the same question and files, at the same time.
2. With `--rounds 2` or `3`, each member then reads the others' answers and answers again. They know each other as A, B and C, not by brand.
3. The model of the call gets the question and the last answers, and settles it. That is `-p`, else the agent's profile, else your default.

You get one answer. With `--json`, `council` also holds what each member said.

A real run on 2026-12-25, with Claude Haiku, Antigravity and Grok as members and Claude to settle it, took 56 seconds. Haiku first said Postgres and changed to SQLite after reading the other two. `askx audit` shows every call:

```text
run 82054784e05020ce  7 calls  ~5,595 tokens  usd -
4dc118b86166ac98  @council (claude-cli)  text  ok(0)  55.8s  ~1,352 tokens  usd -
+- 6a193c44506e3f1d  claude-cli-haiku  text  ok(0)  3.4s  ~295 tokens  usd -
+- 35c47fb88d254ffa  grok-acp  text  ok(0)  16.1s  ~282 tokens  usd -
+- 7abeab0e9566400a  agy-cli  text  ok(0)  25.2s  ~355 tokens  usd -
+- 311fe2ff50b26bff  claude-cli-haiku  text  ok(0)  4.8s  ~1,223 tokens  usd -
+- 9464054f6555e10a  grok-acp  text  ok(0)  19.9s  ~1,046 tokens  usd -
\- f9ba406af6d9cd0b  agy-cli  text  ok(0)  25.4s  ~1,042 tokens  usd -
```

## Make it an agent

```bash
askx agent add council                              # picks up to three of your profiles, and says which
askx agent add council --ask claude,gemini,@critic  # or name them
```

It is an ordinary agent file with two more keys, so you can change who answers and how it is settled:

```markdown
---
does: text
description: Ask several models a hard question, let them answer each other, and settle on one recommendation
tools: none
ask: [claude, gemini, "@critic"]
rounds: 2
---
You settle a question that several models have answered. Start with one clear recommendation.
```

Now it works wherever an agent does:

- in a shell: `askx @council "..."`
- in Claude Code, Codex and OpenCode, after `askx install`
- over [HTTP and MCP](/askx/serve/), as the tool `askx_council`
- inside another council: `--ask claude,@council`

Any agent can have members. Give a reviewer `ask: [claude, gemini]` and two models review before one report is written. With a `schema`, the settled answer has that shape.

## Cost and limits

- **It is many calls.** Three members and two rounds are 7: six answers and the one that settles it. All of them count in [the budget](/askx/budget/) of the run. Members of a round run at the same time, so a round can pass a limit before the next one is stopped.
- **Members have no tools**, because they work side by side in one directory. An agent whose file sets `tools` keeps them. An agent CLI may still use tools of its own ([Limitations](/askx/limitations/#safety)).
- **A member that fails is left out**, and stderr says so. With fewer than two answers the call fails: exit 1, or 4 at a limit.
- **Agreement is not proof.** Models learn from much the same text and can be wrong together. When it matters, check the reasons.
- There is no `--session`: each council is one question.

In Go: `c.Ask(ctx, "...", askx.Council(2, "claude", "@critic"))`.
