---
title: Budget and cost
description: How a run is limited in tokens and optionally in USD, how the ledger shares one budget across nested calls, how unmetered backends are estimated, and where a price comes from.
---

Every run has a budget in tokens: 1,000,000 by default, covering every call nested in it. A limit in USD is optional and off by default. A token count does not move when a provider changes its prices, so tokens come first. askx ships no price table: you give it prices, or a hook that looks them up, and askx does the arithmetic.

## Set a limit

```bash
askx --budget 200k "..."       # tokens: a number, or one with k or m
askx --budget '$0.50' "..."    # USD: a leading $
askx --budget none "..."       # no limit at all, tokens and USD
askx config set budget.tokens 2m
askx config set budget.usd 10
```

A flag sets the one limit it names and leaves the other as the config has it; `none` clears both. A limit is unlimited only when set to `none` explicitly.

| Where | How | Effect |
|---|---|---|
| one call | `--budget N` | replaces the config's limit; inside a run it can only lower ([Composition](/askx/composition/)) |
| an agent | `budget: {tokens: 50k}` in the agent file | may lower the limit, never raise it |
| a profile | `budget: {tokens: 200k}` or `{usd: 1}`, or `--budget` of `askx profile add` | may lower it, never raise it |
| everything | `budget.tokens` and `budget.usd` in `askx.yaml` | the budget of a run at the top |

A profile's budget against the config's is the lower of the two, and a flag overrides both (inside a run, a flag can only lower). The share an agent or a profile gives a child counts what that child and the calls it starts spend, not the whole run.

## What is counted

| Backend | Tokens |
|---|---|
| a provider that reports usage | the counts it reports. `usage.in` includes the cached part, `usage.cached` is the cache-read part, and `usage.total` is `in + out` |
| one that reports none: agent CLIs, ACP agents and the `devin` provider | estimated, and marked `estimated` |
| an image or video generation | the provider's count when it gave one, else the profile's `cost` times the units, marked `estimated`, else 0 with a warning in the audit record ([Images and video](/askx/media/)) |

