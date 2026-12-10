#!/usr/bin/env bash
# Count the lines of the files that git tracks, in five groups.
# The groups are: handwritten Go, Go tests, generated Go, other text and binary files.
# The OKF wiki LOC concept records the result of each phase.
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
cd "$root"
# shellcheck source=scripts/common.sh
source "$root/scripts/common.sh"

count_lines() {
  # Read NUL-separated file names on stdin. Print the sum of their lines.
  xargs -0 -r cat -- 2>/dev/null | wc -l | tr -d ' '
}

go_all() { git ls-files -z -- '*.go'; }
is_generated() { grep -zE "$gen_re"; }

hand=$(go_all | grep -zvE '_test\.go$' | grep -zvE "$gen_re" | count_lines)
tests=$(go_all | grep -zE '_test\.go$' | count_lines)
gen=$(go_all | is_generated | count_lines || echo 0)
text=$(git ls-files -z | grep -zvE '\.go$' | xargs -0 -r grep -lIZ -e '' -- 2>/dev/null | count_lines)
binary=$(git ls-files -z | xargs -0 -r grep -LIZ -e '' -- 2>/dev/null | tr '\0' '\n' | grep -c . || true)
files=$(git ls-files | wc -l | tr -d ' ')

printf '%-24s %10s\n' "handwritten Go" "$hand" "Go tests" "$tests" "generated Go" "$gen" \
  "other text lines" "$text" "binary files" "$binary" "tracked files" "$files"
