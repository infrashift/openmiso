#!/usr/bin/env bash
# Print each Go package that failed while none of its tests failed.
# Usage: scripts/failed-packages.sh FILE
# FILE is the "go test -json" output of gotestsum (--jsonfile).
# SPDX-License-Identifier: MPL-2.0
set -euo pipefail

file="${1:?usage: failed-packages.sh FILE}"
awk '
  /"Action":"fail"/ {
    if (!match($0, /"Package":"[^"]*"/)) next
    pkg = substr($0, RSTART + 11, RLENGTH - 12)
    if ($0 ~ /"Test":"/) test[pkg] = 1
    else failed[pkg] = 1
  }
  END { for (pkg in failed) if (!(pkg in test)) print pkg }
' "$file" | sort
