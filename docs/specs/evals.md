# Evals with Askx

Status: a proposal for issue #43, to discuss. Nothing here is built. `askx eval`, its flags and its file are proposed names. Other commands and settings named here exist in 0.7.3 unless marked otherwise.

## 1. Who it is for, and the one job

**For:** someone who wrote an agent and is about to change its instructions, its model or its profile.

**The job:** answer "did my change make it better or worse?" with a list of the cases that changed, not a single score.

A team that gates a pull request comes second. It uses the same command and reads the exit code.

## 2. One example, start to end

You have an agent, `.askx/agents/triage.md`. It reads a customer message and returns `team`, `urgent` and `reply`. It has a `schema` and `tools: none`.

**You write** `.askx/evals/triage.yaml`:

```yaml
agent: triage
runs: 3
cases:
  - name: refund, annual plan
    prompt: I paid for a year last week and want my money back.
    expect: {data: {team: billing}}
  - name: polite outage
    prompt: Hi! Small thing, nobody in our office can sign in since 9.
    expect: {data: {team: support, urgent: true}}
  - name: writes in French
    prompt: Bonjour, je ne trouve pas ma facture.
    expect:
      data: {team: billing}
      judge: Is the reply written in French?
  # and 9 more
```

**You save where you are now**, then edit the agent, then run it again. All output below is invented.

```text
$ askx eval triage --save
12 cases x 3 runs = 36 calls, and 3 for the judge. Limit: 1m tokens. No earlier run to estimate from.
11 of 12 cases pass. Saved as the baseline.

$ askx eval triage
12 cases x 3 runs = 36 calls, and 3 for the judge. Limit: 1m tokens. Last time: 48k.
Changed since the baseline: the agent's instructions
2 cases came out differently. Asking each 10 more times to be sure: 20 calls.

                        baseline   now    asked again
  refund, annual plan     3/3      0/3       1/10      worse
  polite outage           0/3      3/3       9/10      better
  writes in French        2/3      2/3                 unstable
  9 others                3/3      3/3

11 of 12 cases pass, as before. 1 better, 1 worse, 1 unstable.
77k tokens. No price set, so no cost.
See the answers: askx eval show triage "refund, annual plan"
$ echo $?
10
```

The total did not move, yet refunds broke. That is why the list comes first.

## 3. The issue's questions

| Question | Proposed answer, and why | Main alternative |
|---|---|---|
| **1. Who first?** | One person checking their own agent. A gate is only as good as the cases they wrote | Teams and CI first: needs reports and shared results early |
| **2. What is a case?** | An entry in one YAML file per agent, in `.askx/evals/` beside `agents/`, so it is reviewed with the agent. Long input goes in a file the case names | A section in the agent file: Askx 0.7.3 refuses an agent with a key it does not know |
| **3. How is it scored?** | `equals`, `contains`, `data` (these fields have these values) and `judge` (a yes or no question for `askx decide`). All must pass. The first three cost nothing and never waver | A command that exits 0: useful, but a cloned repository could then run code on your machine. It waits; `--json` feeds a script of your own |
| **4. What does one answer prove?** | Little. 3 runs per case; it passes when most runs pass, and a mixed result is marked unstable. A case that came out differently is asked 10 more times before Askx says better or worse | 1 run: a third of the price, more false alarms |
| **5. What does it compare?** | Now against a saved baseline of the same agent. `-p cheaper` tries another profile against that baseline | Run both versions each time: fairer if a hosted model has changed since, twice the price |
| **6. What does it cost?** | Show the number of calls first, and last time's tokens if known. One budget for the whole eval. Askx ships no prices, so a first run gets no cost guess | Ask "go on?" every time: gets in the way of scripts |
| **7. What does it look like?** | A command, with `--json`: one thing for terminal, script and CI | A page on `serve --chat` for reading answers. Later |
| **8. What stays out?** | Public leaderboards and any ranking of models or tools. It tests your agent on your cases, and says nothing about a model in general | None proposed |

**Exit codes.** 0: nothing got worse. 10 (new): a case that passed now fails, or, with no baseline, any case fails. Others keep their meaning, such as 4 when the budget runs out. `--save` records and exits 0.

**A provider that is down is not a wrong answer.** Those runs are listed as errors, and an incomplete result cannot be saved as the baseline.

**Two files.** The baseline is committed: passes per case, model, tokens, and a fingerprint of the agent and each case. The answers stay on your machine under `ASKX_HOME`, since they may hold private text. A new or edited case is shown as new, not compared.

## 4. What Askx has, and what is missing

| Piece | Use in evals |
|---|---|
| Agents in `.askx/agents` | Yes: the thing under test, found and run as today |
| `--schema` | Yes: gives the `data` that a check reads |
| `askx decide` | Yes, as the judge. **Unsure is never a pass** |
| Budget | Partly. A run and the calls below it share one budget, which an eval could build on. Separate calls each get their own |
| `--json` | Yes: answer, data, model, tokens and cost of each run |
| Audit | To trace a run. Not as the baseline: by default it holds no answers and is deleted after 30 days |
| Council | Not as a judge at first: three members and two rounds are 7 calls for one verdict |
| `serve --chat` | Not in the first version |

