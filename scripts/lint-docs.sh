#!/usr/bin/env bash
# Check documents and Go comments against ASD-STE100 with lexiscope.
# The script always checks the OKF wiki and docs/. For other files, it checks
# the files that changed after the fork commit, and the paths in .lint-clean.
# The script writes a SARIF 2.1.0 report to bin/reports/lexiscope.sarif.
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
cd "$root"

tools="${TOOLS:-$root/.tools}"
lex_cmd="${LEXISCOPE:-$tools/bin/lexiscope}"
# shellcheck source=scripts/common.sh
source "$root/scripts/common.sh"
report_dir="${LEXISCOPE_REPORT_DIR:-bin/reports}"
mkdir -p "$report_dir"

# Technical terms of the OpenMiso domain. lexiscope accepts these words.
terms=(
  keyring Keyring isolation authentication registration specification
  regression integration encryption rotation replication admission
  submission voting namespace Namespace partition Partition configuration
  reflection intention Intention catalog Catalog gossip mesh proxy sidecar
  datacenter Datacenter federation peering autopilot snapshot management
  distribution transaction normalization terminating decision enforcement
  authorization usage Usage expiration destination precedence deregistration
  dialing pending establishment deletion signing validation election tracing routing detection
)

args=(--fail-on warning)
for t in "${terms[@]}"; do args+=(--allow-term "$t"); done

# okfw install writes CLAUDE.md and .claude/. The scans skip them.
# CHANGELOG-HASHICORP-CONSUL-1.16.3.md is the Consul changelog as HashiCorp
# wrote it. It is an archive: do not change it. The scans skip it.
go_cmd="${GO:-$tools/go/bin/go}"
status=0

# Full scan: the wiki, docs/ and the paths in .lint-clean. All findings count.
full=(.okfw)
[[ -d docs ]] && full+=(docs)
if [[ -r .lint-clean ]]; then
  while IFS= read -r p; do
    [[ -n "$p" && "${p:0:1}" != "#" && -e "$p" ]] && full+=("$p")
  done < .lint-clean
fi
echo "==> lexiscope: full scan of the wiki, docs and clean paths"
"$lex_cmd" scan --format sarif --sarif-version 2.1.0 -o "$report_dir/lexiscope.sarif" "${args[@]}" "${full[@]}" || true
"$lex_cmd" scan "${args[@]}" "${full[@]}" || status=1

# Ratchet scan: the other Markdown and Go files that changed after the fork
# commit. The ratchet tool keeps only the findings on changed lines.
changed=()
while IFS= read -r p; do
  [[ -n "$p" && -e "$p" ]] && changed+=("$p")
done < <( { git diff --name-only --diff-filter=AMR "$fork_base" -- '*.md' '*.go'; git ls-files --others --exclude-standard -- '*.md' '*.go'; } \
  | grep -vE '^(\.okfw|docs|\.claude)/|^CLAUDE\.md$|^CHANGELOG-HASHICORP-CONSUL-1\.16\.3\.md$' \
  | grep -vE "$gen_re" | sort -u)

if [[ ${#changed[@]} -gt 0 ]]; then
  echo "==> lexiscope: ratchet scan of ${#changed[@]} changed file(s)"
  sarif="$report_dir/lexiscope-changed.sarif"
  "$lex_cmd" scan --format sarif --sarif-version 2.1.0 -o "$sarif" "${args[@]}" "${changed[@]}" || true
  (cd tools && "$go_cmd" run ./ratchet -base "$fork_base" -sarif "$root/$sarif" -fail-on warning -imports "$root/.lint-import") || status=1
fi

exit "$status"
