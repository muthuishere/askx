# The Devin providers

askx reaches Devin three ways. All three are profiles of `does: text` in `askx.yaml`; they differ
in who runs the tools.

| `provider` | How it runs | Who runs the tools |
|---|---|---|
| `devin` | Devin's own model backend, called in-process over HTTPS | askx (builtins, MCP, skills, policy, audit, `--schema` repair all apply) |
| `devin-acp` | the `devin` CLI as an ACP agent | the CLI offers its own tools; askx starts it in `bypass` and keeps its policy for the tools it hosts (spec section 9) |
| `devin-cli` | the `devin` CLI, one call per run | the CLI runs its own tools |

`askx init` writes a profile for each one it can use, named after the provider. A call goes to the
default text profile, or to the one named with `-p`:

```sh
askx -p devin "rename Foo to Bar in src/foo.go"
askx -p devin --stream "explain this diff" -f diff.patch
```

A profile that falls back to the ACP agent when the native call fails (a wire or auth error; a
policy denial never falls through):

```yaml
profiles:
  devin:
    does: text
    provider: devin
    model: swe-2-1-medium
    fallback: [devin-acp]
  devin-acp:
    does: text
    provider: devin-acp
```

With the native provider askx owns the tool loop, so a tool call is held to the same policy,
budget and audit record as on any other backend. The ACP and CLI providers hand the loop to the
Devin CLI; askx still counts their tokens as an estimate (spec section 8) and records the call.

## Credentials

The native client reads the file `devin /login` writes:

```
~/.local/share/devin/credentials.toml   (windsurf_api_key, api_server_url)
~/.config/devin/credentials.toml        (fallback)
```

The key is taken from the profile's `key_env`, then `WINDSURF_API_KEY`, then that file. The
endpoint is `WINDSURF_API_SERVER_URL`, then the profile's `url` when one is set, then
`api_server_url` from the file, then `server.codeium.com`.

| Variable | Meaning |
|---|---|
| `WINDSURF_API_KEY` | credential override |
| `WINDSURF_API_SERVER_URL` | endpoint override |
| `DEVIN_MODEL` | model used when the profile names none |
| `DEVIN_CLI_VERSION` | the client version the native provider sends |
| `DEVIN_CREDENTIALS` | the path of a credentials.toml to use instead |

If calls start failing with `permission_denied` or `unauthenticated`, the stored key has expired:
run `devin auth` once. `askx doctor` reports a missing credential without calling the provider.

## Models

`askx profile models devin` lists the ids the account can use, for example `swe-2-1-medium` and
`gpt-6-sol-medium`. Router-only ids such as `adaptive` need provider keys on the account and
otherwise return `permission_denied: no API providers are available`.

## Wire contract

Connect RPC and protobuf at `POST /exa.api_server_pb.ApiServerService/GetChatMessage`, as a
server-streaming call. The key travels in `Metadata.api_key`, not in a header. Tools go out on
field 10, tool calls come back on field 6, and tool results return as message source 4 and field 7.
`internal/askx/devin.go` keeps the field numbers in one place.

## Limits

- Every call is a real model call on the user's Devin account, against the same quota as the CLI.
- The API is not a documented one: the field numbers were read from CLI `3000.16.16`. Set
  `DEVIN_CLI_VERSION` and check again after the CLI is upgraded.
- `TestDevinLive` is the only test that uses the network, and it runs only with
  `ASKX_DEVIN_LIVE=1`.