**Missing:** the cases file, many cases under one budget, the checks, the baseline and comparison, exit code 10.

**Different from a normal call:** `fallback` is off, or another model could answer and be scored as yours. The model is recorded, because one profile name can mean different models on two machines.

## 5. How far to trust a score

- **Answers vary**, and I found no temperature or seed setting in Askx to steady them. A case that truly passes 8 times in 10 still shows as failing about 1 time in 10 with 3 runs, with nothing changed. Asking 10 more times cuts that false alarm to under 1 in 100, and only changed cases cost extra. A small real change can still be missed.
- **Few cases say little about the whole.** With 16 of 20 independent cases passing, the true rate could be roughly 60% to 90%. If all 20 pass, up to about 14% of similar inputs could still fail. More runs of the same cases do not fix this; more cases do.
- **So Askx should print counts and changed cases**, with no percentage and no "significantly better".
- **A judge is a model too.** It can be wrong the same way every time, and repeats will not show it. With a text profile as judge the probabilities are not calibrated, which `askx decide --json` says. Before relying on a judge, label about 20 answers by hand and compare.
- **Use the judge last.** If a field or a word settles it, do not ask a model. Its model is recorded too, because a new judge makes the old baseline invalid.
- **Cases go stale.** Tune until these 12 pass and you have fitted 12 cases. Add one each time the agent fails in real use.

## 6. How others do it

From their own documentation, read on 2026-12-30. None was run.

| Tool | Workflow | Worth taking | Different here |
|---|---|---|---|
| [promptfoo](https://www.promptfoo.dev/docs/configuration/guide/) | YAML lists prompts, providers and tests; `promptfoo eval` runs the combinations, `promptfoo view` opens a [browser page](https://www.promptfoo.dev/docs/usage/command-line/). [Checks](https://www.promptfoo.dev/docs/configuration/expected-outputs/) go from exact text to your own code and a model with a rubric | Cases as plain YAML; its own exit code (100) for failed tests | It [caches replies](https://www.promptfoo.dev/docs/configuration/caching/) by default. An Askx eval would always ask again |
| [Inspect](https://inspect.aisi.org.uk/) | A task in Python: a dataset, a solver that answers, a [scorer](https://inspect.aisi.org.uk/scorers.html). `inspect eval` runs it, `inspect view` shows the logs. [Repeats](https://inspect.aisi.org.uk/tasks.html) are called epochs | Reports a standard error; sandboxes for agents; [ignores setup scripts in a data file](https://inspect.aisi.org.uk/datasets.html) unless you opt in | Tasks are Python. Askx would need only a file |
| [Claude Code plugin evals](https://code.claude.com/docs/en/plugin-evals) | A folder per case with a prompt and graders; `claude plugin eval` scores each case, and can also run it without the plugin | 3 runs by default; a cost ceiling; asks before trusting a folder | The baseline is "no plugin". Here it is your last version |

Who started evals, and how, is in [evals-background.md](evals-background.md).

**What Askx could do better than a plain copy of these.** Parts of this exist elsewhere; I have not checked every tool.

1. **Do not cry wolf.** Ask again before saying "worse" (first version).
2. **Start from answers, not rules.** Show real answers, you mark each good or bad, and that becomes the case. People often learn what they want by reading answers (next step).
3. **Check the judge against you.** The same marks tell you "the judge agrees with you on 17 of 20", before you trust it (next step).
4. **Test the thing you run.** The same agent file, profile and budget as your daily call, not a copy of the prompt in a test tool (first version).

## 7. The smallest first version

**In:**
- `askx eval NAME` with `--save`, `--runs`, `--case`, `-p`, `--budget` and `--json`, and `askx eval show`
- one YAML file per agent, the four checks, one baseline, and asking changed cases again
- text agents that run with `tools: none`, and decision agents, so a judge can be tested too; others are refused with the reason

**Waits:**
- **Agents that use tools.** Each run needs a fresh copy of a folder, or run 2 sees what run 1 changed. Askx is not a sandbox, and a paid tool would be paid for in every run.
- **Commands as checks**, and then only when you allow them on the command line.
- **Marking answers good or bad**, and checking the judge against those marks. First in line after this version.
- A page for reading answers, images and video, conversations of several turns.

**A nightly eval** needs nothing extra: cron or CI runs `askx eval triage` and reads the exit code. Later the Scheduled Agents page, built separately, could start one and list the result. It should start the eval directly: a scheduled agent asks before most commands, nobody is there at night, and the extra level of calls can hit the limit of 3. This is an idea, not agreed with that work.

**When.** Askx is maintenance only until 2027-01-20. Building needs the owner's approval, either as an exception or after that date.
