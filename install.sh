#!/usr/bin/env sh
# Install askx prebuilt binary from GitHub Releases (macOS & Linux).
#   curl -fsSL https://raw.githubusercontent.com/muthuishere/askx/main/install.sh | sh
# It then runs askx install, which adds the askx skill and your askx agents to the coding agents it
# finds (Claude Code, Codex, OpenCode, Devin). ASKX_NO_HOSTS=1 leaves them alone.
#   ASKX_VERSION=v0.3.0 ASKX_INSTALL_DIR=/usr/local/bin sh install.sh
set -eu

REPO="muthuishere/askx"
INSTALL_DIR="${ASKX_INSTALL_DIR:-$HOME/.local/bin}"
VERSION="${ASKX_VERSION:-}"

need() {
  command -v "$1" >/dev/null 2>&1 || { echo "askx install: missing required command: $1" >&2; exit 1; }
}

need curl
need tar

OS=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$OS" in
  darwin|linux) ;;
  *) echo "askx install: unsupported OS '$OS' (use install.cmd on Windows)" >&2; exit 1 ;;
esac

ARCH=$(uname -m)
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) echo "askx install: unsupported architecture '$ARCH'" >&2; exit 1 ;;
esac

if [ -z "$VERSION" ]; then
  VERSION=$(curl -fsSL "https://api.github.com/repos/$REPO/releases/latest" \
    | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)
  if [ -z "$VERSION" ]; then
    echo "askx install: could not determine latest release tag" >&2
    exit 1
  fi
fi

VER_NO_V="${VERSION#v}"
ASSET="askx_${VER_NO_V}_${OS}_${ARCH}.tar.gz"
BASE_URL="https://github.com/$REPO/releases/download/$VERSION"

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

echo "Downloading askx $VERSION ($OS/$ARCH)..." >&2
curl -fsSL "$BASE_URL/$ASSET" -o "$TMP/$ASSET"
curl -fsSL "$BASE_URL/checksums.txt" -o "$TMP/checksums.txt"

EXPECTED=$(grep " $ASSET\$" "$TMP/checksums.txt" | awk '{print $1}')
if [ -z "$EXPECTED" ]; then
  echo "askx install: checksum for $ASSET not found in checksums.txt" >&2
  exit 1
fi

if command -v sha256sum >/dev/null 2>&1; then
  ACTUAL=$(sha256sum "$TMP/$ASSET" | awk '{print $1}')
elif command -v shasum >/dev/null 2>&1; then
  ACTUAL=$(shasum -a 256 "$TMP/$ASSET" | awk '{print $1}')
else
  echo "askx install: missing sha256sum or shasum for verification" >&2
  exit 1
fi

if [ "$ACTUAL" != "$EXPECTED" ]; then
  echo "askx install: checksum mismatch for $ASSET (expected $EXPECTED, got $ACTUAL)" >&2
  exit 1
fi

tar -xzf "$TMP/$ASSET" -C "$TMP"
mkdir -p "$INSTALL_DIR"
install -m 0755 "$TMP/askx" "$INSTALL_DIR/askx"

echo "Installed askx $VERSION -> $INSTALL_DIR/askx" >&2
case ":$PATH:" in
  *":$INSTALL_DIR:"*) ;;
  *) echo "Add to your PATH: export PATH=\"$INSTALL_DIR:\$PATH\"" >&2 ;;
esac
if [ -z "${ASKX_NO_HOSTS:-}" ]; then
  # askx is installed either way: a problem here is reported and does not fail the install
  if HOSTS=$("$INSTALL_DIR/askx" install </dev/null 2>&1); then
    echo "Added the askx skill to the coding agents found (askx uninstall removes it): $HOSTS" >&2
  else
    echo "The askx skill was not added to your coding agents: $HOSTS" >&2
    echo "Try again with: askx install" >&2
  fi
fi
echo "Next: askx init && askx doctor" >&2
