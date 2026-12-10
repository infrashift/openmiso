#!/usr/bin/env bash
# Check Go code against the NASA Power of 10 rules with semscope.
#
# The script makes two scans:
#   1. A full scan of each Go path in .lint-clean. All findings count.
#   2. A scan of the Go files that changed after the fork commit. The ratchet
#      tool keeps only the findings on changed lines. For a path in
#      .lint-import, only the lines that changed after its import count.
# The script writes SARIF 2.1.0 reports to bin/reports/.
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
cd "$root"

tools="${TOOLS:-$root/.tools}"
sem_cmd="${SEMSCOPE:-$tools/bin/semscope}"
go_cmd="${GO:-$tools/go/bin/go}"
# shellcheck source=scripts/common.sh
source "$root/scripts/common.sh"
report_dir="${SEMSCOPE_REPORT_DIR:-bin/reports}"
mkdir -p "$report_dir"

rules=(-r nasa-p10 -r .semscope)
status=0

clean=()
if [[ -r .lint-clean ]]; then
  while IFS= read -r p; do
    [[ -n "$p" && "${p:0:1}" != "#" && -e "$p" ]] && clean+=("$p")
  done < .lint-clean
fi
if [[ ${#clean[@]} -gt 0 ]]; then
  echo "==> semscope: full scan of the clean paths"
  "$sem_cmd" scan "${rules[@]}" --fail-level error "${clean[@]}" || status=1
fi

changed=()
while IFS= read -r p; do
  [[ -n "$p" && -e "$p" ]] && changed+=("$p")
done < <( { git diff --name-only --diff-filter=AMR "$fork_base" -- '*.go'; git ls-files --others --exclude-standard -- '*.go'; } \
  | grep -vE '_test\.go$' | grep -vE "$gen_re" | sort -u)

if [[ ${#changed[@]} -gt 0 ]]; then
  echo "==> semscope: ratchet scan of ${#changed[@]} changed file(s)"
  sarif="$report_dir/semscope-changed.sarif"
  "$sem_cmd" scan "${rules[@]}" --fail-level none --format sarif -o "$sarif" "${changed[@]}"
  (cd tools && "$go_cmd" run ./ratchet -base "$fork_base" -sarif "$root/$sarif" -fail-on error -imports "$root/.lint-import") || status=1
fi

exit "$status"
