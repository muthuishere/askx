# Scheduled Agents

Status: approved by the owner on 2026-12-30 with the recommended answers below. Built on this branch, not released: the state file, `steps:`, the page. A question nobody answers within the hour ends its run as "No answer". The desktop card is built too, with aos 0.26.0. Mock: `scheduled-agents-mock.html` (open it in a browser and click).

## Decisions

1. **A scheduled agent is an ordinary agent with a start time.** Not a new kind of thing. Its times and steps live in the agent's own file.
2. **It gets its own page**, "Scheduled agents", in the sidebar. The section in Settings goes away.
3. **Steps are a list of messages** sent one after another in the same conversation, so each step sees what came before. A step that fails, is blocked or gets no answer stops the rest.
4. **A question goes to one place.** Page in front: in the page. Otherwise: a small card on the desktop with Chat, Block and Allow once, shown by aos.
5. **Allow is only there when the whole command is shown.** It counts for that one command, once. No answer is a no.
6. **A waiting question never blocks the schedule for long.** After an hour the run ends as "no answer" and the next one can start.
7. **A small file remembers** pause, last run and history, so a restart loses nothing.
8. **The card costs memory only while it shows:** 21 MB on the Mac when Askx opens it (36 MB before aos trimmed it). Nothing when no question is waiting.

## Questions for the owner (all answered as recommended)

| # | Question | I recommend |
|---|---|---|
| 1 | Should every step use the same agent? | Yes. An agent can already call another one inside a step |
| 2 | Askx was off at 09:00 and starts at 11:00. Run it then? | Yes, once, if it is under a day late |
| 3 | Tell you when a run ends well? | No, only when it asks or goes wrong. The page shows the rest |
| 4 | How long may a question wait? | One hour, the limit approvals have today |
| 5 | Build now, or after the maintenance period ends on 2027-01-20? | Now, as an exception you approve; it needs the aos release first |
| 6 | Is 21 MB while a card shows acceptable? | Yes. A Go program cannot go much lower |
| 7 | One page for this, or also the "Start by itself" field in an agent's settings? | One page. The field becomes a link to it |
| 8 | The mock's three notification states: are these the right ones? | Page in front, page not in front, command too long to show |

## The agent file

An agent is a Markdown file, and its file name is its name. `agents/morning-tidy.md`:

```
---
does: text
tools: standard
when: [weekdays 09:00]
approve: every
steps:
  - Check the disk and list what takes the most space.
  - Remove Docker images older than two days.
  - Write three lines about what you did.
---
You keep this computer tidy. Never touch anything in ~/projects.
```

The text below the line is its standing instructions, as today; the steps are what it is told to do in a run.
`when:` and `approve:` exist; `steps:` is new, and an older Askx will probably refuse a file that has it. Without `steps:` it runs as it does now. At most 10 steps.
The page writes this file: a new agent, or a start time and steps for one you have.

State goes in one file under `ASKX_HOME`: paused or not, last start per time, and the last 20 runs with their result, skipped ones included with the reason. Next run is worked out, not stored. It is read at start and written when something changes, so waiting costs no memory worth naming. The idle server was about 23 MB in my trial.

As built, the page says Approve and Decline, as for any other question; Allow and Block are the words of the card. A run that ends with buttons counts as asking, so it does notify: `askx-ops` lives by that.

## What happens when

| Situation | Result |
|---|---|
| A step fails | The run stops. Later steps show "not run" |
| You press Block | Same, marked "blocked by you" |
| Nobody answers for an hour | Same, marked "no answer". The next start is free |
| The last run is still going, or waiting | This start is skipped and listed as skipped |
| The Mac slept, or Askx was off, at the time | One late run when it is back, if under a day late. Never several. `every` just carries on |
| Askx stops during a run | The run is marked "stopped with Askx". It is not resumed; press Run now |
| Paused | Nothing starts by itself. Run now still works |

"Finished" means every step ended without an error. It does not claim the work was right; the page says "finished", never "succeeded".

