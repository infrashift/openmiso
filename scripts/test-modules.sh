#!/usr/bin/env bash
# Run the unit tests of each Go module other than the main module. Each of
# these modules has its own go.mod, so the package groups of ci/test-core.json
# cannot hold them.
# Usage: scripts/test-modules.sh [MODULE...]
# SPDX-License-Identifier: MPL-2.0
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
cd "$root"
# shellcheck source=scripts/common.sh
source "$root/scripts/common.sh"

gotestsum_cmd="${GOTESTSUM:-${TOOLS:-$root/.tools}/bin/gotestsum}"

# The api and sdk tests start "consul" from PATH. Put the binary of this tree
# and the pinned test servers first, so that the tests never run a different
# build.
[[ -x bin/consul ]] || { echo "bin/consul is missing: run 'zmake dev' first" >&2; exit 2; }
export PATH="$root/bin:${TOOLS:-$root/.tools}/bin:$PATH"
export CI="${CI:-true}"
umask 0022

mods=("$@")
if [[ ${#mods[@]} -eq 0 ]]; then
  for m in "${go_modules[@]}"; do
    [[ "$m" != "." ]] && mods+=("$m")
  done
fi

reports="$root/bin/reports"
mkdir -p "$reports"
status=0
for mod in "${mods[@]}"; do
  name="${mod//\//-}"
  rerun_report="$reports/test-reruns-$name.txt"
  : > "$rerun_report"
  echo "==> go test: module $mod"
  (
    cd "$mod"
    "$gotestsum_cmd" --format=pkgname-and-test-fails \
      --rerun-fails=2 --rerun-fails-abort-on-data-race \
      --rerun-fails-report="$rerun_report" \
      --junitfile="$reports/junit-$name.xml" \
      --packages=./... -- \
      -count=1 -timeout=30m
  ) || status=$?
  if [[ -s "$rerun_report" ]]; then
    echo "NOTE  flaky tests passed on a rerun. See $rerun_report:" >&2
    cat "$rerun_report" >&2
  fi
done
exit "$status"
