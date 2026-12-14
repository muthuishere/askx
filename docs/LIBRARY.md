# Programmatic use (Go library) versus the CLI

The CLI and the library share the profile resolution, input building (`-f`, `--attach`, in-memory media), harness selection, backends,
policy, audit and session store. Two run paths exist inside `internal/askx` (`ask`/`askOneProfile` for the CLI, `executeSingle` for the
library); they call the same helpers (`resolveProfileExt`, `buildInputWithTemplate`, `harnessFor`, adapters), but the sequencing code is duplicated.
That duplication is existing debt, not changed here.

## Public API today (package `github.com/muthuishere/askx`)
| need | API | CLI equivalent |
|---|---|---|
| one request | `Ask(ctx, Request) (*Result, error)`, `AskStream` | `askx "..."`, `--stream-json` |
| profile / model | `Request.Profile`, `Model`, `Style`, `BaseURL` | `-p`, `--model`, `--style` |
| session | `Request.Session` | `--session` |
| role | `Request.Role` (ready-made or roles/NAME.md in the askx home) | `--role`, or the name first |
| harness | `Request.CoreTools` (toolnexus, freehand, codemode, raw, native) | `--coretools` |
| attachments | `Request.Files`, `Request.Attachments` (path, https URL, data: URI, `b64:FILE`), `Request.Media` (`[]MemMedia`, raw bytes) | `-f`, `--attach` |
| structured output | `Request.Schema` -> `Result.Data`, `Result.Answer` | `--schema`, `--json` |
| tools / MCP / skills | `NoTools`, `McpConfig`, `SkillsDirs`, `DisableTools`, `Workdir` | `--no-tools`, `--with-mcp`, `--skills-dir` |
| result details | `Result`: Answer, Data, Profile, Model, Turns, Usage, CostUSD, ToolCalls, Denied, FallbackAttempts, ExitCode | `--full` |
| errors | `ErrConfig`, `ErrUsage`, `ErrIO`, `ErrIncomplete`, `ErrPolicyDenied` (use `errors.Is`) | exit codes 3, 2, 5, 4, 6 |
| config / profiles | `LoadConfig`, `SaveConfig`, `Init`, `Doctor`, `Catalog` | `profile`, `init`, `doctor`, `catalog` |
| sessions | `ListSessions`, `DeleteSession`, `SessionMessages/Rewind/Drop/Branch/Backups/Restore` | `session ...` |
| warm daemon | `StartWarmServer`, `WarmStart/Stop`, `GetWarmStatus` | `warm` |

Streaming is a callback (`StreamEvent`: text, tool_call, tool_result, denied, done, error). Unsupported backends for images return an `ErrConfig`-wrapped error.

## Examples
- Go: `go run ./examples/vision -profile codex-cli -attach ./shot.png "What text is in this image?"` (`examples/vision/main.go`; schema example: `examples/library`).
- Script/CodeMode: `examples/codemode/README.md`. CodeMode is a ToolNexus harness and not an askx API; a CodeMode script reaches askx through the `bash` operation (verified), or you register a ToolNexus custom tool that calls `askx.Ask`.

## Gaps (proposed, not built)
- No `Request.Harness` options beyond the `CoreTools` name (Dir, meter, prune callbacks are fixed defaults).
- No library entry for `profile sync` (CLI only) and no typed attachment struct for URL options (timeout is env-driven: `ASKX_FETCH_TIMEOUT_S`).
- The two run paths could be merged so the CLI is a thin wrapper over `Ask`.
- No shipped ToolNexus custom tool that wraps `askx.Ask` for CodeMode scripts; it is a few lines of host code, not tested here.
