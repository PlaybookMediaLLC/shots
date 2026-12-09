#!/usr/bin/env bash
set -euo pipefail

# Standalone installer for the Shots Founder Hub CLI (`sfh`).
# Downloads the release archive and verifies its SHA-256 against SHA256SUMS.

REPO="${SFH_REPO:-PlaybookMediaLLC/shots}"
VERSION="${SFH_VERSION:-latest}"
INSTALL_DIR="${SFH_INSTALL_DIR:-$HOME/.local/bin}"

if [[ ! "$REPO" =~ ^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$ ]]; then
  echo "Invalid SFH_REPO: ${REPO}" >&2
  exit 1
fi

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$OS" in
  darwin) OS="macos" ;;
  linux) OS="linux" ;;
  *)
    echo "Unsupported OS: $OS (use Windows release zip or Winget on Windows)" >&2
    exit 1
    ;;
esac

ARCH="$(uname -m)"
case "$ARCH" in
  arm64|aarch64) ARCH="aarch64" ;;
  x86_64|amd64) ARCH="x86_64" ;;
  *)
    echo "Unsupported architecture: $ARCH" >&2
    exit 1
    ;;
esac

if [[ "$VERSION" == "latest" ]]; then
  TAG="founder-hub-desktop-latest"
else
  CLEAN_VERSION="${VERSION#v}"
  if [[ ! "$CLEAN_VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+([-.][A-Za-z0-9.]+)?$ ]]; then
    echo "Invalid SFH_VERSION: ${VERSION}" >&2
    exit 1
  fi
  TAG="founder-hub-v${CLEAN_VERSION}"
fi

ARCHIVE="sfh-${OS}-${ARCH}.tar.gz"
BASE_URL="https://github.com/${REPO}/releases/download/${TAG}"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

echo "Downloading ${ARCHIVE} (${TAG})..."
curl --proto '=https' --tlsv1.2 -fsSL "${BASE_URL}/${ARCHIVE}" -o "${TMP_DIR}/${ARCHIVE}"
curl --proto '=https' --tlsv1.2 -fsSL "${BASE_URL}/SHA256SUMS" -o "${TMP_DIR}/SHA256SUMS"

EXPECTED="$(awk -v file="$ARCHIVE" '{
  sub(/\r$/, "", $2)
  name = $2
  sub(/^\*/, "", name)
  sub(/^\.\//, "", name)
  if (name == file) {
    print tolower($1)
    exit
  }
}' "${TMP_DIR}/SHA256SUMS")"
if [[ ! "$EXPECTED" =~ ^[0-9a-f]{64}$ ]]; then
  echo "Valid SHA-256 checksum for ${ARCHIVE} not found in SHA256SUMS" >&2
  exit 1
fi

if command -v sha256sum >/dev/null 2>&1; then
  ACTUAL="$(sha256sum "${TMP_DIR}/${ARCHIVE}" | awk '{print tolower($1)}')"
elif command -v shasum >/dev/null 2>&1; then
  ACTUAL="$(shasum -a 256 "${TMP_DIR}/${ARCHIVE}" | awk '{print tolower($1)}')"
else
  echo "Neither sha256sum nor shasum is installed" >&2
  exit 1
fi

if [[ "$ACTUAL" != "$EXPECTED" ]]; then
  echo "SHA-256 mismatch for ${ARCHIVE}: expected ${EXPECTED}, got ${ACTUAL}" >&2
  exit 1
fi

mkdir -p "$INSTALL_DIR"
tar -xzf "${TMP_DIR}/${ARCHIVE}" --no-same-owner -C "$TMP_DIR"
install -m 0755 "${TMP_DIR}/sfh" "${INSTALL_DIR}/sfh"

echo "Installed sfh to ${INSTALL_DIR}/sfh"
if [[ ":$PATH:" != *":${INSTALL_DIR}:"* ]]; then
  echo "Add ${INSTALL_DIR} to your PATH to run 'sfh' from anywhere."
fi
