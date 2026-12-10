#!/usr/bin/env bash
# Run Make targets with zmake, or with GNU Make when zmake is not available.
#
# Usage: scripts/run.sh TARGET... [NAME=VALUE...]
#
# This is the one entry point that a CI runner calls, on any forge. The
# script uses .tools/bin/zmake, and installs it from tools.lock first when it
# is missing. GNU Make runs the targets only when zmake cannot run on this
# box. A target that fails with zmake does not run again with GNU Make, so a
# real failure always shows.
set -euo pipefail

repo="$(cd "$(dirname "$0")/.." && pwd)"
zm="${ZMAKE:-$repo/.tools/bin/zmake}"
cd "$repo"

if [[ ! -x "$zm" ]]; then
  scripts/install-tools.sh zmake >&2 || echo "NOTE  could not install zmake" >&2
fi
if [[ -x "$zm" ]] && "$zm" --version >/dev/null 2>&1; then
  exec "$zm" "$@"
fi
echo "NOTE  zmake is not available; GNU Make runs the targets" >&2
exec make "$@"
