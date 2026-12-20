# FreeHand and askx

[FreeHand](https://microsoft.github.io/FreeHand/) is a harness from Microsoft Research: a short
prompt, a shell tool, and a context the model edits itself. askx meets it in two
places, and they differ in who runs the tools.

| | What it is | Who runs the tools |
|---|---|---|
| `--tools freehand` | the Freehand harness of ToolNexus, over any text profile: `bash` only, and the model edits its own context file | askx: policy, approval, budget and audit apply to every call |
| `provider: freehand-acp`, `freehand-cli` | the `freehand` program as the backend | the program |

## The harness: `--tools freehand`

```sh
askx --tools freehand "find the largest file under src and tell me its size"
```

This is FreeHand as it was designed. The model gets one tool, `bash`, with a timeout it sets
itself, for running commands, writing scripts and reading files, and FreeHand's own prompt.

Its context is a file, `transcript.json`, that ToolNexus writes after every turn. The model can
edit it with `bash` to drop or shorten what it no longer needs, and the edited version is what is
sent next; the session keeps the unedited messages. Without `--session` the file lives in a
private directory that is removed when the call ends. With `--session ID` it is kept under the
session store, so the next call in that session edits the same file; `askx session rewind`,
`drop`, `restore` and `delete` remove it, and the next call starts it again from the session.

Nothing else: no other builtin (`read`, `write`, `edit`, `grep`, ...), no MCP tools, no skill
tool and no `generate_image` or `generate_video`. A profile's `mcp` and `skills` are not loaded
under freehand. The askx skill is one line in the system prompt that tells the model to run
`askx help composition` and `askx agent list` with `bash`, so it can still call other agents.
The mode can be set for one call (`--tools`), for an agent or a profile
(`tools: freehand`) or for everything (`tools: freehand` in `askx.yaml`); the flag wins, then the
agent, then the profile, then the file.

`bash` is an ordinary tool of the run, so the deny list, the approval mode, the budget and the
audit record cover it the way they cover the standard tools (`askx help permissions`). Its
working directory is the workdir. There are no file tools, so their check of writes outside the
workdir does not come into play: a write made through `bash` is held only by the deny list. A
freehand run never stops for approval.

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
