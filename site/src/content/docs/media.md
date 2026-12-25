---
title: Cost, approval and files
description: The rules of image and video calls - how the type is chosen, what is refused, providers, what a generation costs, when a model needs approval, and where its files go.
---

These are the rules behind [Make an image](/askx/image/) and [Make a video](/askx/video/). Askx makes an image or a video the way it makes text: a prompt, a profile that says who does the work, and a file to write. `-o` names the file, and its extension says what kind it is. A generation is paid for, so Askx holds a model's own generation to your approval.

## Make one

```bash
askx "a red fox, flat vector" -o fox.png         # an image
askx "a fox runs through snow" -o run.mp4        # a video
```

A call that works prints nothing: the file is the result. With `--json` the object has `type` `image` or `video`, an empty `answer`, `files` with the path written and `turns` 1 (an example from a scripted image endpoint):

```json
{"status":"ok","type":"image","files":["fox.png"],"turns":1,"usage":{"in":0,"out":5000,"cached":0,"total":5000,"estimated":true},"usd":0.04,"usd_source":"profile"}
```

- **The type** is the agent's `does`, else the `does` of the profile you name with `-p`, else the extension of `-o`: `.png`, `.jpg`, `.jpeg`, `.webp` and `.gif` make an image, `.mp4`, `.mov` and `.webm` a video, in any case.
- **The profile** is `-p`, else the agent's, else `defaults.image` or `defaults.video`.
- **`-o` is required**, and its extension must be one of the type. A call that disagrees with itself (an image profile with `-o run.mp4`) is exit 2 and generates nothing.
- **The prompt** is text: the words, then each `-f` file, then the text piped in, with a blank line between and no frame or file name around them, so nothing that names a local file is sent to a provider. The body of an image or video agent goes first, because an image model has no system prompt to put it in.
- **The file** is written whole or not at all: a temporary file beside it is moved into place, and a directory that is not there is made. A reply that is only a URL is exit 1, because Askx fetches no address a provider names. If a reply holds more than one file the first is written and the audit record says how many there were; a file of another type than the call's is written with a warning.

```bash
printf 'on a snowy hill\n' > scene.txt
echo "wearing a scarf" | askx "a red fox" -f scene.txt -o fox.png
# the prompt sent: "a red fox\n\non a snowy hill\n\nwearing a scarf"
```

An image or video agent is an agent file like any other, with `does: image` or `does: video` ([Agents](/askx/agents/)). Its body goes in front of the prompt:

```bash
askx agent add logo --does image --description "Draw logos in a flat style" \
  --body "Flat vector logo, two colours, no text."
askx @logo "a coffee shop" -o logo.png
# the prompt sent: "Flat vector logo, two colours, no text.\n\na coffee shop"
```

## What is refused

| You ask for | You get |
|---|---|
| an image call with no `-o` | exit 2: `an image call writes a file: give -o PATH (.png, .jpg, .jpeg, .webp or .gif)` |
| `-o run.mp4` with an image profile or agent | exit 2: `-o run.mp4 does not look like an image: use .png, .jpg, .jpeg, .webp or .gif` |
| a text call with `-o fox.png` | exit 2: `-o fox.png is an image file, but this call is text: name the image profile with -p, or call an image agent` |
| an image or a PDF as input | exit 2: `fox.png is an image or a PDF: an image call reads text` |
| `--session`, `--schema` or `--system` | exit 2, each with a message of its own |
| no image or video profile to use | exit 3: `no profile to use: pass -p NAME, or set a default with: askx config set defaults.video NAME` |
| a key that is not set | exit 3, naming the variable, before anything is made |

`--tools` and `--approve` are accepted on an image or video call and do nothing. A text call with `-o notes.txt` writes its answer to that file; with a picture's extension it is refused, so a text answer is never written to a file that looks like a picture. To give a text model a picture to look at, see [Attachments](/askx/attachments/).

## Profiles and providers

```yaml
profiles:
  fal:  {does: image, provider: fal, model: MODEL_ID, key_env: FAL_API_KEY, price: {unit: 0.04}, cost: 5k}
  clip: {does: video, provider: fal, model: MODEL_ID, key_env: FAL_API_KEY, price: {unit: 0.10}, cost: 20k}
defaults:
  image: fal
  video: clip
```

The same from the command line: `askx profile add fal --does image --provider fal --key-env FAL_API_KEY --model MODEL_ID --price unit=0.04 --cost 5k`. The first profile of a type becomes its default. [Profiles](/askx/profiles/) has every field.

| Provider | Makes | Key variable when `key_env` is left out |
|---|---|---|
| `openai` | image and video | `OPENAI_API_KEY` |
| `fal` | image and video | `FAL_API_KEY` |
| `a2e` | image and video | `A2E_API_KEY` |
| `grok-cli` | image and video | none: it uses the CLI |
| `openrouter` | image only | `OPENROUTER_API_KEY` |
| `codex-cli`, `agy-cli` | image only | none: they use the CLI |

`does: video` with an image-only provider is exit 3 when the config is read:

```text
profiles.clip.provider: profile "clip": provider "openrouter" is not available for does: video (use a2e, fal, grok-cli, openai)
```

