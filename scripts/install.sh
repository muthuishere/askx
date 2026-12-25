#!/usr/bin/env sh
# Install askx from this checkout (the repo is private; no download URL yet), then the agent skill.
#   scripts/install.sh            go install, then the skill
#   scripts/install.sh --no-skill
set -eu
cd "$(dirname "$0")/.."
command -v go >/dev/null || { echo "askx install: needs Go 1.23+" >&2; exit 1; }
v=$(git describe --tags --always --dirty 2>/dev/null || echo 0.1.0-dev)
go install -ldflags "-s -w -X github.com/muthuishere/askx/internal/askx.Version=$v" ./cmd/askx
bin="$(go env GOBIN)"; [ -n "$bin" ] || bin="$(go env GOPATH)/bin"
echo "askx $v -> $bin/askx" >&2
[ "${1:-}" = "--no-skill" ] || "$bin/askx" init --hosts
