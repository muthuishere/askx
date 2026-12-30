---
title: Scheduled agents
description: Agents that start at a time you choose, work through steps, and ask you before every change.
---

A scheduled agent is an ordinary agent with a start time. It works while `askx serve --chat` runs on your computer, and it asks before every change. Each start opens a conversation, which you can read and go on with.

## Turn it on

It is off until you say so:

```bash
askx config set chat.enabled true
askx config set chat.events true
askx serve --chat
```

Then open the page and choose **Scheduled agents**. The switch at the top of that page is the same as `chat.events`.

## Make one

On the page, choose **New scheduled agent**, say when it starts and write what it should do, step by step. Or write the file yourself, in `~/.config/askx/agents/morning-tidy.md`:

```yaml
---
does: text
description: Keeps this computer tidy
tools: standard
when: [weekdays 09:00]
steps:
  - Check the disk and list what takes the most space.
  - Remove Docker images older than two days.
  - Write three lines about what you did.
---
You keep this computer tidy. Never touch anything in ~/projects.
```

The steps are sent one after another in the same conversation, so each one sees what came before. There can be ten. Without `steps` the agent follows its instructions alone. A project's agent cannot start by itself, only one of your own.

### When it starts

| `when` | It starts |
|---|---|
| `daily 09:00`, `weekdays 18:30`, `mondays 09:00` | at that time |
| `every 2h` | again and again, 5 minutes apart or more |
| `cron 0 9 * * 1-5` | by a cron line, with starts 5 minutes apart or more |
| `startup` | when the server starts |
| `memory below 10GB`, `battery below 20%` | when it gets that low |
| `network offline`, `screen unlocked`, `idle 10m`, `wake` | when that happens |

An agent starts at most 24 times a day by itself. If the computer slept or Askx was off at the time, it runs once, late, if that is less than a day ago.

## When it asks

An agent with a start or steps asks before every change. A command that only shows something, such as `df -h`, needs no answer.

- **The page is in front of you:** a bar at its top, and the question in the conversation.
- **It is not, on macOS or Windows:** a small card on the desktop.
- **It is not, on Linux:** a notification that opens the conversation.

The card has three buttons:

| Button | What it does |
|---|---|
| **Chat** | Opens the conversation. That is not an answer |
| **Block** | Declines. The later steps are not run |
| **Allow once** | Runs exactly the command on the card, once |

The card goes after a minute. If you press nothing, nothing runs, and the question waits on the page for an hour (`approve_ttl`). After that the run ends as "No answer" and the agent can start again.

**Allow once** is not on every card. It is missing when the command is too long for the card, when a part looks like a secret and is hidden, and when the text has something the card cannot draw as it is, such as an accented letter, Tamil, Hindi, Arabic or an emoji. Choose **Chat** and answer on the page, which shows all of it.

One card shows at a time. While the screen is locked, the card waits.

## What happened

The page lists the last 20 runs of each agent.

| State | Meaning |
|---|---|
| Finished | Every step ended without an error. It does not say that the work is right |
| Could not finish | A step failed, or the budget was used up. The rest was not run |
| Declined by you | You said no. The rest was not run |
| No answer | Nobody answered within the hour |
| Stopped with Askx | Askx ended during the run. It is not resumed: choose **Run now** |
| Skipped | The run before was still working or waiting |

**Pause** keeps an agent from starting by itself; **Run now** still works. If Askx cannot read the file in which it keeps the pauses, it starts nothing by itself until you turn the switch on again.

`budget` in the agent file holds for all steps of a run together. See [Budget and cost](/askx/budget/).

## Limits

- Nothing starts while `askx serve --chat` is not running.
- The agent's profile must use Askx's tools. One that brings its own, such as an ACP profile, cannot be made to ask first, so it cannot have a start or steps.
- The deny list and the working directory rule still hold for a command you allow. See [Policy and approval](/askx/policy/).
- Another program that runs as you can use the page as you can. Asking first protects you from the agent, not from other software on your computer.
