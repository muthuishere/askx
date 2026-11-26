#!/usr/bin/env sh
# Copy the askx agent skill into each detected agent's skills folder, or into DIR... given as arguments.
set -eu
here="$(cd "$(dirname "$0")/.." && pwd)"
src="$here/skills/askx/SKILL.md"
[ -f "$src" ] || { echo "install-skill: $src not found" >&2; exit 1; }
if [ $# -eq 0 ]; then
  for d in "$HOME/.claude" "$HOME/.codex" "$HOME/.config/devin" "$HOME/.agents"; do
    [ -d "$d" ] && set -- "$@" "$d/skills"
  done
fi
for root in "$@"; do
  mkdir -p "$root/askx" && cp "$src" "$root/askx/SKILL.md" && echo "$root/askx/SKILL.md"
done
