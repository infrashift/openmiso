#!/usr/bin/env bash
# Read KEY=VALUE from a lock file and print VALUE.
set -euo pipefail

key="${1:?usage: lock-value.sh KEY FILE}"
file="${2:?usage: lock-value.sh KEY FILE}"

val="$(awk -F= -v k="$key" '$0 !~ /^[[:space:]]*#/ && $1 == k { sub(/^[^=]*=/, ""); print; exit }' "$file")"
if [[ -z "$val" ]]; then
  echo "lock-value: key '$key' not found in $file" >&2
  exit 1
fi
printf '%s\n' "$val"
