# Native Devin backend (`style: devin`)

`askx` can drive Devin's own model backend **in-process** — no `devin` child
process, no per-turn CLI spawn, no OAuth round-trip. ToolNexus still owns the
loop, the tool registry and every policy hook, so **builtin tools, MCP servers,
agent skills, custom functions and A2A all behave exactly as they do on any
other backend**.

```sh
askx --style devin "rename Foo to Bar in src/foo.go"
askx --style devin -m swe-2-1-medium --stream-json "explain this diff" -f diff.patch
```

Make it the default for a profile:

```sh
askx profile edit devin-cli-grpc --model swe-2-1-medium
```

## Precedence: native first, ACP as the net

Use `style: devin` (native) as the default and `style: acp --preset devin` as the
fallback. They are not equivalents:

- **native** is the only path where *askx* runs the tools, so `--with-mcp`,
  `--skills-dir`, `--disable-tool`, the permission hooks, the audit log and the
  voice/budget meters all apply, and tool calling is the most reliable of the
  three paths.
- **ACP** survives a Devin update with no work from us (ACP is a contract and the
  CLI updates itself), and the CLI owns login/refresh. But the tools are offered
  to Devin as text through the `<openai_request>` contract, so Devin's own agent
  sometimes answers from its own toolset instead of calling ours. How often
  depends on the model. Measured on 2026-12-08 with a stdio MCP tool and a
  skill, 5 runs each:

  | model | path | MCP tool | skill |
  |---|---|---|---|
  | `gpt-6-sol-medium` | native | 5/5 | 5/5 |
  | `gpt-6-sol-medium` | ACP | 5/5 | 5/5 |
  | `swe-2-1-medium` | native | 5/5 | 4/5 |
  | `swe-2-1-medium` | ACP | 4/5 (another sample: 5/10) | 5/5 (another: 3/4) |

  With a strong instruction-following model such as Sol, ACP tool use held in
  every run; with the free `swe-2-1-medium` it is best-effort.

Three seeded profiles, in precedence order:

| profile | style | role |
|---|---|---|
| `devin-cli-grpc` | `devin` | **default.** Native wire; askx owns tools, policy and audit. `fallback: [devin-cli-acp]` |
| `devin-cli-acp` | `acp` + preset `devin` | Update-proof fallback. askx still offers its tools through the `<openai_request>` contract, but Devin's agent sometimes answers from its own toolset instead — tool use depends on the model (reliable with Sol, best-effort with `swe-2-1-medium`) |
| `devin-cli` | `cli` + preset `devin` | One-shot `devin -p`. Devin runs its own tools; last resort, no streaming |

Any generation failure falls through the chain (not policy denials), and a
missing or expired credential is treated as a chain failure too, so an expired
key degrades to ACP instead of stopping the run.

```sh
askx -p devin-cli-grpc "rename Foo to Bar"   # native, falls back on wire/auth errors
askx -p devin-cli-acp  "rename Foo to Bar"   # straight to ACP
askx -p devin-cli      "rename Foo to Bar"   # straight to the CLI
askx doctor --live                            # opt-in live probe of style devin
askx models devin-cli-grpc                    # model ids for the profile
```

## Why it is different from `style: cli --preset devin`

| | `style: cli` (preset devin) | `style: devin` (native) |
|---|---|---|
| transport | spawns `devin -p` per call | Connect RPC over HTTPS, in-process |
| streaming | no | yes (`--stream`, `--stream-json`) |
| tools | Devin's own tools | **ToolNexus** tools: builtins, MCP, skills |
| startup cost | ~1–3 s per call | one HTTP request |
| failures | parse the CLI's stdout | typed provider errors → retry tiers |

Because the tool loop is ToolNexus's, `--with-mcp`, `--skills-dir`,
`--disable-tool`, permissions, budgets, audit and `--schema` repair all work
unchanged.

## Credentials

The client reads the same file `devin /login` writes:

```
~/.local/share/devin/credentials.toml   → windsurf_api_key, api_server_url
~/.config/devin/credentials.toml        (fallback)
```

Resolution order for the key: profile `token` / `key_env` → `WINDSURF_API_KEY`
→ that file. Endpoint: `WINDSURF_API_SERVER_URL` → an explicit `base_url`
(ignored when it looks OpenAI-shaped, i.e. ends in `/v1`) → `api_server_url`
from the file → `server.codeium.com`.

| env var | meaning |
|---|---|
| `WINDSURF_API_KEY` | credential override |
| `WINDSURF_API_SERVER_URL` | endpoint override |
| `DEVIN_MODEL` | default model when the profile has none |
| `DEVIN_CLI_VERSION` | value sent as the client version (default `3000.16.16`) |
| `DEVIN_CREDENTIALS` | explicit credentials.toml path |

If calls start returning `permission_denied` / `unauthenticated`, the stored key
expired — run `devin auth` once.

## Models

Any id from `devin models` (or `askx models devin-cli-grpc`), e.g.
`gpt-6-sol-medium` (used when a profile sets no model), `swe-2-1-medium` (the
seeded profiles' model, free), `swe-2-1-high`. Router-only ids such as `adaptive` need
provider keys on the account and otherwise return
`permission_denied: no API providers are available`.

## Wire contract

Connect RPC + protobuf at
`POST /exa.api_server_pb.ApiServerService/GetChatMessage` (server-streaming
envelopes). Auth rides in `Metadata.api_key`, not a header. Tools go out on
field 10, tool calls come back on field 6, tool results return as message
source 4 + field 7.

Full field tables and the reverse-engineering method:
`devinfinder/devin-direct-api.md`. `internal/askx/devin.go` keeps the field
numbers in one place — update both together.

## Limits

- Every call is a real model call on the user's Devin account (same quota as the CLI).
- Unofficial API: field numbers were reverse-engineered from CLI `3000.16.16`.
  Pin `DEVIN_CLI_VERSION` and re-verify after CLI upgrades.
- `TestDevinLive` is the only network test; opt in with `ASKX_DEVIN_LIVE=1`.

See also docs/PROFILES.md for style names, soul files and coretools (freehand harness).
