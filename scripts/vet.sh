#!/usr/bin/env bash
# Run go vet on each Go module.
# SPDX-License-Identifier: MPL-2.0
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
cd "$root"
# shellcheck source=scripts/common.sh
source "$root/scripts/common.sh"

go_cmd="${GO:-go}"
status=0
for mod in "${go_modules[@]}"; do
  echo "==> go vet: module $mod"
  (cd "$mod" && "$go_cmd" vet ./...) || status=1
done
exit "$status"
