---
title: "Decide: yes, no or unsure"
description: askx decide answers a question with yes, no or unsure, picks one option, ranks items or filters a list, and reports the answer in the exit code.
---

`askx decide` is for the places where a script needs a decision rather than a paragraph. It answers `yes`, `no` or `unsure` and sets the exit code to match, so an answer that is not sure is never taken for a no, or for an error. It can also pick one option, put items in order, or keep the items that pass.

## The four forms

```bash
askx decide "does this log show a failure?" -f ci.log            # yes, no or unsure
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

## Pick, rank and filter

- **`--pick A,B`** takes 2 to 255 distinct options and prints one. An option that is a file in the working directory stands for the text of the file; any other name stands for itself. An option is judged by its text, so name files or write each option as a phrase: a bare label such as `a` gives the classifier only the label. A pick is *sure* when its confidence is 0.6 or more and its probabilities are not flat. If it is not, askx prints `unsure`, exits 9 and keeps the best guess in `data.pick`.
- **`--rank A,B`** takes 2 to 1,000 distinct items. Each is rated on a fixed scale of five levels, from "does not fit what the question asks for at all" to "fits it completely", and the items are printed best fit first, one per line. Items with equal scores keep the order you gave. The exit code is 0.
- **`--filter`** needs a prompt, which is the condition each item is checked against, and 1 to 1,000 items. It prints the items that are yes. A no and an unsure are both dropped, and `data.items` says which each was. When none pass it prints nothing and the exit code is still 0.

`--pick` and `--rank` take a comma-separated list, and each may be given more than once. At most one of the three can be used in a call.

```bash
askx decide "which fix is safest?" --pick a.patch,b.patch
askx decide "order by urgency" --rank bug1,bug2,bug3
cat items.txt | askx decide "is this about billing?" --filter
```

```text
b.patch
bug2
bug3
bug1
invoice 4821 is overdue
refund requested for order 77
```

These are replies from a mock model, in the order the commands ran. With `--json` the object of [Output and streaming](/askx/output/) is printed, and `data` holds:

| Form | `data` |
|---|---|
| yes or no | `answer`, `probability`, `calibrated` |
| `--pick` | `pick`, `probability`, `probabilities`, `confidence`, `sure`, `calibrated` |
| `--rank` | `ranking` (a list of `item` and `score`), `calibrated` |
| `--filter` | `kept`, `items` (each with `item`, `probability` and `answer`), `calibrated` |

## What decide refuses

These are exit 2, before anything is sent:

- An image or a PDF, from `-f`, from stdin or as the file that an option names: a decision reads text. See [Attachments](/askx/attachments/).
- `--session`, `--schema` and `--system`: a decision has no conversation, answer shape or system prompt of its own. A decision agent's body is its role.
- More than one of `--pick`, `--rank` and `--filter`; fewer than two distinct options or items for `--pick` or `--rank`; `--filter` with no prompt or with no items; no question at all.
- `askx decide @NAME` where the agent does not do `decision`.

`--tools` and `--approve` are accepted and do nothing, because a decision has no tools. `-o PATH` writes the printed answer to a file, and `--stream` ends with one `done` line.

## Cost and limits

Each item of a ranking or a filter is a question to the classifier. At most 16 questions are in flight at once, each answer is counted in the budget as it arrives, and a spent budget stops the rest (exit 4). Questions already in flight are still counted, so a call can pass its limit by at most 16 questions. One question that fails fails the call (exit 1), and the message names the item by its number. See [Budget and cost](/askx/budget/).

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

## The decision profile

A profile that does `decision` names a classifier backend: `typesafe`, `openrouter`, `cloudflare`, `vercel`, `openai` or `custom`. Its answers are probabilities, calibrated as far as the backend makes them.

```bash
askx profile add gate --does decision --provider typesafe --url https://classifier.example.com/v1 --key-env TYPESAFE_API_KEY
askx config set defaults.decision gate
askx profile test gate
```

The key comes from the process environment by name. A key that is only in a `.env` file is not found: the call is exit 3 and names the variable, before anything is sent. `askx doctor` and `askx profile test` look in the same place. A `custom` profile needs a `url`. `profile test` asks one yes or no question, and an answer of yes, no or unsure counts as working. [Profiles and providers](/askx/profiles/) has the fields.

`askx decide` uses the profile named with `-p`, else the `profile` of a decision agent, else `defaults.decision`. With none of them it is exit 3.

## A text profile as the fallback

`defaults.decision` may name a text profile instead, and so may `-p`:

```bash
askx decide -p local "does this log show a failure?" -f ci.log
```

askx then asks the model for the answer in the shape of the question, through a schema, with no tools: one nested call per question. It works with any text profile, but the probabilities are the model's own numbers, so they are not calibrated, and `data.calibrated` is `false`. The nested call is one level below the decision, so it needs room in `depth` (default 3).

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

A no and an unsure are answers, not errors: `Decide` returns the result with a nil error, and `ExitCode` says which. `askx.Pick(...)`, `askx.Rank(...)` and `askx.Filter()` select the other forms, and `Decide` refuses `Session`, `Schema`, `System`, `Attach` and `Media` as the command does. See [Go library](/askx/library/).

## What was checked

The commands on this page were run on 2026-12-19 against a local mock server on a text profile, not a live provider and not a classifier backend, so the replies and probabilities shown are examples and none of them are calibrated. These Go tests passed the same day: `TestS3_Decide_ExitCodesFollowTheBandsAndBothEndsAreInclusive`, `TestS3_Decide_APickThatIsNotSureIsExit9ButKeepsItsBestGuess`, `TestS3_Decide_FilterKeepsTheItemsThatAreYesAndNothingUnsure`, `TestS3_Decide_ImagesAndPDFsAreRefused`, `TestS3_Decide_AtMost16QuestionsAreInFlight` and `TestS3_Decide_ATextProfileIsTheSchemaFallbackAndSaysItIsNotCalibrated`.
