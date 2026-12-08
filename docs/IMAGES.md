# Image understanding (input only)

## One way to attach: --attach

`--attach SRC` (repeatable) accepts a local path, an http(s) URL, a data: URI, `-` (stdin: raw bytes, a data URI or base64 text) or `b64:FILE` (a file holding base64 or a data URI). Prefer `-` or `b64:` for large data: a data: URI on the command line is visible in argv and shell history. `-f FILE` still works as before (images, PDFs and text files).

```sh
askx -p codex-cli --attach shot.png "What is on this screen?"
cat shot.png | askx -p codex-cli --attach - "What is on this screen?"
askx -p codex-cli --attach b64:shot.b64 "..."
askx -p codex-cli --attach https://host/diagram.webp "Summarise this diagram"
```

URLs are downloaded by askx (bytes embedded, so every image-capable backend works): http(s) only, no credentials in the URL, no cookies or auth headers sent, no proxy, 3 redirects at most (http(s) only), 20 s timeout (`ASKX_FETCH_TIMEOUT_S`), size bounded, loopback/private/link-local addresses refused at connect time unless `ASKX_ALLOW_PRIVATE_URLS=1`, type taken from the bytes. Library: `Request.Attachments` and `Request.Media`.

`askx -f IMAGE... "question"` attaches local images (png, jpg, jpeg, webp, gif) or a PDF to the prompt. Image generation is out of scope.

```sh
askx -p codex-cli -f invoice.png "What text is in this image? Reply with the text only."
askx -p codex-cli -f before.png -f after.png "What changed between these two screenshots?"
askx -p codex-cli --session ui -f screen.png "What is on this screen?"; askx -p codex-cli --session ui "Which button is blue?"
askx -p devin-cli-acp -f diagram.png "Summarise this architecture diagram"
askx -p my-openai -f chart.webp "Read the values from this chart"
```

## Validation
Each file must exist, be non-empty, have a supported extension, and its **content must match** the extension (magic bytes: a text file renamed .png is refused). Size limit 20 MB per file (`ASKX_MAX_IMAGE_MB` to change). Errors name the file and the reason.

## Which backends take images (observed 2026-12-08 unless noted)
| backend | image input | how |
|---|---|---|
| openai / anthropic styles | supported by ToolNexus (covered by unit tests; not live-tested here, no key) | provider image parts |
| `codex-cli` (`codex exec`) | works, read invoice text, 2 images, jpg and webp | temp files passed with `-i`, deleted after |
| `devin-cli-acp` (Devin over ACP) | works | native ACP image block |
| `opencode-acp` | fails: opencode rejects the image block ("Media strings must be base64..."); gap reported upstream | explicit error, nothing dropped |
| `claude-cli` | not supported by askx's text-only adapter | explicit error |
| native `devin` (grpc) | not supported (the wire client sends text only) | explicit error |
| other cli styles / style files | explicit error | |

An unsupported backend returns exit 3 with: the backend name, "the attachment was not sent anywhere", and what to use instead. askx never drops an image silently and never sends it to a different service.

## Harness modes and sessions
Freehand and CodeMode wrap the same client, so they work wherever the backend does (verified: codex-cli + freehand, codex-cli + codemode).
The session file keeps the image data so a later turn can still be answered (a follow-up question about an earlier image worked), but `askx session show` prints only `[image image/png ~8KB]`, and normal stdout, `--verbose` and audit logs never contain base64 (checked: 0 occurrences). Rewind and drop remove images with their turn. Continuing a session that holds an image on a profile that cannot take images fails with the explicit error above (native devin tested); switch to an image-capable profile or rewind past the image.
