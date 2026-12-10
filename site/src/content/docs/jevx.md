---
title: JevX judgements
description: askx jev asks a Jev decision endpoint for yes/no, pick-one, rank and filter judgements.
---

The JevX judgement CLI is part of askx since v0.3.0. It asks a Jev-style decision endpoint for compact answers instead of free text:

```text
askx jev ask|is|pick|filter|rank|question|judge|memory|context|cache|defaults|plugin|hook|profile|stats|install|skill ...
```

The same commands ship as the standalone `jevx` binary.

## Configure an endpoint as a profile

A profile with `type: jev` is a judgement endpoint. Its `style` is the Jev request format (`typesafe`, the default, or `cloudflare`); `key_env` names the environment variable holding the key.

```yaml
profiles:
  judge:
    type: jev
    style: typesafe          # or cloudflare
    base_url: https://api.typesafe.ai/v1/systemone
    model: jev-latest
    key_env: TYPESAFE_API_KEY
```

```bash
askx jev is -p judge "is this migration reversible?" -f migration.sql
```

JevX's own config (`~/.config/jevx/config.json`, `JEVX_CONFIG`) still works; `askx jev` overlays `type: jev` profiles on it for the run. Edit those profiles with `askx profile`, not `askx jev profile add`.

## Notes

- A `type: jev` profile used for a normal completion (`askx -p judge "..."`) fails with a configuration error that points to `askx jev`.
- Judgements do not use askx sessions.
- The port's unit and CLI tests pass; a live call against the hosted Jev endpoint has not been made as part of the port.
- `askx doctor` and `profile create/edit` validation of `type: jev` profiles is on `main` and not yet in a release.
- Full JevX docs: [`docs/jevx/`](https://github.com/muthuishere/askx/tree/main/docs/jevx) in the repository.