**Limits.** The shortest repeat is 5 minutes for every kind of time (today `cron` gets round it), at most 24 starts a day per agent for clock times too, and the agent's budget covers the whole run, not each step.

**Relation to the rest.** A run is one conversation in one session, so it opens, reads and continues like any other. Steps do not replace agents calling agents, or councils: those happen inside a step.

## The question on the desktop

`aos show` (aos issue 165) draws a card with the title, the command in its own box and the buttons. The owner approved its look, and aos 0.26.0 has it. It replaces today's notification, which has one slot, so an old notification opens the newest conversation.

| Where you are | What you see |
|---|---|
| Askx page in front, any conversation | A bar at the top of the page, and the question in its conversation. No card |
| Page closed or behind | The card, one at a time. aos has no queue yet, so Askx keeps the line |
| Command too long, or part of it hidden because it looks like a secret | The card without Allow: Chat and Block only |
| Command with letters the card would write out (Tamil, Hindi, Arabic, emoji), a tab, a hidden character, or a letter that looks like another | The same: no Allow. Only plain ASCII passes, so an accented letter does not either |
| Several arguments, one of them with several lines, such as a file to write | The same: no Allow |
| Screen locked | Askx holds the card until the unlock, looking every 5 seconds, since its minute starts when it is shown |
| Answered on the page or in a terminal, or the page comes to the front | The card goes |
| The card cannot open (no display, Askx on another machine) | Today's notification where there is one; the question stays on the page |
| Card not answered in a minute | It goes. The question stays on the page until its hour is up |
| Linux | Today's notification that opens the conversation. aos has no card there yet |

### The ways to ask, compared

| | Mac | Windows | Linux | Cost | Verdict |
|---|---|---|---|---|---|
| **Card from aos** | Works; a press on Allow came back to Askx | Works; aos reports real presses. From Askx: ran, nobody pressed | Not built | Adds 0.9 MB to the Mac program and 0.7 MB to the Windows one. No permission prompt seen, no certificate, no extra build step | **Use this** |
| **System notification with buttons** | Needs a small app (about 45 KB packed), built at release, and a permission. Refused from a temporary folder, posted from a home folder. **No press was ever proven.** Several buttons hide behind a hover menu (published docs) | Up to 5 buttons, needs a registered app name (published docs, not tried) | `notify-send --action`, if the desktop shows buttons (published docs, not tried) | Least memory | Not for approvals: the system can cut the command |
| **Web notification** | Chrome, Edge and Firefox 152 have buttons, Safari has none (published data, not tried) | Same | Same | None, but an Askx tab must be open | No: scheduled runs often have no tab |
| **HTML window** | Worked, about 140 MB | Not tried | Not tried | A web engine | No: heavy, and the page would draw the command it asks about |
| **Script card** (`osascript`) | Clicks never registered | None | None | 95 MB counted the same way as the first figure I gave | Dropped |

Without a certificate means free signing on the Mac. A copy downloaded from the internet was not tried on either system.

## Safety

- **The answer comes back inside Askx**, through the aos library, tied to one request. No web address is involved.
- **Askx checks again** that this request is still waiting. A late press or a second answer does nothing, and the card says so by closing.
- **Same command.** The one that runs is the stored one, and Allow is offered only if the card shows exactly that. The deny list is checked again when it runs.
- **Never looser.** There is no "always allow" on the card.
- **Nothing hidden is approved unseen**, on the page and in a terminal too: what looks like a secret can hold a command (`API_KEY=x;rm…`), so it has to be shown before Approve is there.
- **A lost pause starts nothing.** If the state file cannot be read, nothing starts by itself until the person turns it on again.
- **Allow is off for the first second**, and no key presses it. In trials a press landed 0.6 s after a card appeared.
- **What this does not stop:** another program running as you. In a trial, a plain `curl` to the page's address approved a request. That is so today, with or without this feature. An agent's own commands should be refused when they call Askx's address; a program you start yourself can still do it, and could move your mouse too.

