#!/usr/bin/env bash
# Run the unit tests of the package groups in ci/test-core.json.
# Usage: scripts/test.sh GROUP...
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
cd "$root"

go_cmd="${GO:-go}"
[[ $# -gt 0 ]] || { echo "usage: scripts/test.sh GROUP..." >&2; exit 2; }

pkgs=()
for group in "$@"; do
  read -r -a list <<<"$(GO="$go_cmd" scripts/missing.sh ci/test-core.json "$group")"
  for p in "${list[@]}"; do
    # A group can name a package that a removal phase deleted. Skip it.
    if [[ -d "${p%/...}" ]]; then pkgs+=("$p"); fi
  done
done

# sdk/testutil.NewTestServerConfigT runs the "miso" binary that it finds on
# PATH. The tests of the vault CA provider run the OpenBao "bao" binary from
# PATH. Put the binary of this tree and the pinned OpenBao test server first,
# so that the tests never run a different build.
[[ -x bin/miso ]] || { echo "bin/miso is missing: run 'zmake dev' first" >&2; exit 2; }
export PATH="$root/bin:${TOOLS:-$root/.tools}/bin:$PATH"

# Consul 1.16.3 CI set CI to true. Some tests change their timing when CI is
# true. Some tests expect the umask 0022.
export CI="${CI:-true}"
umask 0022

# Consul 1.16.3 CI ran a failed test again, up to 3 times, because some tests
# depend on timing. This script runs it again up to 2 times. A test that
# passes on a second run is flaky. The rerun report lists each flaky test. Add
# each one to the bug register in the OKF wiki. A data race stops the reruns.
gotestsum_cmd="${GOTESTSUM:-${TOOLS:-$root/.tools}/bin/gotestsum}"
reports="bin/reports"
mkdir -p "$reports"
rerun_report="$reports/test-reruns-${*// /-}.txt"
: > "$rerun_report"

echo "==> go test: groups $*"
status=0
"$gotestsum_cmd" --format=pkgname-and-test-fails \
  --rerun-fails=2 --rerun-fails-abort-on-data-race \
  --rerun-fails-report="$rerun_report" \
  --junitfile="$reports/junit-${*// /-}.xml" \
  --packages="${pkgs[*]}" -- \
  -count=1 -timeout=30m -tags "${GO_TAGS:-}" || status=$?

if [[ -s "$rerun_report" ]]; then
  echo "NOTE  flaky tests passed on a rerun. See $rerun_report:" >&2
  cat "$rerun_report" >&2
fi
exit "$status"
