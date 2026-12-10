#!/usr/bin/env bash
# Check two package boundaries:
#   - The api module imports no package of the main module.
#   - The sdk module imports no package of the main module.
# SPDX-License-Identifier: MPL-2.0
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
cd "$root"

go_cmd="${GO:-go}"
module="$("$go_cmd" list -m)"
fail=0

for mod in api sdk; do
  internal="$(cd "$mod" && "$go_cmd" list --test -f '{{ join .Deps "\n" }}' ./... \
    | grep "^$module/" | grep -v -e "^$module/api" -e "^$module/sdk" | sort -u || true)"
  if [[ -n "$internal" ]]; then
    echo "FAIL  the $mod module imports packages of the main module:"
    echo "$internal"
    fail=1
  fi
done

[[ "$fail" -eq 0 ]] && echo "PASS  package layering"
exit "$fail"
