# Changelog

What changed for people who use Askx, newest first. The section of a version is also its GitHub
release notes, and a release without one is refused. Versions before 0.7.0 are on the
[releases page](https://github.com/muthuishere/askx/releases).

## Unreleased

**New**
- **Scheduled agents** have a page of their own in the chat page: pick or make an agent, say when it starts and give it up to 10 steps, which are sent one after another in one conversation. If a step fails, or you decline what it asks for, the rest are not run. Run it now, pause it, and see its last 20 runs. In the agent file the steps are `steps:`, and `askx agent add` takes `--step`. An older Askx refuses a file that has `steps:`.
- Pauses, last runs and the daily limit survive a restart. A time that passed while Askx was off or the computer slept runs once, late, if it is less than a day ago.
- **A question comes as a card on your desktop** when the page is not in front (macOS and Windows): Chat, Block or Allow once. It shows the whole command, and Allow is missing when it cannot, when a part is hidden, or when the text has letters the card cannot draw, such as an accented letter, Tamil, Hindi, Arabic or an emoji. No press is no answer: the question stays on the page. Linux keeps the notification. Not tested: nobody has seen or pressed a card of this version yet, Windows was only compiled, and full-screen apps and SSH were not tried.
- With the page in front, a bar at its top says that a scheduled agent waits for you.

**Changed**
- If the file with the pauses cannot be read, nothing starts by itself until you turn it on again on the page, which says why.
- A scheduled agent no longer notifies you when all went well, unless it offers something to do, and never while the page is in front.
- Setting a start for an agent on the page is refused when its profile uses tools of its own, which Askx cannot make ask first.

**Fixed**
- An approval on the chat page shows the whole command. A command over 1,000 characters was cut, and could still be approved. One that is too long to show can only be declined.
- **Security:** on the chat page a command with a hidden part can only be approved after you looked at all of it. What looks like a secret is hidden, and it could hold a command: `API_KEY=x;rm${IFS}-rf${IFS}~` was shown as `API_KEY=[redacted]` and could be approved. This was so in 0.7.3.
- **Security:** the approval prompt in a terminal shows the whole request too. It cut an argument after 300 characters and hid what looks like a secret, and still took a yes. Type `show` to see a hidden part. Characters that steer the terminal are written out.
- **Security:** `askx session approve NAME ID` refuses a request that was printed with a part hidden or cut, since all of it would run. Add `--show` to see the whole request, secrets too, and the command that approves it. **A script that approves such requests by ID now gets exit 6:** `"partial": true` in `pending` says which they are, among them any with a text over 1,000 bytes. All others are approved as before. In the Go library: `Partial`, `Client.Show` and `Seen`.
- **Security:** the chat page writes out characters that hide or reorder text, as `\u{202E}`, in a request, its reason and the steps of a run. They could make a command look like another one.
- What `askx` prints of a request, and `--stream`, writes out characters that hide or reorder text, as `\u202e`. The JSON means the same.

## 0.7.3 - 2026-12-30

A chat page for your agents, early and off by default.

**New**
- **A chat page (early).** Talk to your agents from a browser: `askx config set chat.enabled true`, then `askx serve --chat`. It is off until you turn it on. At `localhost` it needs no sign-in; any other address asks for the token, and `--addr 0.0.0.0:7711` opens it to your own network. A conversation has one agent. The settings page makes, changes and removes your agents and sets who a new conversation starts with (`chat.agent`). ⌘/ or Ctrl+/ lists the shortcuts. **Delete** at the top of a conversation removes it, its files there and its memory in Askx. The page was tried in Chrome on macOS, not in Safari or on a phone.
- **Attach files on the chat page**, with the + button, by dropping or by pasting: up to 10 for a message, 100 MB each. An agent gets the picture itself and its path, so one that runs an image or video tool can use it as a reference. An image profile called directly takes words only, and the page says so.
- **Rewrite** on the chat page has your default agent word a message better, with a prompt made for an image or a video when that is what comes out. You see it before anything is sent, and can put your own words back. `makes: image` or `makes: video` in an agent file says what the tool of a text agent makes.
- **A notification when an answer is ready.** The chat page tells you when an agent is done, has failed or needs your answer, unless the page is in front of you. Click it to open the conversation. It appears on the computer Askx runs on; turn it off for Askx in the system settings. On macOS it was posted from the page's server, but a click on it was not checked by hand; on Linux the click was tested with a stand-in for `notify-send`; on Windows it was compiled, not run.
- A video call can start with a picture: `askx -p NAME -f start.png "..." -o clip.mp4`, on a `fal` profile with an image-to-video model. This was tested against a stand-in, not with a paid clip.
- **Agents that start by themselves (early, off by default).** An agent file can say when it starts, such as `when: memory below 10GB` or `daily 09:00`, once you run `askx config set chat.events true`. This will change in a later release, so the page does not offer it yet.
- **`approve: every`** in an agent file asks before every change, inside the folder too. An agent with `when` always works this way.
- **`askx-ops`**, a ready-made agent that looks after your computer. `askx init` adds it.
- **`tools: own`** for a `provider: cli` profile or its agent: the program uses its own tools, such as its web search. Askx's approval and deny list do not reach what the program does.
- `files` in a result also lists what a run's commands made, and `files_unsure` lists what something else may have made.
- `askx doctor` reports an MCP file that a call would refuse.

**Changed**
- In a session, each call now works under its own agent's instructions, not those of the agent that began it. Pass `--system` on every call that needs it.
- `askx serve` refuses a request to `/mcp` from a foreign origin, or with a protocol version it does not serve.

**Fixed**
- `askx serve` with a `session` on `claude-cli` no longer loses the pictures and PDFs of a request without saying so. With tools on, a small model now also opens them reliably from the command line.
- A call to an ACP agent is no longer stopped after 30 seconds with "turn hung waiting on session/request_permission". It gets the profile's `timeout`, or 10 minutes.
- An MCP file without an `mcpServers` key gets the variables of the run.
- Input that arrives on stdin at the last moment is no longer dropped.
- The npm package keeps one program per system, so a folder shared with a container or another machine works.

## 0.7.2 - 2026-12-25

`askx init` can be run as often as you like: with nothing new it changes no file, and it repairs what it can.

**Fixed**
- `askx decide` works right after `askx init` finds only Claude Code or Codex.
- A default that names a deleted profile no longer stops init and every call.
- After a first run that found nothing, init moves off the starter profile once a model answers.
- One broken agent file no longer keeps the skill and your other agents out of your coding agents.
- Several askx commands that edit the config at once no longer fail or undo each other.
- A `--session` conversation can no longer be read as empty or damaged while a failed call is putting it back.

There is no 0.7.1 release: its checks found the session bug, and everything meant for it is in 0.7.2.

## 0.7.0 - 2026-12-25

**New**
- Debates: `askx "Postgres or SQLite here?" --ask claude-cli,codex-cli --rounds 2`.
- Ready-made agents: `askx agent add review`, `debug`, `plan` or `council`.
- An agent you add or remove is updated in your coding agents by itself, once `askx init` has set them up.
- In Go: `askx.Council`.

**Changed**
- `askx install` is gone. `askx init` does its job.

**Fixed**
- OpenCode now gets the Askx skill.
- `askx init --help` prints help.