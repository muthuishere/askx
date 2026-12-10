---
title: Limitations
description: What askx v0.3.0 does not do, or has not been tested on.
---

- **Headless only.** askx runs one task per call; there is no interactive chat or terminal UI.
- **Images:** not supported on native Devin (`devin-cli-grpc`), `claude-cli` or other text-only CLI adapters (explicit error, the attachment is not sent anywhere). `opencode-acp` rejects image blocks (reported upstream). Image generation is out of scope.
- **Tokens:** agent CLI, ACP and native Devin backends report `0` tokens to askx, so budgets and cost do not apply to them. Reasoning tokens are not reported separately. `cost_usd` is an estimate from prices you set, with no cache discount. See [Tokens, timing and cost](../tokens/).
- **`native` mode:** the external CLI runs its own tools; askx policy and audit do not see them. In a v0.3.0 check, `claude-cli` and `codex-cli` in native mode answered without file access; verify your preset first.
- **No reasoning-effort setting** is passed to models.
- **Policy is not a sandbox.** Use `--no-bash` or a container for untrusted work.
- **Streaming:** one-shot `cli` profiles refuse `--stream` / `--stream-json` (exit `3`).
- **CodeMode** needs node 18+ or bun on the machine.
- **Windows** binaries are built but not tested by the author.
- **Install:** no npm package yet; use `install.sh`, `install.cmd`, a release archive or `go install`. A `go install` build reports a development version string in `askx version`.
- **Sessions:** rewinding changes the conversation only, not files or commands already run; a CLI's own session memory is not reused.
- **Rewinding past an image** is needed to continue an image-holding session on a text-only profile.
