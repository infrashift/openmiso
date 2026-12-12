#!/usr/bin/env bash
# Run the tests of the OIDC and JWT auth methods against a real Ory Hydra.
# The script starts Hydra in a container, runs the Hydra tests and stops the
# container. Without the container the tests skip.
# Usage: scripts/test-oidc.sh
# Environment:
#   CONTAINER_ENGINE  the container program (default: podman)
#   GO                the go program (default: go)
# SPDX-License-Identifier: MPL-2.0
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
cd "$root"
go="${GO:-go}"

scripts/oidc-test-idp.sh start
trap 'scripts/oidc-test-idp.sh stop' EXIT
eval "$(scripts/oidc-test-idp.sh env)"

"$go" test -count=1 -run 'Hydra' \
  ./internal/go-sso/oidcauth/ \
  ./agent/consul/
