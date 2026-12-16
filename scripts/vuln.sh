#!/usr/bin/env bash
# Report reachable vulnerabilities with govulncheck in each Go module.
# The report writes to bin/reports/. With VULN_STRICT=1, a reachable
# vulnerability makes the script fail. Phase 4 of the plan sets VULN_STRICT=1.
#
# The source scan of the main module needs 17 GB of memory. With
# VULN_MODE=binary, the script builds the program and scans it, with 0.2 GB. This
# scan finds each vulnerable function that the linker puts in the program. The
# build must keep the symbols. Without them, the scan gives false results.
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
cd "$root"

vc_cmd="${GOVULNCHECK:-govulncheck}"
strict="${VULN_STRICT:-0}"
mode="${VULN_MODE:-source}"
case "$mode" in
  source | binary) ;;
  *) echo "FAIL  VULN_MODE must be source or binary, not $mode" >&2; exit 2 ;;
esac
# shellcheck source=scripts/common.sh
source "$root/scripts/common.sh"
mkdir -p bin/reports

# scan MODULE: write the report of one module to the standard output.
scan() {
  if [[ "$mode" == "binary" && "$1" == "." ]]; then
    "${GO:-go}" build -trimpath -o "$tmp/miso" . && "$vc_cmd" -mode=binary "$tmp/miso"
  else
    (cd "$1" && "$vc_cmd" ./...)
  fi
}

tmp="$(mktemp -d)"
trap 'rm -rf -- "${tmp:?}"' EXIT

status=0
for mod in "${go_modules[@]}"; do
  echo "==> govulncheck: module $mod"
  name="$(basename "$(cd "$mod" && pwd)")"
  scan "$mod" > "bin/reports/govulncheck-$name.txt" 2>&1 || status=1
  grep -E '^Your code is affected|^No vulnerabilities found|^Vulnerability #' "bin/reports/govulncheck-$name.txt" | tail -n 1 || true
done

if [[ "$status" -ne 0 && "$strict" == "1" ]]; then
  echo "FAIL  govulncheck found reachable vulnerabilities (see bin/reports/)"
  exit 1
fi
exit 0
