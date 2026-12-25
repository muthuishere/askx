---
title: Pick, rank and filter
description: askx decide --pick chooses one option, --rank puts items in order and --filter keeps the items that pass. What each takes, prints and costs.
---

The other three forms of `askx decide`: choose one, put in order, keep what passes. The prompt is still the question.

## The three forms

- **`--pick A,B`** takes 2 to 255 distinct options and prints one. An option that is a file in the working directory stands for what is in the file; any other name stands for itself. An option is judged by its text, so name files or write each option as a phrase: a bare label such as `a` gives the classifier only the label. A pick is *sure* when its confidence is 0.6 or more and its probabilities are not flat. If it is not, askx prints `unsure`, exits 9 and keeps the best guess in `data.pick`.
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

An option or an item can also be an image, audio, a video or a PDF: see [Images, audio, video and PDFs](/askx/decide-media/).

## Cost and limits

Each item of a ranking or a filter is a question to the classifier. At most 16 questions are in flight at once, each answer is counted in the budget as it arrives, and a spent budget stops the rest (exit 4). Questions already in flight are still counted, so a call can pass its limit by at most 16 questions. One question that fails fails the call (exit 1), and the message names the item by its number. See [Budget and cost](/askx/budget/).

## What was checked

The commands on this page were run on 2026-12-19 against a local mock server on a text profile, not a live provider and not a classifier backend, so the replies shown are examples. These Go tests passed the same day: `TestS3_Decide_APickThatIsNotSureIsExit9ButKeepsItsBestGuess`, `TestS3_Decide_FilterKeepsTheItemsThatAreYesAndNothingUnsure` and `TestS3_Decide_AtMost16QuestionsAreInFlight`.
