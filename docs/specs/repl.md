# Interactive Askx: a conversation in the folder you are in

Status: a proposal for issue #40, to discuss. Nothing here is built. Flags and commands named here are proposed unless a file and line stand beside them. Lines are those of main (fc1d2d5); **0.7.4** marks the local, unreleased branch `release-0.7.4` (5b2a6dd).

## 1. Who it is for, and is it worth it

**For:** someone in a terminal, in a project folder, who wants to talk to *their own* agent there, on a model of their choice.

| Instead of | Open this because | Honestly |
|---|---|---|
| Claude Code, Codex, OpenCode | One set of agents, rules, budget and audit for every model, local ones included. The project's agents are right there | On a `claude-cli` profile it is a weaker Claude Code. Use Claude Code |
| The chat page | It is in the folder you are in, works over SSH, needs no server | The page shows pictures and files, and its runs go on when you close it |
| `askx --session NAME "..."` | No name to remember, steps shown as they happen, a question can be answered | A script still wants the one-line form |

**The case is good for your own agents on API and local models, and weak as a general coding agent.** These five gaps decide it more than the look of the prompt does:

| Gap today | Effect in a conversation |
|---|---|
| **A message ends after 10 tool turns** (`docs/SPEC.md:647`) | A fix that reads, edits and tests can need more. It stops without an answer |
| **A message that is stopped or fails is forgotten** (`ask.go:608-612, 1107`) | After Ctrl-C the files are changed and the agent does not know it |
| **Keys kept in sec: no live output and no approval question** (`help.txt:134-136`) | The API profiles, which would stream and ask best, do neither for anyone who keeps keys in sec |
| **A one-shot CLI profile cannot stream** (`ask.go:713`), and its steps are not reported live either | With `claude-cli` as the default: silence, then the whole answer |
| **`AGENTS.md` is not read, and a long conversation is never shortened** (no code for either) | It does not know the project's rules, and a very long one ends in the provider's error |

The first two hurt the chat page as well, so fixing them pays twice.

## 2. What exists, and what is missing

| Piece | There today | Missing |
|---|---|---|
| Way in | A prompt is needed: exit 2, "no input" (`ask.go:568`), or 3 without a profile | Opening a conversation |
| Memory | Sessions, with rewind, drop, branch and restore (`session_hist.go:334-463`) | Any link from a folder to a session. A list by folder |
| Two writers | Saves are locked within one process only (ToolNexus `conversation_store.go`) | A lock for two terminals in one folder |
| Live output | Text, tool call and result events (`stream.go:13`) | Showing them to a person. Steps of a CLI profile |
| Approval in a terminal | The whole request, "show" for a hidden part, y or N (**0.7.4** `terminal.go:19`) | A reason for a no: the terminal takes none, and the model is not told (`SPEC.md:443`) |
| Approval by stopping | The run stops, waits in a file and is continued; here a reason does reach the model (`session_approve.go:149-170`) | Nothing. The chat page uses it (`chat_run.go:432`) |
| Stop | Ctrl-C cancels, a second one ends the program (`cli.go:278`) | Going back to the prompt |
| Line editing | `golang.org/x/term` is a dependency already: editing and up-arrow history | Several lines. It gives the same answer for Ctrl-C and Ctrl-D, and counts characters, not columns, so Tamil and emoji can misplace the cursor |
| Project agents | Found from the folder up to the repository root, and they win over yours (`agent.go:283, 318`) | Adding one by command: `agent add` writes global only (`agent_cmd.go:242`). Any question about trust |

## 3. Three shapes

| | A. Lines that scroll | B. Full screen | C. Terminal client of the chat server |
|---|---|---|---|
| **What it is** | Prompt, steps and answer are printed one after another | Fixed input box, panes, redrawn screen | askx serve does the work, the terminal shows it |
| **Good** | Scrollback, copy, search, tmux and SSH just work. Small | Best editing, menus, live status | A run survives a closed terminal. Same conversations as the page |
| **Gives up** | No fixed input box; you cannot type while it works | Normal scrollback; more to break per terminal | Needs a server running, with the page switched on |
| **New dependencies** | None | A trial program with Bubble Tea, Bubbles and Glamour: 11 MB, against 1.6 MB with x/term alone. In Askx (13 MB) part of that is shared | None |
| **Size of the work** | A few files | Karya's terminal is 11,600 lines and 15,200 of tests | The server first has to learn folders |
| **What stops it** | Nothing | It rebuilds Karya | One folder per server, fixed at start (`chat.go:93`), and one chat server per `ASKX_HOME` (`chat.go:88`) |

**Recommendation: A.** It is the smallest, adds no dependency and asks the least of a terminal. It keeps the engine's events apart from the printing, so B stays possible. C is worth another look if Klark or a phone needs the same conversation.

## 4. What it looks like

Invented output. The agent runs on an API or local profile; on `claude-cli` the steps and the answer would come together at the end.

