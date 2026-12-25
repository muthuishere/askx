---
title: Decision profiles
description: The classifier behind askx decide - providers, what each can look at, the key, Gemini Decision 2 and TypeSafe set up in one command each, and a text model as the fallback.
---

A decision is made by a profile that does `decision`. It names a classifier: a model that answers typed questions with probabilities and writes no text.

## Set one up

```bash
# Gemini Decision 2: text, images, audio, video and PDFs
askx profile add gemini --does decision --provider gemini --key-env GEMINI_API_KEY --price in=0.10,out=0

# TypeSafe Jev: text, PNG and JPEG
askx profile add jev --does decision --provider typesafe --key-env TYPESAFE_API_KEY

askx config set defaults.decision gemini
askx profile test gemini
```

Both have an endpoint and a model of their own, so `url` and `model` can be left out. The `--price` is Google's list price per 1M input tokens on 2026-12-25; without a price a call counts tokens and no USD ([Budget and cost](/askx/budget/)).

## The providers

| `provider` | Looks at | Endpoint without `url` |
|---|---|---|
| `gemini` | text, images, audio, video, PDFs, and URLs of them | Google's Decisions API, model `gemini-decision-2` |
| `typesafe` | text, PNG, JPEG | `https://api.typesafe.ai/v1`, model `jev-latest` |
| `openrouter`, `openai` | text, PNG, JPEG | the provider's own |
| `cloudflare` | text; PNG and JPEG with a `clef` model | the provider's own |
| `vercel` | text | the provider's own |
| `custom` | text | none: `url` is required |
| a text profile | text | see [below](#a-text-profile-as-the-fallback) |

A file that the profile cannot take is exit 3 before anything is sent. The answers of a classifier are probabilities, calibrated as far as the backend makes them.

## The key and the profile that is used

The key comes from the process environment by name, or from [sec](/askx/profiles/#keys-from-sec). A key that is only in a `.env` file is not found: the call is exit 3 and names the variable, before anything is sent. `askx doctor` and `askx profile test` look in the same place. A `gemini` profile with no `key_env` and no `url` reads `GEMINI_API_KEY`; with a `url` of your own, name the `key_env`, because a default key goes to its own provider only. `profile test` asks one yes or no question, and an answer of yes, no or unsure counts as working. [Profiles and providers](/askx/profiles/) has the fields.

`askx decide` uses the profile named with `-p`, else the `profile` of a decision agent, else `defaults.decision`, else `defaults.text`. With none of them it is exit 3.

## A text profile as the fallback

With no decision profile, a decision runs on your default text profile, so `askx decide` works after `askx init` with only Claude Code or Codex. Add a decision profile later and it takes over. `defaults.decision` may also name a text profile, and so may `-p`:

```bash
askx decide -p local "does this log show a failure?" -f ci.log
```

Askx then asks the model for the answer in the shape of the question, through a schema, with no tools: one nested call per question. It works with any text profile, but the probabilities are the model's own numbers, so they are not calibrated, and `data.calibrated` is `false`. The nested call is one level below the decision, so it needs room in `depth` (default 3).

A text profile decides about text only, whatever its model can see: an image is exit 3. To ask a text model about a picture, use a normal call ([Attachments](/askx/attachments/)).

## What was checked

On 2026-12-25 `gemini` and `typesafe` answered live, with the results on [Images, audio, video and PDFs](/askx/decide-media/#what-was-checked). `openrouter`, `openai`, `cloudflare` and `vercel` were not called: their rows follow the backend table of ToolNexus v0.32.0, the library Askx runs on. The text fallback was run on 2026-12-19 against a local mock server. Tests: `TestS3_Decide_GeminiNeedsItsKeyInTheEnvironment` and `TestS3_Decide_ATextProfileIsTheSchemaFallbackAndSaysItIsNotCalibrated`.
