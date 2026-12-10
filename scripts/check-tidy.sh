#!/usr/bin/env bash
# Fail if "go mod tidy" would change a go.mod or go.sum file.
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
cd "$root"

go_cmd="${GO:-go}"
# shellcheck source=scripts/common.sh
source "$root/scripts/common.sh"
fail=0
for mod in "${go_modules[@]}"; do
  if ! (cd "$mod" && "$go_cmd" mod tidy -diff >/dev/null); then
    echo "FAIL  go mod tidy would change module $mod"
    (cd "$mod" && "$go_cmd" mod tidy -diff) || true
    fail=1
  fi
done
[[ "$fail" -eq 0 ]] && echo "PASS  go.mod and go.sum are tidy"
exit "$fail"