```text
$ cd ~/work/shop
$ askx @fixer
@fixer on local (qwen3) in ~/work/shop
Runs commands without asking. Asks before it opens files outside this folder.
/help for commands, Ctrl-D to leave

> why does the total test fail?
  Search  func Total             ok
  Read    cart/total.go          ok
  Run     go test ./cart         failed
The discount is taken off twice: in cart/total.go and in ../shared.
4,210 tokens

> check that shared passes its own tests
askx: Approve the call to bash? (outside working directory: ../shared)
  command: go test ./...
  workdir: ../shared
approve? [y/N, or say why not] y
  Run     go test ./...          ok
It passes, so the mistake is in cart.
6,030 tokens

> fix it
  Edit    cart/total.go          ok
  Run     go test ./...          working
^C
Stopped. cart/total.go stays changed.
@fixer will be told that with your next message.

> only run the cart tests
  Run     go test ./cart         ok
Fixed. The cart tests pass.
5,100 tokens

> ^D
Kept. Run askx here to go on.
```

The next day:

```text
$ cd ~/work/shop
$ askx
Last here: yesterday 18:12, @fixer, "why does the total test fail?"
Enter goes on, n starts a new one, l lists them:
@fixer on local (qwen3) in ~/work/shop

> what did we change yesterday?
```

If a question was open when the terminal closed, it is shown again. After an hour (`approve_ttl`) it can only be declined, and nothing was run.

**Keys.** While it works, Ctrl-C stops the answer; a second one leaves if stopping hangs. At the prompt it clears the line, and on an empty line says that Ctrl-D leaves. At a question it runs nothing and leaves the question open: it has to be answered before the next message. A line ending in `\` goes on, and a paste of several lines stays one message.

## 5. How it works

- **One engine.** Each message is the same call as `askx --session ID "..."`: same policy, budget, audit. No second loop.
- **A question uses the stopping way**, as the chat page does, not the prompt inside a call. So a typed reason reaches the model, a closed terminal loses nothing, and only one thing reads the keyboard. It needs the standard tools and a profile that is not ACP; elsewhere what would be asked is refused, as today.
- **0.7.4 rules stay whole:** the full request is printed, characters that hide or reorder text are written out, and with a hidden part y counts only after show. Anything but y or yes is a no.
- **The model's text is filtered** for control characters before it reaches the terminal. A plain askx call prints an answer as it came (`cli.go:265`).
- **A folder's conversations** are small files in `ASKX_HOME`, nothing in the project: folder, agent, title, session. The folder is the exact one, links resolved, so each worktree has its own. A second terminal in the same folder is offered a new conversation.
- **After a stop**, your next message carries one visible line: what was stopped and which files it changed. The agent does not get back what it had read; that needs ToolNexus to keep part of a run.
- **Stopped after a yes:** the question is still open and is shown again. A command that had finished is not run a second time, as on the chat page.
- **One agent per conversation.** `/agent NAME` starts a new one.

## 6. First version

**Step 1, useful without a conversation**
- A higher turn limit where a person is waiting, about 50. The token budget still holds. Scripts keep 10
- The note after a stop, on the chat page as well
- `askx agent add NAME --project`

**Step 2, the conversation**
- `askx` and `askx @agent` open it; -p, `--session`, `--workdir`, `--budget` and `--approve` work with it
- `/new, /sessions, /agent, /rewind, /cost, /help, /exit`
- Streaming, steps, approval, Ctrl-C, coming back, as above
- The project's `AGENTS.md` goes with the first message, and it says so
- Steps shown live on a CLI profile too, where Askx runs the tools
- A clear refusal when the key is only in sec, until sec can hand a terminal through (question 5)

**Left out:** picking files with @, pictures, coloured Markdown, shortening long conversations, putting files back on rewind, "always allow", the same conversation on the chat page, typing while it works, panes, themes, plugins, councils and image agents. Issue #40 had the first two in its first version; I would wait, since you can name a file in words.

/rewind changes the conversation only, and says so. /cost adds up the messages; each message has its own budget.

## 7. What must not change

- `askx PROMPT` is one call in, one result out, also in a terminal.
- **It opens only if** stdin, stdout and stderr are terminals, there is no prompt and no -f, -o, `--json`, `--stream`, `--schema` or `--ask`, `ASKX_RUN_ID` and CI are not set, and TERM is not dumb. Everything else ends as today, with the same exit code.
- `askx -f notes.md` without words stays one call.
- One agent per conversation, one engine, and approve and the deny list as they are for every other call.

**The risk:** a coding agent that runs bare `askx` in a terminal of its own would wait there instead of getting exit 2. `ASKX_RUN_ID` catches only those Askx started. `askx chat` as the way in would avoid it.

## 8. Agents in the project's folder

```sh
askx agent add reviewer --project --does text --description "Review a diff" --body - < review.md
```

- Writes `.askx/agents/reviewer.md` at the repository root, or in this folder when there is no repository. It never overwrites and never commits.
- Refuses `--when`, as project agents do today (`agent.go:183`). Warns when `--profile` names one of yours: others may not have it.
- Refuses inside a run. The site says today that `agent add` writes only global agents, so that a model does not plant files in a repository (`agents-project.md`); that page changes. A model with a write tool can still create the file, so this stops accidents only.

**Should agents from a cloned repository be trusted without asking? In a conversation, no.** Such a file cannot set a provider, key or policy. But it can take the name of one of yours, write the instructions, choose any of your profiles and turn tools on, and commands inside the folder are not asked about. So, once per repository:

```text
This folder brings 2 agents you have not used yet:
  @reviewer  Review a diff           no tools
  @deploy    Ship to staging         runs commands, on your profile claude
