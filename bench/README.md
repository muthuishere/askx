# askx benchmark workflow

Engineering test, not marketing. Free model only (Devin `swe-2-1-medium`), 3 runs per case, a fresh `ASKX_HOME` and work dir per run set.

```sh
go build -o askx ./cmd/askx
node bench/bench.mjs --runs 3 --askx ./askx --out bench/results.json
```

## What it measures
- **modes**: standard (toolnexus), Freehand, CodeMode on two tasks: a bash task (`cat secret.txt`) and an MCP tool call (`magic_number` = 7342). Wall time (ms), success (expected string in the answer), tool calls (from `askx --full`).
- **continuity**: plant a fact on session `benchN` with the native Devin profile, recall it through `codex-cli`, Devin+Freehand, Devin+CodeMode on the same session ID.
- **comparators**: the same bash task on `claude -p`, `codex exec`, `opencode run`, whichever are installed.
- **setup**: `askx init` is the single setup command; the list of auto-discovered profiles is in the results file.

## Rules for reading the numbers
- Tokens and cost are `n/a` when the tool does not expose them. askx did not report tokens for the Devin native backend in these runs. Nothing is recorded as 0.
- CodeMode tool-call counts are not comparable: ToolNexus #273 (inner calls emit no tool metric), and the REPL call itself counts.
- Comparators run on their own default model and agent loop. Wall time and success are indicative only, never a model-for-model comparison.
- Not run (not installed here): pi, acpx, aider, gemini.

## Results (2026-12-08, raw data in results-2026-12-08.json)

| case | success | median ms | median tool calls | median tokens |
|---|---|---|---|---|
 /  modes / askx:std / bash-file | 3/3 | 6328 | 1 | n/a |
 /  modes / askx:std / mcp-tool | 3/3 | 3537 | 1 | n/a |
 /  modes / askx:fh / bash-file | 3/3 | 4509 | 1 | n/a |
 /  modes / askx:fh / mcp-tool | 3/3 | 4416 | 1 | n/a |
 /  modes / askx:cm / bash-file | 3/3 | 3607 | 2 | n/a |
 /  modes / askx:cm / mcp-tool | 3/3 | 4584 | 2 | n/a |
 /  continuity / askx:std->cx / recall | 3/3 | 6607 | n/a | n/a |
 /  continuity / askx:std->fh / recall | 3/3 | 2700 | n/a | n/a |
 /  continuity / askx:std->cm / recall | 3/3 | 2357 | n/a | n/a |
 /  comparators / claude / bash-file | 3/3 | 6861 | n/a | n/a |
 /  comparators / codex / bash-file | 3/3 | 11526 | n/a | n/a |
 /  comparators / opencode / bash-file | 0/3 | 5555 | n/a | n/a |
- opencode scored 0/3 in the harness but returned `otter-91` when run by hand in a scratch directory (twice). Cause not established; treat the opencode row as unreliable.
- Single machine, one day, small N; differences of a second or two are noise.
