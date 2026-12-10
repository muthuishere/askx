---
title: Attachments
description: Send images and PDFs to askx from a path, URL, data URI, stdin or a base64 file; which backends accept them.
---

`--attach SRC` (repeatable) accepts:

- a local path: `--attach shot.png`
- an http(s) URL: `--attach https://host/diagram.webp`
- a `data:` URI
- `-` for stdin (raw bytes, a data URI or base64 text)
- `b64:FILE` for a file holding base64 or a data URI

`-f FILE` also works for images and PDFs (and inlines other files as text).

```bash
askx -p codex-cli --attach shot.png "Describe this image in at most six words."
cat shot.png | askx -p codex-cli --attach - "What is on this screen?"
askx -p codex-cli -f before.png -f after.png "What changed between these two screenshots?"
```

Formats: png, jpg, jpeg, webp, gif and pdf. Content must match the extension (magic bytes are checked), 20 MB per file by default (`ASKX_MAX_IMAGE_MB`). Base64 payloads never appear in stdout, `--verbose` or audit logs. Prefer `-` or `b64:` for large data, because a data URI on the command line shows up in shell history.

## URL fetching

askx downloads the URL itself and embeds the bytes: http(s) only, no credentials in the URL, no cookies or auth headers, no proxy, at most 3 redirects, 20 s timeout (`ASKX_FETCH_TIMEOUT_S`), size bounded. Loopback, private and link-local addresses are refused unless `ASKX_ALLOW_PRIVATE_URLS=1`.

## Which backends take images

| backend | image input |
|---|---|
| `openai` / `anthropic` styles | works (checked 2026-12-10 with OpenRouter `openai/gpt-4o-mini` and the Anthropic API) |
| `codex-cli` | works (images passed to `codex exec` with `-i`) |
| `devin-cli-acp` | works (native ACP image block) |
| `opencode-acp` | fails: opencode rejects the image block (reported upstream) |
| `claude-cli` | not supported by the text-only adapter |
| native Devin (`devin-cli-grpc`) | not supported |
| other cli styles | not supported |

An unsupported backend returns an explicit error that names the backend and says the attachment was not sent anywhere. askx never drops an image silently and never routes it to a different service. Image generation is out of scope.

Library: `Request.Attachments` (same sources as `--attach`) and `Request.Media` (`[]MemMedia`, in-memory bytes).
