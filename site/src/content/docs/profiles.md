---
title: Profiles and providers
description: A profile is one provider, one key, one model and one type. The askx.yaml fields, the providers for each type, and the profile and config commands.
---

A profile says where a call goes: one provider, one key, one model and one type. Profiles live in `askx.yaml` in `$ASKX_HOME` (default `~/.config/askx`, mode 0600). A key is never stored: a profile names the environment variable that holds it.

```yaml
defaults:
  text: claude
  image: fal
  decision: gate

profiles:
  claude: {does: text, provider: anthropic, model: MODEL_ID, key_env: ANTHROPIC_API_KEY}
  local:  {does: text, provider: openai, url: http://127.0.0.1:11434/v1, model: qwen3:4b}
  codex:  {does: text, provider: codex-cli}
  fal:    {does: image, provider: fal, model: MODEL_ID, key_env: FAL_API_KEY, price: {unit: 0.04}, cost: 5k}
  gate:   {does: decision, provider: typesafe, url: https://classifier.example.com/v1, key_env: TYPESAFE_API_KEY}
```

`MODEL_ID` stands for a model ID from your provider's documentation. `askx init` writes a first file for you, and `askx profile add` writes one profile at a time; both check what they write.

## The fields

| Field | Value | Notes |
|---|---|---|
| `does` | `text`, `image`, `video` or `decision` | Required. What the profile makes: text, a picture, a video file, or a yes, no or unsure answer. |
| `provider` | a name from the table below | Required. |
| `model` | string | Required for an `openai` or `anthropic` text profile. |
| `url` | string | Base URL. An `openai` text profile needs one, such as `http://127.0.0.1:11434/v1`; so does a `custom` decision profile. |
| `key_env` | env var name | The variable that holds the key, or `sec:NAME` for a secret in [sec](#keys-from-sec). A value that looks like a key is refused. |
| `mcp` | path | Text only. An MCP server config file, such as `~/mcp.json`. |
| `skills` | list of paths | Text only. Skill directories. |
| `tools` | `standard`, `none`, `freehand`, `code`, or `own` with `provider: cli` | Text only. An agent or a `--tools` flag overrides it. |
| `budget` | `{tokens, usd}` | May lower the budget of a run, never raise it. |
| `price` | `{in, out, cached}` or `{unit}` | USD per 1M tokens, or per image or second of video. |
| `cost` | size, such as `5k` | Image and video only: the tokens charged per image or per second. |
| `fallback` | list of profile names | Only profiles with the same `does`. |
| `timeout` | duration, such as `90s` | For image and video: how long to wait for a generation. |
| `command`, `args`, `env` | | Only for `cli` and `acp` providers, to name the program. `env` is `K=V` pairs. |
| `description` | string | Shown by `askx profile list`. |

An unknown key is exit 3 and the message names it. Where a setting can come from several places the order is: flag, then agent, then profile, then `askx.yaml`.

## Providers

| `does` | `provider` | What it is |
|---|---|---|
| `text` | `openai` | Any server that speaks the OpenAI chat API: Ollama, llama.cpp, vLLM, a hosted gateway. Needs `url` and `model`. |
| `text` | `anthropic` | The Anthropic API. Needs `model`. |
| `text` | `devin` | The native Devin wire. |
| `text` | `claude-cli`, `codex-cli`, `gemini-cli`, `copilot-cli`, `devin-cli`, `opencode-cli`, `freehand-cli` | The agent's own CLI, run once per call. |
| `text` | `cli` | Any program that answers a prompt. Needs `command`, and takes `args`. |
| `text` | `devin-acp`, `opencode-acp`, `freehand-acp`, `grok-acp` | An agent started over ACP. |
| `text` | `claude-acp`, `copilot-acp`, `acp` | ACP with a program you name. Need `command`, and take `args`. |
| `image`, `video` | `openai`, `fal`, `a2e`, `grok-cli` | Generation APIs and a CLI. |
| `image` | `openrouter`, `codex-cli`, `agy-cli` | Images only: a `does: video` profile with one of these is exit 3. |
| `decision` | `gemini` | Gemini Decision 2: typed questions about text, images, audio, video and PDFs. See [Decision profiles](/askx/decide-profiles/). |
| `decision` | `typesafe`, `openrouter`, `cloudflare`, `vercel`, `openai`, `custom` | Classifier backends: typed questions, calibrated answers. See [Decision profiles](/askx/decide-profiles/). |
| `decision` | any text profile | Named in `defaults.decision` or with `-p`. The answers are not calibrated. See [Decision profiles](/askx/decide-profiles/#a-text-profile-as-the-fallback). |

A CLI or ACP agent may run tool turns of its own, which Askx does not see. [Tools and MCP](/askx/tools/) says what Askx still runs for a `cli` or `acp` profile, and [Policy and approval](/askx/policy/) how an ACP session is held. For images and video see [Images and video](/askx/media/).

## Keys

`key_env` is the name of a variable, such as `ANTHROPIC_API_KEY`; Askx reads the key from it when the call is made and writes it nowhere.

- A text profile looks in the process environment, then in `$ASKX_HOME/.env`, then in `~/.env`. These are plain `NAME=value` lines.
- A decision profile reads the process environment only, not a `.env` file.
- An image or video profile uses `key_env`, else the variable its provider reads: `OPENAI_API_KEY`, `OPENROUTER_API_KEY`, `FAL_API_KEY` or `A2E_API_KEY`. It looks in the process environment, then in `$ASKX_HOME/.env`. `grok-cli`, `codex-cli` and `agy-cli` need no key.
- A key that none of these has is looked for in [sec](#keys-from-sec), when you have it.
- A key that is found nowhere is exit 3 and names the variable, before anything is sent. `askx doctor` reports it ahead of time.

### Keys from sec

`sec` is a command that keeps secrets and gives them to one program at a time. When a call needs a key that is not set and `sec` holds a secret of that name, Askx starts itself again as `sec run NAME -- askx ...`, and the call has its key. There is nothing to set up:

```sh
sec set GEMINI_API_KEY                                                    # once
askx profile add gemini --does decision --provider gemini --key-env GEMINI_API_KEY
askx decide "is this a receipt?" -f photo.png
```

- Askx asks only for the keys of the profile the call uses and its fallbacks. It never sees the rest, and it writes none down.
- A program the call starts, such as Claude Code or a shell command, is not given a key that came from `sec`. The one exception is a decision profile's key, which stays in the environment of that call.
- `key_env: sec:NAME` always takes the key from `sec`, even when a variable of that name is set. `sec:PROJECT@ENV:NAME` takes the one of a project: `key_env: sec:shop@production:OPENAI_API_KEY`.
- `askx doctor` shows `"key": "sec"` for a profile whose key is there.
- `sec` shows the output when the call ends. So `--stream` is not live, and Askx cannot ask you in the terminal to approve a tool call: with `approve: ask` the call stops, and `askx session approve` carries it on. Set the variable yourself when you need either.
- For `askx serve`, start it with the keys it needs: `sec run OPENAI_API_KEY,GEMINI_API_KEY -- askx serve`. `sec` shows what a command prints only when it ends, so you do not see the line with the address: it is `http://127.0.0.1:7711`, or what `--addr` says.
- `ASKX_SEC=off` never looks in `sec`.

`env` on a `cli` or `acp` profile is stored as you give it, in a file that is mode 0600. Keep keys out of it and name them with `key_env`.

## Choosing a profile

- `defaults.text`, `defaults.image`, `defaults.video` and `defaults.decision` name the profile a call uses when it does not choose one. The first profile you add of a type becomes its default.
- `-p NAME` picks a profile for one call, and `--model ID` replaces its model.
- An [agent](/askx/agents/) names its profile with `profile:`, or uses the default for its type.
- A call that writes a picture or a video is an image or video call; [Images and video](/askx/media/) says how its type is chosen.

## Fallback

```bash
askx config set profiles.claude.fallback '[local]'
```

If the call to `claude` fails with a provider error (exit 1), Askx tries `local`, then the next profile in the list. A denial, a limit or a configuration problem such as a missing key does not move on to the next profile. The audit record names the profiles that failed first. Under a USD budget every profile in the chain needs a price: [Budget and cost](/askx/budget/).

## The profile commands

```bash
askx profile add local --does text --provider openai --url http://127.0.0.1:11434/v1 --model qwen3:4b
askx profile add fal --does image --provider fal --model MODEL_ID --key-env FAL_API_KEY --price unit=0.04 --cost 5k
askx profile add gate --does decision --provider typesafe --url https://classifier.example.com/v1 --key-env TYPESAFE_API_KEY
askx profile list
askx profile show claude
askx profile test claude
askx profile models local
askx profile remove local
```

| Command | What it does |
|---|---|
| `profile add NAME` | Checks the profile, then writes it. One flag per field: `--does`, `--provider`, `--model`, `--url`, `--key-env`, `--mcp`, `--skills` (repeatable), `--tools`, `--budget` (repeatable: tokens, or USD with a leading `$`), `--price in=3,out=15,cached=0.3` or `--price unit=0.04`, `--cost`, `--fallback` (repeatable), `--timeout`, `--command`, `--arg` (repeatable), `--env K=V` (repeatable) and `--description`. A name that exists is exit 3; change it with `config set`. |
| `profile list` | One row per profile: name, type, provider, model, endpoint, which defaults it is, its description and its fallback. |
| `profile show NAME` | The profile as written, and the defaults it holds. A value in `env` whose name looks like a secret is shown as `[set, hidden]`. |
| `profile test NAME` | Runs the checks of `askx doctor` for the profile, then makes one small live call. A decision profile is asked one yes or no question, and an answer of yes, no or unsure counts as working. An image or video profile makes no live call, because a generation is paid for: it prints the command that makes one. |
| `profile models NAME` | Lists the models a text profile can use: what an `openai` endpoint offers at `GET {url}/models`, or what `devin models` prints for the Devin providers. Any other provider is exit 2: pass any model ID with `--model`. A model that is not listed still works. |
| `profile remove NAME` | Refuses (exit 3) a profile that a default or another profile's `fallback` still names. |

`askx doctor` runs the same checks over every profile without any live call, and `askx doctor --live` makes the live call too. A `profile test` of a text profile prints, for the mock used to check this page, an object like this:

```json
{"checks":{"profile":"local","does":"text","provider":"openai","ok":true},"does":"text","live":{"duration_ms":43,"error":"","model":"mock-small","ok":true,"reply":"ok","usage":{"in":70,"out":1,"cached":0,"total":71,"estimated":false}},"name":"local","provider":"openai","status":"ok"}
```

## Reading and changing askx.yaml

```bash
askx config                               # the effective config, every default filled in, no secret value
askx config get defaults.text
askx config set defaults.text local
askx config set budget.tokens 2m
askx config set profiles.local.model qwen3:8b
```

`config get` prints a scalar bare and a mapping as YAML. `config set` reads the value as YAML (`10` is a number, `2m` a string, `[a, b]` a list), keeps the comments and the mode of the file, and writes nothing when the result would be invalid (exit 3). A key that does not exist is exit 2.

Besides `defaults` and `profiles`, `askx.yaml` holds `budget`, `approve`, `approve_ttl`, `tools`, `depth`, `guard`, `deny_list`, `audit`, `price_hook`, `price_ttl`, `default_price` and `decide`. `askx config` prints them with their defaults, and each is described on the page of what it controls: [Budget and cost](/askx/budget/), [Policy and approval](/askx/policy/), [Audit](/askx/audit/) and [Decide](/askx/decide/).

## What was checked

The commands above were run on 2026-12-19 against a local mock server, not a live provider; the `profile test` reply is that mock's. The Go tests `TestS16_0_Profile_AddMapsEveryFlagToAField`, `TestS16_0_Profile_TestChecksThenMakesOneLiveCall`, `TestS16_0_Profile_ModelsListsWhatAnOpenAIEndpointOffers` and `TestS16_0_Config_ASetThatWouldBreakTheConfigChangesNothing` passed the same day.
