#!/usr/bin/env bash
set -euo pipefail

CONFIG_FILE="$1"
BINARY_PATH="$2"
TMP_FILE="$(mktemp "${CONFIG_FILE}.XXXXXX")"
trap 'rm -f "$TMP_FILE"' EXIT

jq --arg bin "$BINARY_PATH" '
  .bundle.externalBin = ((.bundle.externalBin // []) + [$bin] | unique)
' "$CONFIG_FILE" > "$TMP_FILE"
mv "$TMP_FILE" "$CONFIG_FILE"
