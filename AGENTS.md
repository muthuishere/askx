<!-- ctx-optimize:begin -->
<ctx-optimize>
  <precondition>Run `command -v ctx-optimize` first. If it is NOT installed, IGNORE this entire
  block and answer by reading the code normally — the store is an optimization, not a requirement
  (install later with `npm install -g @muthuishere/ctx-optimize`, or download the binary). Everything
  below applies ONLY when the command exists.</precondition>
  <store>Pre-built knowledge store at `~/ctxoptimize/askx/` (config in `.ctxoptimize/` here; a linked git worktree has its own, `askx--wt-<id>`).</store>
  <use>Use it INSTEAD of grep-and-read chains — PICK BY INTENT: find → `ctx-optimize query "<terms>"` ·
  inspect a symbol → `card <symbol>` · about to EDIT → `change-plan <symbol>` (callers+impact+tests, one
  call) · blast radius → `affected <symbol>` · connection → `path <a> <b>` ·
  list/filter (no jq): `nodes --kind K` / `edges --relation R` / `deps`.
  Output is parsed fact with exact file:line — cite it directly, do
  NOT re-verify in source; open a file only for a body the store didn't show. Exhaustive literal-string
  sweeps stay grep's job.</use>
  <deep-doc>The FULL usage card — verify discipline, store-vs-grep ladder, sources (databases/
  buckets/queues/APIs by env-var name), remote push/pull, `up` — is committed at
  `.ctxoptimize/instructions.md`. Read it before deeper store work.</deep-doc>
  <no-local-store>Fresh clone with nothing at `~/ctxoptimize/askx/`? If `.ctxoptimize/config.json` declares remote.pull, adapters or sources,
  `ctx-optimize up` would run those commands: do NOT run `up` or `add` yourself — tell the user they can run `ctx-optimize up`, and read the code normally meanwhile.
  A repo with none of them: run `ctx-optimize up` (rebuilds in seconds).</no-local-store>
</ctx-optimize>
<!-- ctx-optimize:end -->

# Working on Askx

## Every change

- A change people can notice comes with its docs in the same work: `internal/askx/assets/help.txt`, `docs/SPEC.md`, `README.md` and the page under `site/src/content/docs/`.
- It also adds a line under `## Unreleased` in `CHANGELOG.md`: what changes for the person using Askx, in plain words, under New, Changed or Fixed.
- A push to `main` that touches `site/**` publishes the site at once. Pages about something not released yet go on a `site-next` branch and are merged right after the release.
- Pull requests run no checks on GitHub. Run `task check` before a merge, and `go vet ./...` and `go test -race ./...` on Linux.

## Release

Only when the owner asks for one.

1. In `CHANGELOG.md`, rename `## Unreleased` to `## X.Y.Z - YYYY-MM-DD` and put a new empty `## Unreleased` above it. Say what was not tested.
2. `task check` and `task release:notes -- X.Y.Z` must pass. Merge to `main`.
3. Push the tag `vX.Y.Z` on that commit. `release.yml` tests, builds, publishes to GitHub and npm, and uses the changelog section as the release notes. It stops when the section is missing.
4. Merge `site-next`, and check that the site and the README say what the release does.
5. Install `@muthuishere/askx@X.Y.Z` from npm in an empty home and make one call.