A decision call and each [guard](/askx/policy/#the-guard) check count too.

An estimate is `ceil(bytes / 4)` of everything the turn sent plus everything it received, and a backend is never counted as zero. A run is stopped by an estimate as it is by a count. It is a floor: the framing an adapter wraps around a request, and the prompt a harness adds, are not counted, and when an external CLI runs its own tool turns askx sees only the prompt and the final answer, so the estimate can undercount heavily.

```json
{"status":"ok","answer":"hello from a stand-in command line agent","usage":{"in":1633,"out":10,"cached":0,"total":1643,"estimated":true},"usd":0,"usd_source":"none"}
```

```text
run a0c8835aec59ddb1  1 call  ~1,643 tokens  usd -
ebaf03ae46720cd5  agentcli  text  ok(0)  3ms  ~1,643 tokens  usd -
```

(The `--json` result of a stand-in command line agent, cut to the fields that matter; the profile had no price.) A `~` marks a count that is an estimate, and `usd -` marks a call that nothing priced, which is not a cost of zero.

## The ledger

One file holds the count for a run and everything nested in it: `$ASKX_HOME/runs/RUN_ID.ledger`, JSONL, appended to. The top run writes the limits as the first line, and each call appends a line when it finishes an LLM turn, a media generation or a decision:

```text
{"limits":{"tokens":1000000,"usd":null}}
{"ts":"2026-12-19T09:13:03Z","call":"877f82fa6aad72c3","parent":"","tokens":230,"usd":0.00105,"estimated":false}
{"ts":"2026-12-19T09:13:03Z","call":"d59265a20dbd3b9e","parent":"877f82fa6aad72c3","tokens":66,"usd":0.00027,"estimated":false}
```

`null` is no limit. The total is the sum of the lines, taken under a lock and checked before each turn and each generation. A call that cannot create, lock or write the ledger does not run unmetered: it stops with exit 5 before the model is asked. Nothing deletes a ledger when a run ends, because a child or a run resumed after an approval may still write to it; a run that starts deletes those that nothing has written to for `audit.keep_days` days (30).

## When a limit is reached

Reaching a limit stops the run with exit 4 and status `incomplete`. The total is checked before each turn, so a total already at the limit leaves no room for another, and after it: a turn that ends over the limit stops the run before its tools run.

```text
$ askx --budget 500 "list the files"
askx: token budget 500 used up: 650 tokens spent over 1 turn(s)
$ echo $?
4
```

What was spent is kept: `usage` in the result (`askx --json`), the line in the ledger and the audit record, which shows `incomplete(4)`. `answer` is empty. The same exit code covers three other limits:

| Limit | Message |
|---|---|
| USD | `USD budget $0.0001 used up: $0.0026 spent` |
| depth | `depth limit reached: ...`, see [Composition](/askx/composition/) |
| turns | `stopped by limit maxTurns before an answer`: 10 turns of the tool loop, a limit of the tool loop that askx does not set. The run keeps the calls it made |

A generation is different. There must be room before one starts, and one that ends over a limit is delivered (written to `-o`, or handed to the model) and stops the run with exit 4, because throwing away a file that was paid for would be paying twice.

## USD

A USD limit needs a price for the profile the call uses, and for every profile of its `fallback` chain. Without one the call is exit 3 before the first turn, even where the provider would report a cost on the reply:

```text
$ askx -p free --budget '$0.50' "hi"
askx: profile "free" has no price, and a USD budget needs one: set profiles.free.price, default_price or price_hook (or use a token budget)
```

Nothing is counted as free, and a rate of zero is not a price. To run a free local model, run without a USD limit.

The rate for a call comes from the first of these that has one:

| Order | Source | `usd_source` |
|---|---|---|
| 1 | the cost the provider reported for that call, used as it is | `reported` |
| 2 | the price hook, through its cache | `hook` |
| 3 | the profile's `price` | `profile` |
| 4 | `default_price` in `askx.yaml` (ships as zeros, so it prices nothing until you set it) | `default` |
| | none of them | `none`, with `usd: 0` |

A reported cost is read from the reply of a call that is not streamed, on the OpenAI wire (the `usage.cost` field some gateways add). A streamed call and the Anthropic wire show askx no cost, so they are priced from rates. A call that mixes sources has the `usd_source` of the last turn that was priced, and `usd` is the sum.

A turn costs `(in - cached) x in-rate + cached x cached-rate + out x out-rate`, per 1M tokens. `cached` defaults to the `in` rate, and cache writes count as input. Image and video use `unit`, USD per image or per second.

```yaml
profiles:
  claude: {does: text, provider: anthropic, model: MODEL_ID, key_env: ANTHROPIC_API_KEY, price: {in: 3, out: 15, cached: 0.3}}
  fal:    {does: image, provider: fal, model: MODEL_ID, key_env: FAL_API_KEY, price: {unit: 0.04}, cost: 5k}
default_price: {in: 3, out: 15}      # for a profile with no price of its own
```

The numbers are examples. The same from the command line: `askx profile add claude ... --price in=3,out=15,cached=0.3`, `askx profile add fal ... --price unit=0.04`, `askx config set default_price '{in: 3, out: 15}'`. With a profile that has `price: {in: 3, out: 15, cached: 0.3}` and a call that used 1,000 tokens in, 400 of them cached, and 200 out, a scripted endpoint gave (cut to the fields that matter):

```json
{"status":"ok","usage":{"in":1000,"out":200,"cached":400,"total":1200,"estimated":false},"usd":0.00492,"usd_source":"profile"}
```

## The price hook

A hook is any program you write that answers "what does this model cost". Set it once, in the global config only: an agent or a project file cannot set it.

```bash
askx config set price_hook ~/.config/askx/price.sh
askx config set price_ttl 24h
```

| | |
|---|---|
| Path | an absolute path, or one that starts with `~/`. It is run as given and never looked up on `PATH`; any other value is exit 3 when the config is read |
| Input | one JSON object on stdin: `{"provider","model","does","profile","url"}`, where `url` is the profile's `url` as written |
| Output | one JSON object on stdout, at most 64 KB: `{"in","out","cached"}` for text and decision models (`in` and `out` required), or `{"unit"}` for image and video. All numbers, not negative |
| Limits | 5 seconds; a clean environment plus `PATH` and `HOME` |

```bash
#!/bin/sh
# ~/.config/askx/price.sh: an example, with example numbers
req=$(cat)
case "$req" in
  *'"does":"image"'*|*'"does":"video"'*) echo '{"unit":0.04}' ;;
  *) echo '{"in":2,"out":10,"cached":0.2}' ;;
esac
```

An answer is cached per provider, model and type in `$ASKX_HOME/cache/prices.json` for `price_ttl` (24 hours by default), so the hook runs once per model and not once per call. An answer of all zeros is cached and is not a price, so the next step applies. When the hook fails (an error, the timeout, bad output), askx uses the last cached answer if there is one, and otherwise falls through to the profile's price. The failure is not cached, so the next call asks again and can wait up to the timeout, and it is written to the audit record:

```text
   warning price hook failed (exit status 1: oops)
```

In a Go program, `askx.Price(func(Model) (Rates, bool))` does the same in place of the hook, with the same cache, and `false` falls through to the profile's price ([Library](/askx/library/)).

## See where a price came from

`askx config price` prints one JSON object: `hook` (the configured path, or an empty string), `ttl`, `cache` (one entry for each cached answer: `provider`, `model`, `does`, `rates`, `fetched_at`, `expires_at`, `fresh`), `profiles` (one row for each profile: the `source` of its price, `hook`, `profile`, `default` or `none`, and the `rates` a call would be charged at) and, when the hook failed for a model, `warnings`. A model with no fresh answer is asked of the hook, as a call would be. `askx config price --refresh` clears the cache first.

```bash
askx config price | jq -c '.profiles[] | select(.profile == "local")'
# {"profile":"local","does":"text","provider":"openai","model":"qwen3:4b","source":"hook","rates":{"in":2,"out":10,"cached":0.2}}   (example values)
```

Checked on 2026-12-19 with the binary built from this repository against a scripted model endpoint and a local price hook: the stop and its kept usage, the estimate of a stand-in command line agent, the price order, the hook, its failure and its cache, and `askx config price`. No hosted provider was called. Tests: `TestS8_Budget_*`, `TestS8_Estimate_*`, `TestS8_Hook_*`, `TestS8_Price_*`, `TestS8_Ledger_*`, `TestS8_ConfigPrice_*`, `TestS8_Media_*`.
