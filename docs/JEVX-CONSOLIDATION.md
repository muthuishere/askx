# JevX is now part of AskX (status: ported, owner decision 2026-12-09)

Owner decision: copy JevX into AskX and retire the separate JevX repository. Done as follows.

- Source: the public repo github.com/muthuishere/jevx at v0.12.13 plus its one docs commit (ff51603); the local jevcli checkout was identical. MIT, copied with its LICENSE (`internal/jev/LICENSE`).
- Code: `internal/jev/core` (judgement engine, cache, memory, plugins, redaction) and `internal/jev/cli` (the commands), with the original tests. Docs: `docs/jevx/`.
- Entry points: `askx jev <verb> ...` and the unchanged `jevx <verb> ...` binary (`cmd/jevx`), both built by GoReleaser. Behaviour is the ported code unchanged: `ask, is, pick, filter, rank, question, judge, memory, context, cache, defaults, plugin, hook, profile, stats, install, skill`.
- Config: JevX's own config (`~/.config/jevx/config.json`, `JEVX_CONFIG`) still works. In addition an AskX profile with `type: jev` is a judgement endpoint; `style` is then the Jev request/output format (`typesafe` default or `cloudflare`), `base_url` the endpoint, `key_env` the env var with the key. `askx jev` overlays these profiles on the JevX config for that run (the overlay is a temporary file; edit AskX profiles with `askx profile`, not `askx jev profile add`).
- Answer types are unchanged (noul/choice/score JSON).
- A `type: jev` profile used as a normal completion profile (`askx -p NAME "..."`) fails with an explicit configuration error pointing to `askx jev`.

```yaml
profiles:
  judge:
    type: jev
    style: typesafe          # or cloudflare
    base_url: https://api.typesafe.ai/v1/systemone
    model: jev-latest
    key_env: TYPESAFE_API_KEY
```
```sh
askx jev is -p judge "is this migration reversible?" -f migration.sql
```

Not done: a live call against the hosted Jev endpoint was not made here (no key used); unit and CLI tests of the ported code pass. Sessions are not used for judgements.
