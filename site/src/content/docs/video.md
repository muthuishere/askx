---
title: Make a video
description: Name a video file with -o and Askx makes the clip - set up a provider, make a video, what to expect of time and cost, and use it from a coding agent.
---

Name a video file and Askx makes the clip:

```bash
askx "a red fox runs through snow, 5 seconds" -o run.mp4
```

<video src="/askx/media/fox-run.mp4" poster="/askx/media/fox-run.jpg" width="640" controls muted loop playsinline aria-label="A red fox running through snow, made by the command above"></video>

This is the real result of that command, made on 2026-12-25 with `provider: grok-cli` in 84 seconds: 5 seconds long, 848x480, with sound. It is compressed for this page. The extension picks a video call: `.mp4`, `.mov` or `.webm`.

## Set it up once

You need a profile that makes video. The first one you add becomes the default.

```bash
# through the Grok CLI, on its own sign-in
askx profile add video --does video --provider grok-cli --timeout 15m

# or with an API key; the variable is read when you call
askx profile add video --does video --provider fal --model MODEL_ID --key-env FAL_API_KEY --timeout 15m
```

| `provider` | Needs |
|---|---|
| `grok-cli` | the Grok CLI, signed in |
| `openai` | `OPENAI_API_KEY` |
| `fal` | `FAL_API_KEY` |
| `a2e` | `A2E_API_KEY` |

A video takes minutes, so give the profile a long `timeout`. It usually costs more than an image: check the price of your provider first. `askx doctor` checks the profile without paying for a clip.

## Say what you want in the prompt

There is no flag for the length, the size or the shape. Write it in the prompt ("5 seconds", "vertical, for a phone"); whether it is followed depends on the provider.

For a series, keep the look in an agent:

```bash
askx agent add teaser --does video --description "Short product teasers" \
  --body "Vertical video, soft daylight, slow camera, no text on screen."

askx @teaser "a cup of coffee on a wooden table" -o teaser.mp4
```

## Good to know

- A clip can start with a picture, on a `fal` profile with an image-to-video model: `askx -p NAME -f start.png "it starts to snow" -o clip.mp4`. This was tested against a stand-in, not with a paid clip.
- The file is written whole or not at all, so a call that fails leaves no half clip.
- When a model asks for a video inside a run, it needs your approval. [Cost, approval and files](/askx/media/) has those rules, prices and every refusal.
