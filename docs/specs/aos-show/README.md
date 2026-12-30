# aos: desktop, custom, popup and HTML notifications with answers

A request from Askx to aos. Nothing here is built in aos yet. The bubble was tried on macOS 26.4 and Windows 11 Pro;
the owner liked how it looks on both (2026-12-30).

> **Outcome (2026-12-30).** aos built the first part, `aos show notice` and the Go package `show`, on its branch `show-notice` (aos issue 165, ADR 0011).
> The owner tried it, rejected the round shapes and chose a **card**: title, text, command in its own box, pill buttons, light and dark.
> Where this page and ADR 0011 differ, ADR 0011 is right. The shape sections are kept as history; their pictures and the trial code named below were removed and are in this branch's git history (commit 30e2359).
> Opened from a full copy of Askx on a Mac it worked without cgo; its process took 36 MB while showing, then 21 MB after aos trimmed it (commit 9f5b32a), against 14 MB for the tiny native trial.

## Decisions

1. aos owns the window. Any program or script can use it; Askx is one user.
2. Four kinds, one set of flags:
   - **desktop**: the system's own notification. This is today's `aos notify`, plus buttons and an answer.
   - **notice**: aos's own bubble, in a shape you pick.
   - **popup**: a centred dialog, with a text field or choices if wanted.
   - **html**: your own page.
3. Every kind returns an answer, and can also call you back.
4. `notice` and `popup` are drawn by aos. `html` starts the system's web engine, costs about ten times the memory, and is used only when asked for.
5. aos never decides anything. It shows, and reports what was pressed. Permission rules stay in the caller.

## Command line

```
aos notify "Build finished" --button open=Open --on open="./open.sh"      # desktop

aos show notice "askx-ops wants to run this" --code "docker image prune --force" \
  --button chat=Chat --button block=Block --button allow="Allow once" --needs-all allow --shape speech --timeout 60

aos show popup "Name this release" --input name --button cancel=Cancel --button ok=Save
aos show html card.html --width 400 --height 220
```

It waits, then prints the button's id, or `timeout` or `closed`. With `--json`:
`{"id":"n-81c2","answer":"ok","values":{"name":"v0.6"},"after_ms":2140}`.
`--detach` prints the id and returns at once. `aos show list`, `update ID` and `close ID` manage what is open.

| Flag | Meaning |
|---|---|
| `--button ID=TEXT` | up to 4; `--default ID` draws it filled |
| `--needs-all ID` | hide this button when the text cannot be shown whole; keep it off for the first second |
| `--shape` | `speech`, `cloud`, `pebble`, `leaf`, `orbit`, `capsule`, or `svg:FILE` for your own outline |
| `--position` | a corner or the centre; default top right on Mac, bottom right on Windows |
| `--badge`, `--color`, `--font`, `--theme auto/light/dark` | the look; same names as `aos draw bubble` where they exist |
| `--timeout N` | closes itself with `timeout`; it never counts as a yes |

## Shapes

The owner does not want rectangles, and no box around the command either. The window is see-through pixel by pixel, so any
outline works, and clicks outside the outline go to whatever is behind it. Six drawn options: `shapes.png` (source `shapes.html`).
These are drawings; only the first rounded bubble has run as a real window. Default: the owner's pick, `speech` suggested.
A shape grows with its text. When it reaches its largest size, the `--needs-all` rule applies.

## Desktop notifications

They depend on the system more than the other kinds:
- **Mac:** needs an app bundle and a permission. A trial with free (ad-hoc) signing posted one from a home folder, but no button press was ever proven.
  Published docs say several buttons are tucked behind a hover menu.
- **Windows:** published docs allow up to five buttons and need a registered app name. Not tried.
- **Linux:** `notify-send --action`, where the desktop supports it. Not tried.
- `aos notify` without buttons must keep working exactly as it does now.
- Text can be cut by the system and aos cannot tell, so `--needs-all` buttons are refused here.

## Callbacks

- **Command line:** `--on allow="./run.sh"` runs a command when that button is pressed; `--on any=...` for every ending, timeout included.
  The answer reaches it as `AOS_ANSWER`, `AOS_ID` and JSON on stdin. It is never pasted into the command text, so typed text cannot become a command.
  With `--detach` the window's own process runs the callback.
- **Library:** a Go function.

```go
a, err := show.Ask(ctx, show.Notice{Title: t, Code: c, Buttons: b})       // waits
h, err := show.Open(ctx, show.Notice{..., On: func(a show.Answer) { }})    // returns at once; also Desktop, Popup, HTML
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

## Agreed after the aos review (2026-12-30)

These replace anything above that differs.
- **Mac process:** proven by aos without cgo. The library starts a second copy of the calling program, which shows the window and exits before `main`. 16 MB, no permission prompt seen. The press in that trial was simulated.
  Askx suits this: all its start-up work together takes 4 ms and 1.3 MB.
- **Separate window layer** for show; `aos draw` keeps its click-through windows. Only the drawing code is shared.
- **`update` cannot change** the text, code or buttons of a notice that has `--needs-all`. Askx does not need `update`.
- **`--timeout` counts from when it is on screen**; waiting in the queue has its own limit, `--max-wait`. The one second rule also starts on screen.
- **Esc means `closed`**, never yes. No key presses a `--needs-all` button.
- **Exit codes:** 0 for a button, 3 for timeout or closed; the answer is always printed.
- **WSL and SSH:** `--on` runs on the caller's machine, not the one with the screen.
- **Windows screen readers** are part of finishing `notice`, not an extra.
- **Desktop buttons come last**, once a Mac press is proven.
- **Order:** notice on Mac and Windows, then the rest of the command line, more shapes, popup, HTML, desktop buttons.
- **Shapes:** the owner found `leaf` still too much like a rectangle. `moon`, `cloud` and `pebble`, with ball buttons on the edge, then ran as real windows on Mac and Windows and took real presses (`round-*.png`, `trial/round-*`). Start with `pebble` as the default (more room than `moon`); the owner has not made a final pick.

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