Use them, and its AGENTS.md? [y/N/show]
```

No means they are not there, and yours of the same name are used. The answer is kept in `ASKX_HOME` and asked again when a file changes. Agents you add with `--project` count as seen.

A no has to reach the calls an agent makes through its shell too, and the list of agents it is given (`skill.go:48`): it goes along in the run's environment, as the approval mode does today.

**Not covered:** `askx @reviewer` typed by itself or in a script uses project agents without asking, as today. Asking there would break scripts.

## 9. Memory, Windows, SSH

- **Memory:** `askx version` peaks at 16 MB and an idle `askx serve --chat` holds 17 MB (measured on this Mac, 2026-12-30). I expect a waiting conversation to be near that. The program behind a CLI or ACP profile comes on top, and was not measured. With no server, it is gone when you leave.
- **Dependencies:** none new.
- **Windows:** x/term has the code for its console, and `task check` compiles for Windows. Ctrl-C there and stopping a running command have to be tried. Until then: "not tested".
- **SSH:** nothing special needed. A lost connection stops the message, as Ctrl-C does. To keep one running, use Klark or tmux, or the chat page.

## 10. How others do it

From their published documentation, read on 2026-12-30. None was run; some may have changed. Karya is from its README.

| Topic | What they do | Taken here |
|---|---|---|
| Screen | OpenCode is [full screen](https://opencode.ai/docs/cli/). Claude Code has [both](https://code.claude.com/docs/en/fullscreen). Codex can [switch it off](https://learn.chatgpt.com/docs/config-file/config-advanced.md) to keep scrollback | Lines |
| A no with a reason | Claude Code [sends your comment](https://code.claude.com/docs/en/permissions) to the model | Yes |
| Stop and leave | Claude Code: [Ctrl-C](https://code.claude.com/docs/en/interactive-mode) stops, then clears, then leaves. Gemini CLI is [close to that](https://raw.githubusercontent.com/google-gemini/gemini-cli/main/docs/reference/keyboard-shortcuts.md) | Nearly: Ctrl-D leaves |
| Coming back | Claude Code [continues the folder's last one](https://code.claude.com/docs/en/sessions) with a flag; Codex [resumes by folder](https://learn.chatgpt.com/docs/developer-commands.md?surface=cli) | Offered without a flag |
| A new repository | Claude Code [asks about the folder](https://code.claude.com/docs/en/security). Codex [loads project settings only when trusted](https://learn.chatgpt.com/docs/config-file/config-basic.md). Gemini CLI [holds back settings, MCP servers and commands](https://raw.githubusercontent.com/google-gemini/gemini-cli/main/docs/cli/trusted-folders.md). Crush [has no such step and warns you](https://crush.charm.land/configuration/) | Ask once |
| What Karya gave in a folder | A full screen, a server per folder so a run outlives the terminal, `@` for files, `/compact`, rewind that puts edited files back, and project hooks and MCP servers only after `/hooks trust` and `/mcp trust` | The trust question. The rest is what you would miss |
| Undo of files | Claude Code [puts back edits, not what commands changed](https://code.claude.com/docs/en/checkpointing) | Later |

## 11. Questions for the owner

| # | Question | I recommend |
|---|---|---|
| 1 | Build it, and when? Askx is maintenance only until 2027-01-20 | Yes, as lines that scroll, for your own agents on API and local models. After that date. Start with the turn limit and the memory after a stop, which help the chat page too |
| 2 | Askx refuses by default (`approve: deny`), which ends the message. May a conversation ask you instead? | Yes: ask, unless you pass `--approve deny`. The first lines of a conversation always say which rule holds. As today, commands run without asking unless they are started in another folder, so `cat ../x` is not asked about (`gate.go:137-142`). `approve: every` in an agent's file asks about each change |
| 3 | Ask once before using the agents of a cloned repository? | Yes, in conversations only. Scripts stay as they are |
| 4 | Is bare `askx` the way in? | Yes, with the conditions in section 7. `askx chat` if you would rather take no risk with coding agents |
| 5 | May sec get a way to hand the terminal through? | Yes. Without it a key kept in sec gives no live output and no question. Giving it up means sec no longer cleans the output, so Askx has to |

## 12. Checked, and not

- **Read:** the code and the 0.7.4 branch named above. **Measured:** the sizes and memory. **Run:** nothing with a model.
- **Not tried:** line editing with Tamil or emoji, any Windows terminal, a lost SSH connection, how the turn limit feels at 50.
- **To write as tests:** streaming, an approval with a reason, Ctrl-C in an answer, at a question and after a yes, coming back, two terminals in one folder, a folder that is not trusted, and that scripts see no change.