## To fix on the way

Found in this branch with a fake model:
- An expired question kept its agent from starting again. Seen for about a minute; from the code, until someone declines.
- Approving an expired question answers "OK", then the run says it expired. It should refuse.
- `cron * * * * *` started an agent every minute, past the 5 minute minimum and the daily limit.
- Last run and history are lost on restart (from the code).
- Self-started agents notify even with the page in front (from the code).
- The page can also cut a long command and still offer Approve (from the code). It must show all of it.

## Left out

Steps that branch or loop, a different agent per step, running with Askx closed, retries, shared schedules, a calendar view, "always allow", reminders, approving from a phone.

## How others do it

From published pages; some may have changed.

| Product | Worth taking | Worth avoiding |
|---|---|---|
| [Claude Desktop scheduled tasks](https://code.claude.com/docs/en/desktop-scheduled-tasks) | One late run after sleep; history shows skips and why | A waiting permission stalls the run |
| [ChatGPT tasks](https://help.openai.com/en/articles/10291617-scheduled-tasks-in-chatgpt) | Pauses when approval is needed | Hourly at best |
| [Codex automations](https://learn.chatgpt.com/docs/automations.md?surface=app) | One inbox of results | Runs never ask, so they need wide rights |
| [GitHub Actions](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows) | Clear state per step | Scheduled runs can be late or dropped |
| n8n ([approval](https://docs.n8n.io/advanced-ai/human-in-the-loop-tools.md), [schedule](https://docs.n8n.io/deploy/host-n8n/configure-n8n/durable-scheduler.md)) | Shows the exact tool and its input before approval | Missed runs are dropped by default |
| Home Assistant ([modes](https://www.home-assistant.io/docs/automation/modes/), [buttons](https://companion.home-assistant.io/docs/notifications/actionable-notifications/)) | You choose what an overlapping run does; a failed step stops the rest | Button names are shared between runs unless you make them unique |

## Overlap with Klark

Klark has its own notifications, feeds (watch something, wake an agent) and hooks. This feature stays inside Askx: Askx's agents, Askx's approvals. The card belongs to aos, so Klark can use the same one. Who owns schedules in the end is still open.

## Tested, and not

- **Card opened by a full copy of Askx, Mac:** shown, seen in a picture of its window, closed by Askx, timed out, and once answered "Allow once" by a press after 23 seconds. No press was simulated.
- **Same, Windows 11:** ran and timed out; nobody pressed. aos reports presses from its own program there.
- **Memory:** Mac 21 MB for the card's process, measured from Askx with aos commit 9f5b32a. Windows Task Manager style numbers were 13 and 19 MB for the program and its card, in some order; they are counted differently from the Mac figure. A 25 second limit ended after 25.1 s on the Mac and 25.0 s on Windows.
- **Built into Askx, with aos 0.26.0, Mac:** the rules are tested with a stand-in for the card. The real one was tried from a trial server while the screen was locked. Askx held it back, as it should. Made to try anyway, it opened the window, aos said after 10 seconds that nobody could see it, and Askx posted a notification instead. The window's process took 24 MB then and was gone afterwards; the figure for a card in view, with this version, is still to be measured. Nobody has seen or pressed a card of this version yet. To try it: `ASKX_TRY_CARD=1 go test -count=1 -v -run TestCard_ByHand ./internal/askx`.
- **The programs** grew by 1.0 MB on the Mac, 0.8 MB on Windows and 0.6 MB on Linux.
- **The mock** was clicked through by a script in a browser, and looked at in light and dark. Phone width was not checked.
- **Not tested:** a card of this version in view or pressed, Windows beyond compiling, over SSH, full-screen apps, a Linux desktop, a real model. That no key presses Allow was read in the code of aos, not tried.

## Build order, once approved

1. The state file and the fixes above.
2. `steps:`, and stopping on failure.
3. The page.
4. The card, after aos is released. Done with 0.26.0.