A key is looked up by name in the process environment, then in `$ASKX_HOME/.env`, then in [sec](/askx/profiles/#keys-from-sec). One that is not found is exit 3 naming the variable, and `askx doctor` reports it ahead of time. `askx profile test NAME` of an image or video profile makes no call, because a generation is paid for: it runs the checks that cost nothing and prints the command that makes one.

```text
$ askx profile test fox
{"checks":{"profile":"fox","does":"image","provider":"openai","ok":true},"does":"image","live":"skipped: a live call of an image profile pays for one generation; make it yourself: askx -p fox \"a red square\" -o test.png","name":"fox","provider":"openai","status":"ok"}
```

## What a generation costs

A generation is one turn, counted when it is made. [Budget and cost](/askx/budget/) has the budget and the ledger.

| | |
|---|---|
| Units | 1 for an image. For a video, the `seconds` the call asked for (the argument of a model's tool call), else the length in the movie header of an MP4 or MOV file, rounded up to a whole second, else 1 with a warning. Askx reads no other format |
| Tokens | what the provider reported, as given; else the profile's `cost` times the units, marked `estimated`; else 0, with a warning in the audit record |
| USD | the cost the provider reported, used as it is; else the profile's `price` `unit` (or the hook's) times the units |

With the profile above, `cost: 5k` and `price: {unit: 0.04}` charge 5,000 tokens and $0.04 for an image, which is the JSON shown earlier. A profile with neither, and a provider that reports nothing, charges 0 and says so:

```text
run 729e29db0ef50edd  1 call  0 tokens  usd -
37a88094b4d63c3e  bare  image  ok(0)  1ms  0 tokens  usd -
   file b.png
   warning profile "bare": the provider reported no cost for this generation and the profile has no cost: charged 0 tokens
```

- Under a USD limit, a profile with no price is exit 3 before anything is made, and a `unit` of zero is not a price.
- There must be room before a generation starts. One that ends over a limit is delivered, and the run stops with exit 4, because throwing away a file that was paid for would be paying twice: `askx --budget '$0.01' "a red fox" -o fox.png` writes `fox.png` and prints `askx: USD budget $0.01 used up: $0.0400 spent`.
- A generation that fails is not counted. It is exit 1, so a `fallback` profile of the same type is tried; a key that is not set is exit 3 and is not tried elsewhere.

## A model asks for one

A text call with `--tools standard` or `code` is given the tools `generate_image` and `generate_video` (a `freehand` call is not) for the profiles of `defaults.image` and `defaults.video` that can be used: the key is set, the client can be built and, with a USD limit in force, a price resolves. A profile that cannot be used is not offered, and the audit record says why, so a model is not given a tool that could only fail:

```text
   warning generate_image is not offered: env var OPENAI_API_KEY (profile "fox" key_env) is not set; set it, or keep it in sec (sec set OPENAI_API_KEY) and askx finds it there
```

The key of an image or video profile that a model may ask for is not fetched from sec by itself: start the call with `sec run OPENAI_API_KEY -- askx ...`.

`--tools none` has none, and `--model` names the model of the text profile and does not reach them. A model's generation is a paid operation, which the [policy](/askx/policy/) holds to a decision:

| `--approve` | A model's `generate_image` or `generate_video` | An `askx` image or video call that its shell starts |
|---|---|---|
| `deny` (default) | exit 6: `policy denied: paid generation: generate_image (a model's paid generation needs --approve ask or bypass)` | exit 6, before anything is made |
| `ask` | put to a person. Where nobody can answer it is exit 6; with `--session` the run stops (exit 7) and nothing is made until `askx session approve` | exit 6: nobody can be asked inside a run |
| `bypass` | made, counted and kept | made when the call itself runs in `bypass` |

A call that starts inside a run was started by a tool of that run, so a model's shell reaches a generation as much as its tool does. It runs with the stricter of the run's mode and its own file's, as [Composition](/askx/composition/) says, so with `approve: deny` in the file it is made only when its command says `--approve bypass` itself, which a run in `bypass` allows. Otherwise:

```text
askx: paid generation: an image call started inside a run is made only with approve: bypass, and this run has approve: deny
```

Your own `askx "a red fox" -o fox.png` at the top is your command and is not held to this.

A model's files are kept in `$ASKX_HOME/media/RUN_ID/`, mode 0700, made when the run's first generation starts, so a call that makes none leaves nothing. They are never put in the working directory, because nobody asked for a file there. The path is in the tool call's result, in `tool_calls` and `files` of the result object, and in the audit record. The directories that nothing has been written to for `audit.keep_days` days (30) are deleted when a run makes a generation, as the audit files are.

`askx serve` makes no image or video: an image or video agent is exit 2 there, because the server writes no file to a path a caller names ([Serve](/askx/serve/)).

Checked on 2026-12-19 with the binary built from this repository against a scripted image endpoint in the shape of the OpenAI image API and a scripted text model: direct image calls, each refusal quoted above, the model's `generate_image` under each mode with the stop and its approval, a generation started from a model's shell, cost, and the limits. On 2026-12-25 one image and one video were made for real with `grok-cli`: both worked, and the cost came back from the CLI. The other providers have not been called live. Tests: `TestS3_Media_*`, `TestS8_Media_*`, `TestS9_Media_*`.
