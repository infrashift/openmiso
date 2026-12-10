#!/usr/bin/env bash
# Fail when gofmt would change a tracked Go file.
# The check skips generated files, because a generator writes them.
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
cd "$root"

go_cmd="${GO:-go}"
gofmt_cmd="$("$go_cmd" env GOROOT)/bin/gofmt"

unformatted="$(git ls-files -z -- '*.go' \
  | grep -zvE '(\.generated\.go|\.pb\.go|bindata_assetfs\.go)$' \
  | xargs -0 -r "$gofmt_cmd" -l)"

if [[ -n "$unformatted" ]]; then
  echo "gofmt must format these files:"
  echo "$unformatted"
  exit 1
fi
