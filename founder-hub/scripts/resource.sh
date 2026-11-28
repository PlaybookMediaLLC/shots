#!/usr/bin/env bash
set -euo pipefail

CONFIG_FILE="$1"
RESOURCE_PATH="$2"
TMP_FILE="$(mktemp "${CONFIG_FILE}.XXXXXX")"
trap 'rm -f "$TMP_FILE"' EXIT

jq --arg res "$RESOURCE_PATH" '
  if (.bundle.resources | type) == "object" then
    .bundle.resources[$res] = ($res | split("/") | last)
  else
    .bundle.resources = ((.bundle.resources // []) + [$res] | unique)
  end
' "$CONFIG_FILE" > "$TMP_FILE"
mv "$TMP_FILE" "$CONFIG_FILE"

