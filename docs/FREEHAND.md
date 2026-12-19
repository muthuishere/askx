# FreeHand and askx

[FreeHand](https://microsoft.github.io/FreeHand/) is a harness from Microsoft Research: a short
prompt, a shell tool, and a way for the model to prune its own history. askx meets it in two
places, and they differ in who runs the tools.

| | What it is | Who runs the tools |
|---|---|---|
| `--tools freehand` | the Freehand harness of ToolNexus, over any text profile | askx: policy, approval, budget and audit apply to every call |
| `provider: freehand-acp`, `freehand-cli` | the `freehand` program as the backend | the program |

## The harness: `--tools freehand`

```sh
askx --tools freehand "find the largest file under src and tell me its size"
```

The model gets a `bash` tool with a timeout it sets itself, and a `history` tool that replaces
old tool results with stubs when it no longer needs them. The other builtins, the profile's MCP
servers and skills stay. The mode can be set for one call (`--tools`), for an agent or a profile
(`tools: freehand`) or for everything (`tools: freehand` in `askx.yaml`); the flag wins, then the
agent, then the profile, then the file.

`bash` is an ordinary tool of the run, so the deny list, the workdir rules, the approval mode,
the budget and the audit record cover it the way they cover the standard tools
(`askx help permissions`).

## The program as a backend: `freehand-acp`, `freehand-cli`

```yaml
profiles:
  fh:  {does: text, provider: freehand-acp}
  fh1: {does: text, provider: freehand-cli}
```

- `freehand-acp` starts `freehand acp` (ACP v1) and keeps it warm for a session of `askx serve`.
  askx keeps the profile, the budget, schema validation, sessions and streaming.
- `freehand-cli` runs `freehand -p "PROMPT"` once per call and takes the final summary from
  stdout. A one-shot CLI profile cannot stream (exit 3).

`askx init` writes a `freehand-acp` profile when `freehand` is on the PATH, and `askx doctor`
checks that the command is there.

## The tradeoff

With the program as the backend, **askx's tool policy does not see the tool calls.** FreeHand
runs its shell itself, so the deny list, workdir confinement and approval modes cover only the
tools askx runs. An ACP profile runs its session in bypass, and the audit record says
`bypass (acp)`. The tokens of a call are an estimate, because the program's own tool turns are
not seen, and the estimate can undercount. A shell runs as you, with your files, network and
credentials.

So choose deliberately:

- `--tools freehand`: the model works freely, and askx keeps the per-tool enforcement.
- `freehand-acp` or `freehand-cli`: FreeHand decides how to work, and askx keeps the interface,
  the budget and the audit record of the call, not the per-tool enforcement.

The shell of the harness is `bash -lc`. ToolNexus marks Windows as unverified for it, and askx
has not run it there.
