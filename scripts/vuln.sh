#!/usr/bin/env bash
# Report reachable vulnerabilities with govulncheck in each Go module.
# The report writes to bin/reports/. With VULN_STRICT=1, a reachable
# vulnerability makes the script fail. Phase 4 of the plan sets VULN_STRICT=1.
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
cd "$root"

vc_cmd="${GOVULNCHECK:-govulncheck}"
strict="${VULN_STRICT:-0}"
# shellcheck source=scripts/common.sh
source "$root/scripts/common.sh"
mkdir -p bin/reports

status=0
for mod in "${go_modules[@]}"; do
  echo "==> govulncheck: module $mod"
  name="$(basename "$(cd "$mod" && pwd)")"
  (cd "$mod" && "$vc_cmd" ./...) > "bin/reports/govulncheck-$name.txt" 2>&1 || status=1
  grep -E '^Your code is affected|^No vulnerabilities found|^Vulnerability #' "bin/reports/govulncheck-$name.txt" | tail -n 1 || true
done

if [[ "$status" -ne 0 && "$strict" == "1" ]]; then
  echo "FAIL  govulncheck found reachable vulnerabilities (see bin/reports/)"
  exit 1
fi
exit 0
