# aos show: notifications, dialogs and HTML windows with answers

A request from Askx to aos. Nothing here is built in aos yet. The bubble was tried on macOS 26.4 and Windows 11 Pro;
the owner liked how it looks on both (2026-12-30).

## Decisions

1. aos owns the window. Any program or script can use it; Askx is one user.
2. Three kinds, one set of flags: `notice` (the bubble), `dialog` (centred, can have a text field or choices), `html` (your own page).
3. Every kind returns an answer, and can also call you back.
4. `notice` and `dialog` are drawn by aos. `html` starts the system's web engine, costs about ten times the memory, and is used only when asked for.
5. aos never decides anything. It shows, and reports what was pressed. Permission rules stay in the caller.

## Command line

```
aos show notice "askx-ops wants to run this" --code "docker image prune --force" \
  --button chat=Chat --button block=Block --button allow="Allow once" --needs-all allow --timeout 60

aos show dialog "Name this release" --input name --button cancel=Cancel --button ok=Save
aos show html card.html --width 400 --height 220
```

It waits, then prints the button's id, or `timeout` or `closed`. With `--json`:
`{"id":"n-81c2","answer":"ok","values":{"name":"v0.6"},"after_ms":2140}`.
`--detach` prints the id and returns at once. `aos show list`, `update ID` and `close ID` manage what is open.

| Flag | Meaning |
|---|---|
| `--button ID=TEXT` | up to 4; `--default ID` draws it filled |
| `--needs-all ID` | hide this button when the text cannot be shown whole; keep it off for the first second |
| `--position` | a corner or the centre; default top right on Mac, bottom right on Windows |
| `--badge`, `--color`, `--font`, `--theme auto/light/dark` | the look; same names as `aos draw bubble` where they exist |
| `--timeout N` | closes itself with `timeout`; it never counts as a yes |

## Callbacks

- **Command line:** `--on allow="./run.sh"` runs a command when that button is pressed; `--on any=...` for every ending, timeout included.
  The answer reaches it as `AOS_ANSWER`, `AOS_ID` and JSON on stdin. It is never pasted into the command text, so typed text cannot become a command.
  With `--detach` the window's own process runs the callback.
- **Library:** a Go function.

```go
a, err := show.Ask(ctx, show.Notice{Title: t, Code: c, Buttons: b})       // waits
h, err := show.Open(ctx, show.Notice{..., On: func(a show.Answer) { }})    // returns at once
h.Update(...); h.Close()
```

- **HTML page:** `aos.reply({...})` sends the answer and closes, `aos.send({...})` calls back and stays open.
- A callback runs once per press. Cancelling `ctx` closes the window and gives no answer.
- No web address callbacks in the first version: a caller can run `curl` in `--on`.

## HTML rules

No network by default (`--allow-net` turns it on), files only from the page's own folder, nothing kept between runs.
The page can only reply or send; it cannot run commands or call other aos features.
Mac: WKWebView. Windows: WebView2, with a clear error where it is missing. Linux: not in the first version.
Askx will not use HTML for approvals, because the page would be drawing the command it asks about.

## Measured

| | Mac | Windows 11 |
|---|---|---|
| Drawn bubble, showing | 14 MB, own process | trial grew 3 to 6 MB when it opened |
| HTML window, showing | about 140 MB: 20 own, 104 graphics, 11 page, 5 network | not measured; WebView2 159 is installed |
| Nothing showing | 0 | 0 |
| Permission prompt | none seen | none seen |

Presses reached the bubble on both. Two came 0.6 s after it appeared, hence the one second rule.

## For aos to work out

- **Mac process.** A window needs the main thread, so the library probably has to start a second copy of the calling program. Measure that; the 14 MB is a tiny native program. Keep it free of cgo if `events` is.
- **Reuse.** `aos draw bubble` has the shape and `OpenOverlay` the windows, but those ignore clicks.
- **Queue.** Show one notice at a time, with "4 more waiting", across processes.
- **Screen readers and keyboard.** The Windows trial paints its own buttons, so a screen reader sees none.
- **Not tried:** locked screen, full-screen apps, high-resolution Windows screens, Linux.
- **Trial faults to avoid:** the Mac "too long" note is blue (a macro bug); Windows hid Allow for a command that did fit.
- aos forbids PowerShell. The trial code has none; my test runs did use a .ps1 to start it.

## What Askx keeps

Who may ask, the exact command, one-time approval, expiry, and checking that the request is still waiting before acting on an answer.

## Trial code

`trial/mac/bubble.m`, `trial/mac/html.m`, `trial/windows/main.go` (its own Go module). Throwaway code, kept for reference.
