#!/usr/bin/env bash
# Copyright (c) HashiCorp, Inc.
# SPDX-License-Identifier: MPL-2.0
#
# Check that each Markdown link in the OKF wiki goes to a file that exists.
# A link that starts with "/" starts at the wiki root (.okfw/). Any other
# link starts at the directory of the file that has it. "okfw validate" does
# not check the links.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
wiki="$root/.okfw"
status=0
count=0

while IFS= read -r -d '' file; do
  dir="$(dirname "$file")"
  while IFS= read -r target; do
    target="${target%%#*}"
    [[ -z "$target" ]] && continue
    case "$target" in
      http://* | https://* | mailto:*) continue ;;
      /*) path="$wiki$target" ;;
      *) path="$dir/$target" ;;
    esac
    count=$((count + 1))
    if [[ ! -e "$path" ]]; then
      echo "FAIL  ${file#"$root"/}: the link $target goes to no file" >&2
      status=1
    fi
  done < <(grep -oE '\]\([^)[:space:]]+\)' "$file" | sed -E 's/^\]\((.*)\)$/\1/' || true)
done < <(find "$wiki" -name '*.md' -print0)

if [[ "$status" -eq 0 ]]; then
  echo "PASS  $count wiki links go to a file"
fi
exit "$status"
