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
# depend on timing. run-tests.sh runs it again up to 2 times.
echo "==> go test: groups $*"
scripts/run-tests.sh "${*// /-}" "${pkgs[@]}" -- -timeout=30m -tags "${GO_TAGS:-}"
