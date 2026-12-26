#!/bin/sh
# Prints the CHANGELOG.md section of a version (0.7.3 or v0.7.3); fails when it is missing or empty.
set -eu
ver=${1:?usage: release-notes.sh VERSION}
ver=${ver#v}
file=${2:-CHANGELOG.md}
notes=$(awk -v v="$ver" '/^## /{on=($2==v); next} on' "$file")
if [ -z "$(printf %s "$notes" | tr -d '[:space:]')" ]; then
  echo "CHANGELOG.md has no section '## $ver - DATE': write it before the release" >&2
  exit 1
fi
printf '%s\n' "$notes" | sed '/./,$!d'
