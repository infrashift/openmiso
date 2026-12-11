#!/usr/bin/env bash
# Check the license of each module that the Go modules of OpenMiso use.
# The check reads the packages of the build and of the tests (go list -deps
# -test). For each module outside this tree, the check reads the license file
# in the module cache.
#   - A Business Source, Server Side Public or Elastic license fails the check.
#     ADR-0001 permits only open source licenses.
#   - A module with no license file fails the check, unless the file
#     ci/license-allow.txt gives the module path and the reason.
# The script writes the list of modules and licenses to bin/reports/.
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
cd "$root"

go_cmd="${GO:-go}"
# shellcheck source=scripts/common.sh
source "$root/scripts/common.sh"
allow_file="ci/license-allow.txt"
report="bin/reports/licenses.txt"
mkdir -p bin/reports

# kind prints a short name for the license text in the file $1.
kind() {
  local f="$1"
  if grep -qiE 'Business Source License|Server Side Public License|Elastic License' "$f"; then
    echo "FORBIDDEN"
  elif grep -qE 'Mozilla Public License' "$f"; then
    echo "MPL-2.0"
  elif grep -qE 'Apache License' "$f"; then
    echo "Apache-2.0"
  elif grep -qiE 'Permission is hereby granted, free of charge' "$f"; then
    echo "MIT"
  elif grep -qiE 'Redistribution and use in source and binary forms' "$f"; then
    echo "BSD"
  elif grep -qiE 'Permission to use, copy, modify, and(/or)? distribute' "$f"; then
    echo "ISC"
  else
    echo "other"
  fi
}

allowed() {
  [[ -f "$allow_file" ]] && grep -qE "^$1([[:space:]]|$)" "$allow_file"
}

modules() {
  local mod
  for mod in "${go_modules[@]}"; do
    (cd "$mod" && "$go_cmd" list -deps -test \
      -f '{{with .Module}}{{if and .Version (or (not .Replace) .Replace.Version)}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./...)
  done | sort -u
}

: >"$report"
status=0
while read -r path version dir; do
  lic="$(find "$dir" -maxdepth 1 -type f -iregex '.*/\(licen[cs]e\|copying\)[^/]*' | sort | head -n 1)"
  if [[ -z "$lic" ]]; then
    if allowed "$path"; then
      echo "$path $version allowed" >>"$report"
      continue
    fi
    echo "FAIL  $path $version: no license file" >&2
    echo "$path $version none" >>"$report"
    status=1
    continue
  fi
  k="$(kind "$lic")"
  echo "$path $version $k" >>"$report"
  if [[ "$k" == "FORBIDDEN" ]]; then
    echo "FAIL  $path $version: the license does not permit use (ADR-0001)" >&2
    status=1
  fi
done < <(modules)

echo "==> licenses: $(wc -l <"$report") modules (see $report)"
awk '{print $3}' "$report" | sort | uniq -c | sort -rn
exit "$status"
