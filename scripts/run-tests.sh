#!/usr/bin/env bash
# Run the Go tests of some packages in the current directory with gotestsum,
# and run each failed test again, up to 2 times.
# Usage: scripts/run-tests.sh NAME PACKAGE... [-- GO_TEST_ARGUMENT...]
# NAME is the name of the reports in bin/reports/.
#
# A test that passes on a second run is flaky. The rerun report lists each
# flaky test. Add each one to the bug register in the OKF wiki. A data race
# stops the reruns.
# SPDX-License-Identifier: MPL-2.0
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/.." && pwd)"
gotestsum_cmd="${GOTESTSUM:-${TOOLS:-$root/.tools}/bin/gotestsum}"
reports="$root/bin/reports"
mkdir -p "$reports"

[[ $# -ge 2 ]] || { echo "usage: scripts/run-tests.sh NAME PACKAGE... [-- ARGUMENT...]" >&2; exit 2; }
name="$1"
shift
packages=()
while [[ $# -gt 0 && "$1" != "--" ]]; do
  packages+=("$1")
  shift
done
[[ $# -eq 0 ]] || shift
arguments=("$@")

# run_once NAME PACKAGE...: run the tests of the packages.
run_once() {
  local report="$1" rc=0
  shift
  local reruns="$reports/test-reruns-$report.txt"
  : > "$reruns"
  "$gotestsum_cmd" --format=pkgname-and-test-fails \
    --rerun-fails=2 --rerun-fails-abort-on-data-race \
    --rerun-fails-report="$reruns" \
    --junitfile="$reports/junit-$report.xml" \
    --jsonfile-timing-events="$reports/test-$report.json" \
    --packages="$*" -- -count=1 "${arguments[@]}" || rc=$?
  if [[ "$rc" -eq 0 && -s "$reruns" ]]; then
    echo "NOTE  flaky tests passed on a rerun. See $reruns:" >&2
    cat "$reruns" >&2
  fi
  return "$rc"
}

run_once "$name" "${packages[@]}"

# When a package fails but none of its tests fails, for example in TestMain,
# gotestsum starts it again with no test and reports a pass. So run each of
# these packages again in full.
mapfile -t stopped < <("$here/failed-packages.sh" "$reports/test-$name.json")
[[ ${#stopped[@]} -gt 0 ]] || exit 0
echo "NOTE  these packages failed before their tests ran: ${stopped[*]}" >&2
run_once "$name-again" "${stopped[@]}"
if [[ -n "$("$here/failed-packages.sh" "$reports/test-$name-again.json")" ]]; then
  echo "FAIL  a package failed again before its tests ran" >&2
  exit 1
fi
