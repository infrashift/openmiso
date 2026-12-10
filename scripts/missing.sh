#!/usr/bin/env bash
# Build tools/missing and run it at the repository root.
# Usage: scripts/missing.sh FILE [GROUP]
# SPDX-License-Identifier: MPL-2.0
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
cd "$root"

go_cmd="${GO:-go}"
mkdir -p bin/tools
(cd tools && "$go_cmd" build -o "$root/bin/tools/missing" ./missing)
exec bin/tools/missing "$@"
