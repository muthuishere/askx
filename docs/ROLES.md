# Roles, and a default that works

**A profile is which AI** (connection, model, key, harness). **A role is which job** (dev, tester, your own). Any role runs on
any profile.

```sh
askx "how are you doing"              # default profile, no role
askx tester "check the login flow"    # a role on the default profile
askx tester -p codex-cli "..."        # the same role on another AI
askx profile use claude-cli           # switch the default AI
```

Ready-made roles: `dev`, `tester`, `reviewer`, `writer`. `askx role list` shows them and yours.

## Your own role

One text file, `~/.config/askx/roles/NAME.md`. Its name becomes the command. It can be plain text:

```md
You are a South Indian home cook. Give short recipes with exact amounts.
```

Two optional lines go on top, for a job that needs a certain AI:

```md
---
description: finds social posts
profile: muse-search
---
```

There are no other settings. A role holds no model, tools or permissions: those belong to the profile, so a role file you copied
from somewhere cannot give itself more access. Anything else in the top block is an error. A file with the name of a ready-made
role replaces it.

## Rules

1. The role text goes into the system prompt, after the profile's own instructions (or askx's default ones). `--system` still adds
   to it, and it applies to every profile in a fallback chain.
2. The profile is chosen in this order: `-p`, the role's `profile`, the template's `profile`, `ASKX_PROFILE`, the default.
3. The first word is read in this order: built-in command, profile, role, plain prompt. So `askx tester ...` means `askx --role
   tester ...`. If one of your role files has the same name as a profile, askx stops (exit 3) and asks for `-p NAME` or
   `--role NAME`.
4. `askx ask ...` never reads the first word as a name. Use it, or quotes, for a prompt that starts with one: `askx ask dev
   server is down, why`.
5. Roles are read only from the askx home, never from the current folder or a repo.
6. The folder's conversation is shared between roles, so `askx dev "add a login check"` and then `askx tester "test it"` works.
   The second question gets only the second role,
   with the conversation so far. `--new` or `--no-session` starts clean.
7. The audit record has the role name. The Go library has the same thing as `Request.Role`.

## First run

With no askx config, the first question sets askx up and answers, with one line on stderr naming the AI it chose. Nothing happens
if you picked an AI yourself (`-p`, `--base-url`, `--style`, `--model`, `ASKX_PROFILE`, ...). `askx init` chooses the same way:

1. a model server running on this machine (Ollama, or port 8080);
2. Claude Code, then Codex, if its own status command says you are signed in;
3. `ANTHROPIC_API_KEY` or `OPENAI_API_KEY`, if set;
4. any other agent CLI it finds. askx cannot tell whether you are signed in to those, and says so.

If it finds nothing, it says what to install and writes no config. It never changes a default you already have: if that one needs
a key that is not set, the error names a profile that is ready, and you decide.

## What `askx init` ships

A profile for every AI it finds, so there is something to choose from at once. It never overwrites a profile you have.

| Found | Profiles |
|---|---|
| Claude Code | `claude-cli` (its own default model), `claude-cli-haiku` (fast, cheap), `claude-cli-sonnet` (everyday), `claude-cli-opus` (hard problems), all on your Claude login |
| Codex, Devin, OpenCode, Copilot, Gemini, Muse, Grok, Freehand | one each; Devin gets three (`devin-cli`, `devin-cli-acp`, `devin-cli-grpc`) |
| `ANTHROPIC_API_KEY`, `OPENAI_API_KEY` | `anthropic`, `openai` (the key's name is stored, never its value) |
| Ollama, a server on port 8080 | `ollama`, `local` |

The four ready-made roles are part of askx itself and need no setup. `askx profile sync` adds profiles for tools you install later.

## Known limits

- A conversation in which a tool ran cannot continue on an `anthropic` style profile (the API answers 400). Use `--new` there.
- First run cannot tell whether Devin and the other CLIs in step 4 are signed in, so it can choose one that then fails.
- First run is for the command line. The Go library does not set anything up.

## Acceptance

| # | Check |
|---|---|
| 1 | `askx "how are you doing"` answers with no config, and the second run does not set up again |
| 2 | with nothing installed it exits 3, says what to do and writes no config |
| 3 | `askx tester "x"` and `askx --role tester "x"` send the role text as system prompt, not in the question |
| 4 | the role text reaches the model on an API profile, Claude Code, Codex and Devin |
| 5 | `-p` beats the role's `profile`, which beats the default |
| 6 | role and profile with one name: exit 3; a built-in command still wins; a profile beats a ready-made role |
| 7 | `askx ask dev ...` and a quoted prompt are plain questions |
| 8 | an unknown setting, an empty file, `../x` and a missing role fail with a clear message, before any model call |
| 9 | `askx muse-search` and the existing profiles work as before |
| 10 | `init` does not pick Claude Code or Codex as default when it is signed out |
| 11 | two roles in one conversation: the second answers as itself and knows what was said; stored message IDs do not move |
| 12 | `init` ships the profiles above, sets the default and lists the roles; a second `init` changes nothing |

Not included: asking several roles at once, cost levels, and picking a model automatically.
