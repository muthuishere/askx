---
title: Ask several models
description: A council - several models answer the same question, take turns replying to each other, and one settles on a recommendation. As a flag, or as an agent you call from anywhere.
---

For a hard choice, one model's opinion is thin. Name two or more. Each answers, then they take turns replying to each other, and one model settles it:

```bash
askx "Postgres or SQLite for a 20-user internal tool?" --ask claude-cli,codex-cli --rounds 2
```

`--ask` takes 2 to 8 names. A plain name is a [profile](/askx/profiles/), and `@name` is one of your [agents](/askx/agents/).

## Ask your coding agent

With the Askx skill in Claude Code, Codex, OpenCode or Devin (`askx init` adds it), you don't type the command. Say who and what:

- "Ask Claude and Codex to debate whether we need a queue here, and settle on one."
- "Get a second opinion on this design from two other models."
- "Have the reviewer and the security agent argue about this change."

It matches the names to your profiles and agents, passes the question with the facts and files, and reports the recommendation and the debate, turn by turn.

## What happens

1. Every member answers the same question, with the same files, at the same time. Nobody has heard anybody yet, so each view is its own.
2. With `--rounds 2` or `3` they take turns. Each reads the latest the others have said, replies to their strongest points and gives its answer again, kept or changed.
3. The model of the call gets the question and the last answers, and settles it. That is `-p`, else the agent's profile, else your default.

Members know each other as A, B and C, not by brand. You get one answer. With `--json`, `council` also holds every turn of each member.

Here is a real debate of 2026-12-25 between Claude and Codex, about exports that time out: a jobs table in Postgres, Redis with a queue, or a longer timeout.

- **Claude:** the jobs table. A longer timeout is a stopgap; slower exports would bring the problem back.
- **Codex:** the jobs table too, but find out what enforces the 30 seconds first.
- **Claude, in reply:** accepted that, and added that a worker does not help if the limit is in the database.
- **Codex, in reply:** kept its choice and narrowed its claim: a worker removes only the HTTP deadline.
- **Settled:** the jobs table, after finding where the limit is.

It took 67 seconds, and `askx audit` shows every call:

```text
run e74524a7f069c376  5 calls  ~10,007 tokens  usd -
8f2935ef922d6bb5  claude-cli  text  ok(0)  66.6s  ~2,892 tokens  usd -
+- c6b87dc67fa841fc  claude-cli  text  ok(0)  13.3s  ~1,174 tokens  usd -
+- 4f098d54a2f9a92c  codex-cli  text  ok(0)  18.0s  ~771 tokens  usd -
+- df140fbf8c6b97be  claude-cli  text  ok(0)  12.4s  ~2,687 tokens  usd -
\- 791df25b61ffb90e  codex-cli  text  ok(0)  23.5s  ~2,483 tokens  usd -
```

## Is it worth the calls?

On 2026-12-25 we gave four agents two drafts of our own blog post and asked which to publish and what to change: a reader (on Codex), an editor (Claude), a sceptic (Grok) and the maker (Devin), two rounds, settled by a fifth model. It took 9 calls, 152 seconds and about 39,500 tokens. Then we gave one model the same question: 1 call, about 3,000 tokens.

- **The main answer was the same.** Both picked the same draft and wanted changes in the same three places.
- **The debate caught bad advice.** The reader proposed a new example command. Three others replied that it had never been run, and the settled answer left it out.
- **Minds changed for a reason.** The maker wanted to cut two lines of real output, read the objections and wrote: "I change my mind: keep both lines."

That is one question, not a benchmark. Our reading: use a debate where a wrong suggestion is costly, or to see what is still in dispute. For the rest, one call is enough.

## Ask a better question

- **Give each member a role.** Four agents with four jobs raised four different objections. The same model under two names mostly agrees with itself.
- **Ask for it:** "say so when you change your mind", "say what is still in dispute".
- **Set a word limit for each turn**, and another for the final answer, which the first does not bind.
- **Do not call your options A and B.** Members are A, B and C to each other, so "B is right" gets mixed up. Use names or numbers.

## Make it an agent

```bash
askx agent add council                              # picks up to three of your profiles, and says which
askx agent add council --ask claude-cli,codex-cli   # or name them
```

It is an ordinary agent file with two more keys, so you can change who answers and how it is settled:

```markdown
---
does: text
description: Ask several models a hard question, let them answer each other, and settle on one recommendation
tools: none
ask: [claude-cli, codex-cli]
rounds: 2
---
You settle a question that several models have answered. Start with one clear recommendation.
```

Now it works wherever an agent does:

- in a shell: `askx @council "..."`
- in Claude Code, Codex and OpenCode, once `askx init` has set them up
- over [HTTP and MCP](/askx/serve/), as the tool `askx_council`
- inside another council: `--ask codex-cli,@council`

Any agent can have members. Give a reviewer `ask: [claude-cli, codex-cli]` and two models review before one report is written. With a `schema`, the settled answer has that shape.

## Cost and limits

- **It is many calls.** Three members and two rounds are 7: six answers and the one that settles it. All of them count in [the budget](/askx/budget/) of the run. `usage` in `--json` is the settling call alone; `askx audit` shows the whole run. The first round runs at the same time, so it can pass a limit before it is stopped.
- **Members have no tools**, because they share one directory. An agent whose file sets `tools` keeps them. An agent CLI may still use tools of its own ([Limitations](/askx/limitations/#safety)).
- **A member that fails is left out**, and stderr says so. With fewer than two answers the call fails: exit 1, or 4 at a limit.
- **Agreement is not proof.** Models learn from much the same text and can be wrong together. When it matters, check the reasons.
- **The judge can be a debater.** If Claude is your default and also a member, it settles its own debate. Name another with `-p`.
- There is no `--session`: each council is one question.

In Go: `c.Ask(ctx, "...", askx.Council(2, "claude-cli", "codex-cli"))`.
