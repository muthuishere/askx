# Scheduled Agents

Status: proposal, waiting for the owner. No product code is written. Mock: `scheduled-agents-mock.html` (open it in a browser and click).

## Decisions

1. **A scheduled agent is an ordinary agent with a start time.** Not a new kind of thing. Its times and steps live in the agent's own file.
2. **It gets its own page**, "Scheduled agents", in the sidebar. The section in Settings goes away.
3. **Steps are a list of messages** sent one after another in the same conversation, so each step sees what came before. A step that fails, is blocked or gets no answer stops the rest.
4. **A question goes to one place.** Page in front: in the page. Otherwise: a small card on the desktop with Chat, Block and Allow once, shown by aos.
5. **Allow is only there when the whole command is shown.** It counts for that one command, once. No answer is a no.
6. **A waiting question never blocks the schedule for long.** After an hour the run ends as "no answer" and the next one can start.
7. **A small file remembers** pause, last run and history, so a restart loses nothing.

## Questions for the owner

| # | Question | I recommend |
|---|---|---|
| 1 | Should every step use the same agent? | Yes. An agent can already call another one inside a step |
| 2 | Askx was off at 09:00 and starts at 11:00. Run it then? | Yes, once, if it is under a day late |
| 3 | Tell you when a run ends well? | No, only when it asks or goes wrong. The page shows the rest |
| 4 | How long may a question wait? | One hour, the limit approvals have today |
| 5 | Build now, or after the maintenance period ends on 2027-01-20? | Now, as an exception you approve; it needs the aos release first |
| 6 | The mock's three notification states: are these the right ones? | Page in front, page not in front, command too long to show |

## The agent file

```yaml
name: morning-tidy
when: [weekdays 09:00]
approve: every
steps:
  - Check the disk and list what takes the most space.
  - Remove Docker images older than two days.
  - Write three lines about what you did.
```

`when:` and `approve:` exist today; `steps:` is new. Without `steps:` it runs as it does now. At most 10 steps.

State goes in one file under `ASKX_HOME`: paused or not, last start per time, and the last 20 runs with their result, skipped ones included with the reason. Next run is worked out, not stored. It is read at start and written when something changes, so waiting costs no memory worth naming. The idle server was about 23 MB in my trial.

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

`aos show` (aos issue 165) draws a card with the title, the command in its own box and the buttons. The owner approved its look. It replaces today's notification, which has one slot, so an old notification opens the newest conversation.

| Where you are | What you see |
|---|---|
| Askx page in front, any conversation | A bar at the top of the page, and the question in its conversation. No card |
| Page closed or behind | The card, one at a time |
| Command too long, or part of it hidden because it looks like a secret | The card without Allow: Chat and Block only |
| Screen locked | The card waits until you unlock |
| Card not answered in a minute | It goes. The question stays on the page until its hour is up |
| Linux | Today's notification that opens the conversation. aos has no card there yet |

## Safety

- **The answer comes back inside Askx**, through the aos library, tied to one request. No web address is involved.
- **Askx checks again** that this request is still waiting. A late press or a second answer does nothing, and the card says so by closing.
- **Same command.** The one that runs is the stored one, and Allow is offered only if the card shows exactly that. The deny list is checked again when it runs.
- **Never looser.** There is no "always allow" on the card.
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
| Claude Desktop scheduled tasks | One late run after sleep; history shows skips and why | A waiting permission stalls the run |
| ChatGPT tasks | Pauses when approval is needed | Hourly at best |
| Codex automations | One inbox of results | Runs never ask, so they need wide rights |
| GitHub Actions | Clear state per step | Scheduled runs can be late or dropped |
| n8n | Shows the exact tool and its input before approval | Missed runs are dropped by default |
| Home Assistant | You choose what an overlapping run does; a failed step stops the rest | Button names are shared between runs unless you make them unique |

## Overlap with Klark

Klark has its own notifications, feeds (watch something, wake an agent) and hooks. This feature stays inside Askx: Askx's agents, Askx's approvals. The card belongs to aos, so Klark can use the same one. Who owns schedules in the end is still open.

## Tested, and not

- **Tested:** the aos card opened from a full copy of Askx on a Mac: shown, timed out, closed by Askx. aos reports real presses on Mac and Windows.
- **Memory:** 36 MB for the card's process when Askx opens it on the Mac, only while it shows. A tiny native trial took 14 MB, so aos is asked to bring it down. The Windows build of the same trial compiled; I did not run it.
- **Not tested:** a locked screen, full-screen apps, Linux, and everything in this page that is not built yet.

## Build order, once approved

1. The state file and the fixes above.
2. `steps:`, and stopping on failure.
3. The page.
4. The card, after aos is released.
