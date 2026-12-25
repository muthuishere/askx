---
title: Decide about images, audio, video and PDFs
description: Give askx decide an image, a recording, a video, a PDF or a URL with -f and get yes, no or unsure as the exit code. File types, limits, what is sent, and which profiles can do it.
---

`askx decide` asks the same questions about a picture, a recording, a video or a PDF as it does about text. The forms, the exit codes and the JSON do not change: only the file you give with `-f` does.

```bash
askx decide "is the main colour red?" -f shot.png
askx decide "does the caller want to cancel?" -f call.wav
askx decide "is there a fire in this video?" -f clip.mp4
askx decide "is this an invoice?" -f scan.pdf
```

This needs a profile whose provider can look at the file. `gemini` takes all of them; `typesafe` takes PNG and JPEG. [Decision profiles](/askx/decide-profiles/) sets one up in a line.

## Pick, rank and filter files

```bash
askx decide "which picture is red?" --pick blue.jpg,red.png
askx decide "how red is the picture?" --rank blue.jpg,red.png
askx decide "is the picture red?" --filter -f red.png -f blue.jpg
askx decide "what colour is the video?" --pick red,green,blue -f clip.mp4
```

- An option or an item that names a file stands for what is in the file. A pick sees all of them in one request; a ranking or a filter sends each in a request of its own.
- With `--filter`, each image, recording, video or PDF is one item, and a text file is still one item per line.
- Files and text go together: `-f policy.md -f receipt.pdf` asks about both.
- A file can be piped in when its type shows in its bytes: `cat shot.png | askx decide "is it red?"`. PNG, JPEG, WebP, GIF, PDF, wav, mp3 and mp4 do; for m4a, aiff and the rest, whose type comes from the extension, use `-f`.

## URLs

`-f` takes a URL when the profile's provider is `gemini`:

```bash
askx decide "is this video about Gemini models?" -f 'https://www.youtube.com/watch?v=ID'
askx decide "is there a person?" -f https://example.com/door.jpg
askx decide "is this speech?" -f audio/mp3:https://example.com/stream
```

Google fetches the address, not askx. The type comes from the extension; put it in front, as in the last line, when there is none. A YouTube address is a video. A page or a file Google cannot fetch is exit 1. In `--pick`, `--rank` and the lines of `--filter` a URL is only its text: give it with `-f` to have it looked at. `askx serve` takes no URL.

## Types and limits

| | Types |
|---|---|
| Images | png, jpg, webp, gif, bmp, tiff, heic, heif |
| Audio | wav, mp3, m4a, aac, aiff, ogg, opus, flac |
| Video | mp4, mov, webm, mpeg, avi, wmv, flv, 3gp |
| Documents | pdf |

- **`gemini`**: at most 100 MB of files in a request, counted after base64 (about 75 MB on disk), 50 MB for a PDF, and 262,144 input tokens. A larger file goes behind a URL.
- **`typesafe`** and the other backends that take images: PNG and JPEG, at most 16 MiB each and 32 MiB in a request, each side from 280 to 1568 pixels. TypeSafe calls image input experimental.
- The content has to match: a text file named `fake.png` is exit 2, and a PNG saved as `.jpg` is sent as a PNG.

## What is refused

A file the profile cannot take is exit 3, and nothing is sent, so an answer is never about a file the model did not see:

```text
askx: profile "jev" cannot decide about call.wav (audio/wav): provider typesafe takes text, PNG and JPEG; nothing was sent. Use a decision profile with provider: gemini, which takes images, audio, video and PDFs
```

A `fallback` is for a provider that fails, so it is not tried here. Name a profile that can take the file with `-p`.

## Privacy

The bytes go to the provider as they are: askx does not blur, cut or redact a file. Google says that content sent on its free tier may be used to improve its products, and content on the paid tier is not. The audit log never holds the bytes; with `audit.content: true` it holds a marker such as `[attachment: shot.png (image/png, 73 bytes)]`, and a URL without its query.

## From Go

```go
res, err := c.Decide(ctx, "does the caller want to cancel?", askx.File("call.wav"))
res, err = c.Decide(ctx, "is there a fire?", askx.Attach("https://example.com/clip.mp4"))
res, err = c.Decide(ctx, "is it red?", askx.Media(askx.MemMedia{Name: "shot.png", Data: png}))
res, err = c.Decide(ctx, "is it speech?", askx.Media(askx.MemMedia{Name: "a", MIME: "audio/wav", Data: wav}))
```

`MIME` can be left out for a PNG, JPEG, WebP, GIF or PDF; audio and video in memory need it.

## What was checked

Run live on 2026-12-25 with small synthetic files (one flat-colour image or video, one spoken sentence, a one-page invoice). This shows that each type arrives and is read, not how accurate a model is on yours.

| Provider | What was asked | Answer |
|---|---|---|
| `gemini` | is a red PNG red; is a blue JPEG red | yes; no |
| `gemini` | a cancellation call as wav, mp3 and m4a: does the caller want to cancel | yes, each time |
| `gemini` | the same call: is the caller happy | no |
| `gemini` | the colour of a red mp4, of red, green and blue | red |
| `gemini` | is a PDF an invoice | yes, 731 tokens |
| `gemini` | pick, rank and filter over the two images | the red one, each time |
| `gemini` | a YouTube URL; a URL that does not exist | yes; exit 1 |
| `typesafe` | the two images; pick the red one; a wav | yes, no; the red one; exit 3 |

The other types in the table are the ones Google documents and were not each run. Tests: `TestS3_Decide_GeminiTakesEveryTypeAndTheReplyIsRead`, `TestS3_Decide_GeminiPicksRanksAndFiltersFiles`, `TestS3_Decide_TypesafeTakesPNGAndJPEGOnly`, `TestS3_Decide_AFileTheProfileCannotTakeIsRefusedAndNothingIsSent` and `TestS3_Decide_TheAuditHoldsNoBytesOfAFile`.
