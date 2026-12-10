#!/usr/bin/env bash
# Scan for secrets with whac.
#   1. The work tree: the ratchet tool keeps only the findings on lines that
#      changed after the fork commit. A finding of any severity fails.
#   2. The git history of the fork: the commits after the fork commit.
# The inherited Consul tree holds test keys and example values. The ratchet
# keeps them out of the gate. Phase 1 removes the docs and the demo keys.
# The script writes SARIF reports to bin/reports/.
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
cd "$root"

tools="${TOOLS:-$root/.tools}"
whac_cmd="${WHAC:-$tools/bin/whac}"
go_cmd="${GO:-$tools/go/bin/go}"
# shellcheck source=scripts/common.sh
source "$root/scripts/common.sh"
report_dir="bin/reports"
mkdir -p "$report_dir"
status=0

echo "==> whac: work tree (ratchet)"
# Exit status 1 means findings, which the ratchet filters. Exit status 2 means
# an error, for example a bad allowlist. Remove the old report first, so that
# the ratchet never reads the report of an earlier run.
rm -f -- "$report_dir/whac.sarif"
whac_status=0
"$whac_cmd" scan --format sarif --output "sarif=$report_dir/whac.sarif" . >/dev/null || whac_status=$?
if [[ "$whac_status" -gt 1 ]]; then
  echo "whac: the work tree scan failed with exit status $whac_status" >&2
  exit "$whac_status"
fi
(cd tools && "$go_cmd" run ./ratchet -base "$fork_base" -sarif "$root/$report_dir/whac.sarif" -fail-on warning -imports "$root/.lint-import") || status=1

echo "==> whac: git history after $fork_base"
"$whac_cmd" scan --git="$fork_base..HEAD" --output "sarif=$report_dir/whac-git.sarif" . || status=1

exit "$status"
