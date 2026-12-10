#!/usr/bin/env bash
# Run "go mod tidy" in each Go module.
# SPDX-License-Identifier: MPL-2.0
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
cd "$root"
# shellcheck source=scripts/common.sh
source "$root/scripts/common.sh"

go_cmd="${GO:-go}"
for mod in "${go_modules[@]}"; do
  echo "==> go mod tidy: module $mod"
  (cd "$mod" && "$go_cmd" mod tidy)
done
