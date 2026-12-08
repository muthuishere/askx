# JevX into AskX: inventory and plan (status: inventory only, nothing migrated)

Source inspected read-only: the public repo `github.com/muthuishere/jevx` (MIT, Go module `github.com/muthuishere/jevx`; the installed `jevx` is v0.12.13, local checkout is one commit past that tag). AskX is public and MIT, so importing it does not break `go install`. No config values or hooks were read or changed. The JevX repo is not modified, retired or published by this work.

## What JevX is
A judgement CLI: ask a decision model (a Jev / System One endpoint) a yes/no, pick-one, filter, rank or rating question and act on a calibrated answer. It is not a general completion CLI, which is why it is a different command surface from askx.

## Command inventory (from cmd/jevx/main.go; behaviour of each not yet exercised)
| JevX command | purpose | AskX counterpart today |
|---|---|---|
| ask, is, pick, filter, rank | judgements over items | none (askx answers prompts, it does not score or rank) |
| question | question packs | none |
| judge | judge a candidate answer | none |
| memory | judge against your own notes | none |
| context | context from files you already keep | partial (`-f`, templates) |
| cache | judgement cache | none |
| defaults / settings, config | settings | askx profiles.yaml (different schema) |
| profile (add, use, remove, show) | endpoint profiles | askx profiles (different fields) |
| plugin, hook (run, status, review, enable, disable, mode, profile) | judgements at agent events | none; hooks are agent-config edits |
| install, uninstall, skill, cookbook | agent skill install and guide | askx install / skill (similar, different content) |
| stats, version | usage and version | askx version |

Size: about 2.5k lines of CLI and 4k lines of `core/` (cache, memory, plugin, redact, ask). Not yet inventoried: output schemas, exit codes, config file layout, env vars, the detach/background behaviour.

## Proposed migration (not started)
1. Phase 1, no regressions: `askx jev <verb> ...` delegates to the existing `jevx/core` package (imported, not copied). The `jevx` binary keeps working unchanged. One commit and one test set per verb group.
2. Phase 2: map JevX profiles onto askx profiles (an askx profile of a new style pointing at a Jev endpoint), keep reading the old config as a migration source.
3. Phase 3: after owner review, decide whether `jevx` becomes a thin alias of `askx jev`. Retiring the JevX repo is out of scope until the owner decides.

## Blockers and decisions for the owner
- Whether JevX becomes a subcommand tree (`askx jev`) or its verbs are promoted to top level (`askx is`, `askx pick`).
- The local checkout's remote (a private git-seed box) differs from the public repo: confirm which is the source of truth before any code moves.
- Behaviour parity cannot be claimed until output schemas and exit codes are inventoried and golden-tested.
