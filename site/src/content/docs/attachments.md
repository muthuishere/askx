---
title: Attachments
description: Send text files, images and PDFs with -f or by piping them in; the order they reach the model, what is never logged, and which calls refuse them.
---

`-f PATH` attaches a file to a call, and you can repeat it. A text file goes into the prompt; an image or a PDF goes to the model as an image or a document. Text piped into Askx is input too.

## Files and stdin

```bash
askx "Summarize these notes in one sentence" -f notes.md
askx "Describe this image in at most six words" -f shot.png
askx "Summarize this document in one sentence" -f memo.pdf
cat change.patch | askx "Write a one-line commit message for this diff"
cat shot.png | askx "What is on this screen?" -f -
```

- Images are `png`, `jpg`, `jpeg`, `webp` and `gif`, and a document is a `pdf`. The extension is not case-sensitive. A file with any other extension is read as text.
- The content has to match the extension: Askx checks the first bytes, and a text file named `fake.png` is exit 5.
- The limit is 20 MB per image or PDF. Set `ASKX_MAX_IMAGE_MB` to change it; a file over the limit is exit 5.
- An image or a PDF alone needs no prompt: `askx -f shot.png`.
- `-f -` reads stdin as a file: image bytes, a PDF or a `data:` URI are attached, and anything else is text. A second `-f -` is exit 5.
- A path that is missing, a directory, or an empty image is exit 5. The command line takes paths and `-` only, not URLs.

The replies to the commands above, from a mock model, were `A small red square on a white background.` for the image and `The document is a two-page memo about the Q3 release plan.` for the PDF: examples, not output of a real model.

## What the model gets, in what order

The prompt words come first, then each `-f` file in the order you gave them, then piped stdin.

- A text file is put into the prompt between `<file path="notes.md">` and `</file>`, with the path as you typed it.
- Piped text follows, in a `<stdin>` section. With no prompt words and no files, piped text is the prompt itself.
- An image or a PDF is a part of its own, so text and images keep their order. This call reaches the model as the prompt and `notes.md` in one text part, then the image, then `change.patch` in a second text part:

```bash
askx "What changed?" -f notes.md -f shot.png -f change.patch
```

A PDF is sent as a file with its base name (`memo.pdf`), and an image is sent without one.

## What is never logged

The audit log never holds the bytes of an attachment, or base64. By default (`audit.content: false`) it holds no prompt or answer at all. With `audit.content: true` it records the prompt, and the text of any text file in it; an image or a PDF is written as a marker such as `[attachment: shot.png (image/png, 73 bytes)]`. See [Audit](/askx/audit/).

In a [session](/askx/sessions/) an image stays in the conversation, so a later turn can refer to it.

## Calls that refuse them

| Call | Result |
|---|---|
| An image or video call (`-o fox.png`, an image agent) | An image or a PDF, from `-f` or stdin, is exit 2: `shot.png is an image or a PDF: an image call reads text`. Text files join the prompt with a blank line between and no `<file>` frame, so nothing that names a local file is sent. |
| `--stream` | An image or a PDF is exit 2: `images and PDFs cannot be sent with --stream`. |

These are refused before the profile and its key are looked at, whatever the config holds. See [Images and video](/askx/media/).

`askx decide` has rules of its own: it takes images, audio, video, PDFs and URLs when its profile can, and is exit 3 when it cannot. See [Images, audio, video and PDFs](/askx/decide-media/).

## Which profiles take them

| Profile | Images | PDFs |
|---|---|---|
| `openai` | Sent to the model as image parts | Sent as a file part |
| `anthropic` | Sent to the model as image parts | Sent as a file; not tested on this wire |
| `claude-cli`, with no custom `command` | Read by Claude Code with its Read tool, from a private folder that holds only the attachments; it can read nothing outside it | The same |
| `codex-cli`, with no custom `command` | Passed to `codex exec` with `-i` | Refused |
| An ACP profile (`devin-acp`, `opencode-acp`, `freehand-acp`, `grok-acp`, `claude-acp`, `copilot-acp`, `acp`) | An image block, if the agent says it takes images | A resource block, if the agent says it takes embedded content |
| Another one-shot CLI (`gemini-cli`, `copilot-cli`, `devin-cli`, `opencode-cli`, `freehand-cli`, `cli`) | Refused | Refused |
| `devin` | Refused | Refused |

A backend that cannot take an attachment refuses it with an error and sends nothing. For the one-shot CLIs and `devin` the message names the backend and says the attachment was not sent anywhere; `codex-cli` given a PDF says that only images can be passed. Askx does not drop an attachment silently.

An ACP agent says what it takes when it starts. One that does not say it takes images, or PDFs, is not sent them and the call still succeeds: its prompt only names the attachment, as `image (image/png, 73 bytes)`. Whether a model reads what it is sent depends on the model, and for an ACP profile on the agent.

## From Go

```go
res, err := c.Ask(ctx, "What is on this screen?", askx.File("shot.png"))
res, err = c.Ask(ctx, "What is on this screen?", askx.Attach("https://example.com/diagram.webp"))
res, err = c.Ask(ctx, "What is on this screen?", askx.Media(askx.MemMedia{Name: "shot.png", Data: png}))
```

| Option | What it takes |
|---|---|
| `File(path)` | A file, as `-f` does: text, an image or a PDF. For `Decide` it is what the question is about. |
| `Attach(src)` | An image or a PDF named by a path, an http(s) URL, a `data:` URI, `-` (stdin) or `b64:FILE` (a file holding base64 or a data URI). A file given to `Attach` is the same as one given to `File`. |
| `Media(askx.MemMedia{Name, Data, MIME})` | An image or a PDF held in memory. `MIME` is sniffed from `Data` when it is empty. |

For a URL, Askx downloads the bytes itself: http(s) only, no credentials in the URL, no cookies or auth headers, no proxy, at most two redirects, and a size bounded by the 20 MB limit. The timeout is 20 seconds (`ASKX_FETCH_TIMEOUT_S` changes it). A loopback, private or link-local address is refused unless `ASKX_ALLOW_PRIVATE_URLS=1`.

An image or video call refuses `Attach` and `Media` with `ErrUsage`, as the command refuses `-f`. For `Decide`, see [Images, audio, video and PDFs](/askx/decide-media/#from-go). See [Go library](/askx/library/).

## What was checked

The commands on this page were run on 2026-12-19 against a local mock server, not a live provider, so what a real model reads from an image or a PDF is not shown here. These Go tests passed the same day: `TestS16_0_Media_AnImageGoesToTheModelAsAnImageOnBothWires`, `TestS16_0_Media_APdfGoesAsAFile`, `TestS16_0_Media_TextAndImageKeepTheirOrder`, `TestS12_Exit_AMissingOrEmptyImageIsExit5AndTheAuditNeverHoldsBase64`, `TestS3_Media_AnImageCallReadsTextAndRefusesAnImageOrAPDF`, `TestS12_Exit_AStreamingRunWithAnImageIsExit2`, `TestS16_0_Media_AnImageInASessionStaysInTheHistory`, `TestBackendsWithoutImageSupportFailExplicitly` and `TestFetchMediaIsBoundedAndPrivateByDefault`. The tests cover images on the OpenAI and Anthropic wires and a PDF on the OpenAI wire. Two rows of the table above were not run: a PDF on the Anthropic wire, and the ACP row, which follows the source and the tests of ToolNexus v0.32.0 (the library Askx runs on), because no ACP agent was available.
