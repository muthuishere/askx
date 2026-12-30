---
title: Structured output
description: Validate the model's answer against a JSON Schema with --schema; the parsed value comes back in data.
---

`--schema FILE|JSON` makes the final answer a JSON value that matches a JSON Schema. Askx tells the model to answer with only that JSON, checks the reply, asks the model to repair a reply that does not match, and puts the parsed value in `data`. The check is the same on every backend.

## Use it

```bash
askx --tools none \
  --schema '{"type":"object","properties":{"prime":{"type":"boolean"},"reason":{"type":"string"}},"required":["prime","reason"]}' \
  "Is 7 a prime number?"
```

```json
{"prime":true,"reason":"7 has exactly two divisors, 1 and 7."}
```

That is an example reply from a mock model. The plain output is the answer as compact JSON, with the keys sorted. With `--json`, `answer` holds that string and `data` holds the parsed value:

```json
{"status":"ok","answer":"{\"prime\":true,\"reason\":\"7 has exactly two divisors, 1 and 7.\"}","data":{"prime":true,"reason":"7 has exactly two divisors, 1 and 7."},"files":[],"type":"text","agent":"","profile":"local","model":"mock-small","session":"","run_id":"dba9a215e46464a6","call_id":"fa9506b0d3912ec1","turns":1,"duration_ms":2,"usage":{"in":131,"out":16,"cached":0,"total":147,"estimated":false},"usd":0,"usd_source":"none","tool_calls":[],"pending":null,"exit_code":0,"files_unsure":[]}
```

Without a schema, `data` is `null`.

## A file or inline JSON

`--schema` takes inline JSON, or the path of a file. A value that starts with `{` is read as JSON; anything else is a path.

```bash
askx --tools none --schema verdict.schema.json "review this diff" -f change.patch
```

```json
{
  "type": "object",
  "properties": {
    "ok": { "type": "boolean" },
    "issues": { "type": "array", "items": { "type": "string" } }
  },
  "required": ["ok"]
}
```

A file that cannot be read, or JSON that does not parse, is exit 3 and nothing is sent. With `-o PATH` the validated JSON is written to the file instead of printed.

## Repair

A reply that is not valid JSON, or does not match the schema, is not returned. A reply wrapped in a single markdown code fence is unwrapped first. If it still does not match, Askx sends the model the validation error, its previous reply and the schema, and asks again, up to twice. Each attempt is another turn: it counts in `turns` and in the budget.

When the reply is still invalid after the second repair, the call is exit 1. The object has `status` `error`, an empty `answer`, `data` `null`, and `error` says what failed:

```text
askx: schema validation failed: validating root: validating /properties/count: type: x has type "string", want "integer"
```

(The reply was a string where the schema asked for an integer; `turns` was 3.)

## Agents with a schema

A `schema` in an agent file makes the agent a typed function: the same shape in `data` every time. It is inline, or a path relative to the agent file.

```markdown
---
does: text
description: Triage a bug report into a severity and a one-line summary
tools: none
schema: triage.schema.json
---
You triage bug reports. Severity is high only when data is lost or a service is down.
```

Next to it, `triage.schema.json`:

```json
{"type":"object","required":["severity","summary"],"properties":{"severity":{"enum":["low","medium","high"]},"summary":{"type":"string"}}}
```

```bash
askx @triage "The export button crashes the app on large files"
```

```json
{"severity":"medium","summary":"The export button crashes the app when the file is large."}
```

A `--schema` on the command line replaces the agent's. Only text agents and decision agents may have a schema, and a decision agent does not use it. A project agent's schema file has to stay below the agent's own directory. See [Agents](/askx/agents/).

## Which calls take a schema

Text calls. A decision (`askx decide`) and an image or video call refuse `--schema` with exit 2: a decision has its own answer, and an image call makes a file. See [Decide](/askx/decide/) and [Images and video](/askx/media/).

## From Go

```go
c, err := askx.New()
if err != nil {
	log.Fatal(err)
}
res, err := c.Ask(ctx, "Is 7 a prime number?",
	askx.Schema(`{"type":"object","properties":{"prime":{"type":"boolean"}},"required":["prime"]}`))
if err != nil {
	log.Fatal(err) // a reply that never matched is exit 1: the error says why
}
fmt.Println(res.Data) // the parsed value; a JSON object arrives as map[string]any
```

`askx.Schema` takes what `--schema` takes: inline JSON or a file path. `res.Answer` is the compact JSON string. See [Go library](/askx/library/).

## What was checked

The commands on this page were run on 2026-12-19 against a local mock server, not a live provider; the replies are the mock's, and so is the invalid one. These Go tests passed the same day: `TestS16_0_Schema_ValidAnswerIsUnwrappedAndParsedIntoData`, `TestS16_0_Schema_AnInvalidAnswerIsRepairedOrFails`, `TestS5_Agent_ASchemaMakesItATypedFunction`, `TestS5_Agent_ASchemaFileIsReadFromTheAgentsOwnDirectory` and `TestS16_13_Library_ASchemaFillsData`.
