---
title: Make an image
description: Name an image file with -o and Askx makes it - set up a provider, make an image, give a style its own agent, and use it from a coding agent.
---

Name an image file and Askx makes the image:

```bash
askx "a red fox, flat vector" -o fox.png
```

<img src="/askx/media/fox.jpg" alt="A flat vector drawing of a sitting red fox, made by the command above" width="420" />

This is the real result of that command, made on 2026-12-25 with `provider: grok-cli` in 24 seconds. Nothing is printed: the file is the answer. The extension picks an image call: `.png`, `.jpg`, `.jpeg`, `.webp` or `.gif`.

## Set it up once

You need a profile that makes images. The first one you add becomes the default.

```bash
# through the Grok CLI, on its own sign-in
askx profile add image --does image --provider grok-cli

# or with an API key; the variable is read when you call
askx profile add image --does image --provider openai --model MODEL_ID --key-env OPENAI_API_KEY
```

| `provider` | Needs |
|---|---|
| `grok-cli`, `codex-cli`, `agy-cli` | that CLI, signed in |
| `openai` | `OPENAI_API_KEY` |
| `fal` | `FAL_API_KEY` |
| `a2e` | `A2E_API_KEY` |
| `openrouter` | `OPENROUTER_API_KEY` |

`askx doctor` checks the profile without paying for an image. Every image may cost money or use up a plan: that is between you and the provider.

## Give a style its own agent

An agent keeps the instructions, so every image comes out in the same style:

```bash
askx agent add logo --does image --description "Draw logos in a flat style" \
  --body "Flat vector logo, two colours, no text."

askx @logo "a coffee shop" -o logo.png
```

Then ask your coding agent for it: "use the askx logo agent to draw a logo for this project". [Agents in other tools](/askx/agents-export/) says how it gets there.

## Good to know

- The prompt can also come from a text file or a pipe: `askx "in this style" -f brief.txt -o hero.png`. An image cannot be the input: there is no editing.
- The extension chooses the type of call and does not convert the file. A provider may return a JPEG for a `.png` name, as Grok did here. Browsers and viewers open it; a program that trusts the extension may not. Use `-o fox.jpg` with such a provider.
- When a model asks for an image inside a run, it needs your approval. [Cost, approval and files](/askx/media/) has those rules, prices and every refusal.
