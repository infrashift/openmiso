#!/usr/bin/env bash
# Run golangci-lint in strict mode on each Go module of the repository.
#
# golangci-lint reports only the issues on the lines in a patch. The ratchet
# tool writes the patch: the lines that changed after the fork commit, the
# lines that changed after the import of each path in .lint-import, and all
# Go files under each path in .lint-clean.
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
cd "$root"

tools="${TOOLS:-$root/.tools}"
go_cmd="${GO:-$tools/go/bin/go}"
gl_cmd="${GOLANGCI_LINT:-$tools/bin/golangci-lint}"
go_bin_dir="$(dirname "$go_cmd")"

# shellcheck source=scripts/common.sh
source "$root/scripts/common.sh"
report_dir="bin/reports"
mkdir -p "$report_dir"
patch="$root/$report_dir/golangci-new.patch"
(cd tools && "$go_cmd" run ./ratchet -base "$fork_base" -patch \
  -imports "$root/.lint-import" -clean "$root/.lint-clean") > "$patch"

status=0
for mod in "${go_modules[@]}"; do
  echo "==> golangci-lint: module $mod"
  (cd "$mod" && PATH="$go_bin_dir:$PATH" "$gl_cmd" run --config "$root/.golangci.yml" \
    --new-from-patch "$patch" ./...) || status=1
done
exit "$status"
