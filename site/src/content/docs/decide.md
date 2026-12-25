---
title: "Decide: yes, no or unsure"
description: askx decide answers a question with yes, no or unsure, picks one option, ranks items or filters a list, and reports the answer in the exit code.
---

`askx decide` is for the places where a script needs a decision rather than a paragraph. It answers `yes`, `no` or `unsure` and sets the exit code to match, so an answer that is not sure is never taken for a no, or for an error. It can also pick one option, put items in order, or keep the items that pass, and it can look at images, audio, video and PDFs as well as text.

| Page | What it covers |
|---|---|
| This page | yes, no or unsure; the exit codes; the bands |
| [Pick, rank and filter](/askx/decide-lists/) | one of several options, an order, the items that pass |
| [Images, audio, video and PDFs](/askx/decide-media/) | the same questions about files that are not text |
| [Decision profiles](/askx/decide-profiles/) | the classifier behind the answer, its key, and a text model as the fallback |

## The four forms

```bash
askx decide "does this log show a failure?" -f ci.log            # yes, no or unsure
askx decide "is the chart going up?" -f chart.png                # the same, about an image
askx decide "which fix is safest?" --pick a.patch,b.patch        # one of the options
askx decide "order by urgency" --rank bug1,bug2,bug3             # the items, best fit first
cat items.txt | askx decide "is this about billing?" --filter    # the items that are yes
```

The prompt is the question. `-f` files and piped text are what it is about; with `--filter` they are the items, one per line (blank lines are skipped). With no prompt words, piped text is the question.

## Yes, no or unsure

A yes or no is a probability that the statement is true. It is banded, and both ends of each band are inclusive:

| Answer | Exit code | The probability is |
|---|---|---|
| `yes` | 0 | 0.8 or more |
| `no` | 8 | 0.2 or less |
| `unsure` | 9 | in between |

```bash
askx decide "does this log show a failure?" -f ci.log
```

```text
yes
```

That is the answer word on stdout and exit 0 (an example from a mock model). `if askx decide ...; then` is true only for yes: no, unsure and a failed call all take the else branch, and the exit code says which:

```bash
askx decide "does this log show a failure?" -f ci.log > /dev/null
case $? in
  0) echo "failure" ;;
  8) echo "no failure" ;;
  9) echo "not sure: read the log" ;;
  *) echo "the call itself failed" ;;
esac
```

The other exit codes keep their usual meaning: 1 model or endpoint failure, 2 bad flags or no input, 3 config or profile problem, 4 a limit stopped the run, 5 reading failed ([CLI and exit codes](/askx/reference/)).

## What decide refuses

These are exit 2, before anything is sent:

- A file that is not text and not an image, audio, video or PDF type Askx knows. A file of those types that the profile cannot take is exit 3: [Images, audio, video and PDFs](/askx/decide-media/).
- `--session`, `--schema` and `--system`: a decision has no conversation, answer shape or system prompt of its own. A decision agent's body is its role.
- More than one of `--pick`, `--rank` and `--filter`; fewer than two distinct options or items for `--pick` or `--rank`; `--filter` with no prompt or with no items; no question at all.
- `askx decide @NAME` where the agent does not do `decision`.

`--tools` and `--approve` are accepted and do nothing, because a decision has no tools. `-o PATH` writes the printed answer to a file, and `--stream` ends with one `done` line.

## A decision agent

An agent that does `decision` carries the question's role in its body. It is called by name, with or without `decide`:

```markdown
---
does: decision
description: Decide whether a CI log shows a real failure
---
You read CI logs. A failure is a test, build or deploy step that ended with an error. A warning is not a failure.
```

```bash
askx @ci-judge "does this log show a real failure?" -f ci.log
askx decide --pick a.patch,b.patch @ci-judge "which fix is safest?"
```

The exit codes are the same. A text agent is refused (exit 2), and a decision agent's own `profile:` must be a decision profile. A `schema` in a decision agent is not used, and the audit record says so. See [Agents](/askx/agents/).

## The bands

The bands are `decide.yes` and `decide.no` in `askx.yaml`, 0.8 and 0.2 unless you change them:

```bash
askx config set decide.yes 0.9
askx config set decide.no 0.1
```

They must satisfy `0 <= no < yes <= 1`; a value that breaks that is exit 3 and nothing is written. The bands apply to a decision profile and a text profile alike. The 0.6 a pick needs to be sure is not a setting.

## From Go

```go
res, err := c.Decide(ctx, "does this log show a failure?", askx.File("ci.log"))
if err != nil {
	log.Fatal(err)
}
switch res.ExitCode {
case askx.ExitOK: // yes
case askx.ExitNo:
case askx.ExitUnsure:
}
```

A no and an unsure are answers, not errors: `Decide` returns the result with a nil error, and `ExitCode` says which. `askx.Pick(...)`, `askx.Rank(...)` and `askx.Filter()` select the other forms, and `Decide` refuses `Session`, `Schema` and `System` as the command does. `Attach` and `Media` give it [an image, audio, a video or a PDF](/askx/decide-media/#from-go). See [Go library](/askx/library/).

## What was checked

The commands on this page were run on 2026-12-19 against a local mock server on a text profile, not a live provider and not a classifier backend, so the replies and probabilities shown are examples and none of them are calibrated. These Go tests passed the same day: `TestS3_Decide_ExitCodesFollowTheBandsAndBothEndsAreInclusive`, and `TestS3_Decide_FlagsThatDoNotApplyAreRefusedAndToolsAreIgnored`.
