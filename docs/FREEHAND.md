# FreeHand as an askx backend

Microsoft Research's [FreeHand](https://microsoft.github.io/FreeHand/) is a
*harness*, not a model provider: ~200-word prompt, one `bash` tool with
model-set timeouts, and the model manages its own context. It is useful as an
**optional** backend when you want the model to run free, and it composes with
askx in two ways.

```
askx (profiles, budgets, schema)  →  freehand (its own loop + bash)  →  model
```

## 1. FreeHand alone, on Devin's model

Devin's own backend is not OpenAI-compatible, so run the bridge first:

```sh
node devinfinder/devin-direct-client.mjs --serve 8799   # OpenAI /v1 with tool calls
```

Then point FreeHand at it (`~/.freehand/config.json`):

```json
{
  "provider": "openai-chat",
  "api_base": "http://127.0.0.1:8799/v1",
  "api_key_env": "DUMMY_KEY",
  "model": "gpt-6-sol-medium"
}
```

```sh
freehand -p "list the files here and count them"
```

FreeHand issues `bash` calls; the bridge translates them to Devin's
`GetChatMessage` tool fields and streams the results back.

## 2. askx → FreeHand → Devin

```sh
askx profile create fh --style acp --preset freehand \
  --env FREEHAND_HOME=$HOME/.freehand --env DUMMY_KEY=x

askx -p fh "count the .txt files here"
```

`freehand acp` (ACP v1) is used, so askx keeps profiles, budgets, schema
validation, sessions and streaming.

## The tradeoff, stated plainly

With FreeHand in the loop, **askx's tool policy no longer sees the tool calls**.
FreeHand executes bash itself; askx's `BeforeTool` hooks, workdir confinement,
destructive-command deny list and audit only cover tools askx runs. FreeHand's
own docs say the same: commands run as you, with your files, network and
credentials.

So use it deliberately:

- `style: devin` — the default: guided, guardrailed, askx owns the tools.
- `style: acp --preset freehand` — free: the model decides how to work; you keep
  askx's interface and budgets, not its per-tool enforcement.
- `style: cli --preset freehand` — one-shot headless (`freehand -p`), no ACP.

## Notes

- FreeHand is installed with `uv tool install git+https://github.com/microsoft/FreeHand`
  (macOS/Linux; native Windows is not supported yet).
- Its wins in the paper are measured on **frontier** models; on cheaper models a
  conventional harness still scores higher, so pick per task and measure.
- The bridge is required for any OpenAI-compatible client, not just FreeHand —
  the raw Devin RPC speaks protobuf, not OpenAI JSON.
