#!/usr/bin/env bash
# Run the Envoy integration cases in test/integration/connect/envoy. The
# cases run in containers. The default container engine is podman.
# Usage: scripts/test-envoy-integ.sh [CASE...]
# Environment:
#   ENVOY_VERSION     the Envoy version of the proxies (default: the newest
#                     supported version)
#   XDS_TARGET        "server" or "client" (default: server)
#   CONTAINER_ENGINE  the container program (default: podman)
# SPDX-License-Identifier: MPL-2.0
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
cd "$root"

[[ -x bin/miso ]] || { echo "bin/miso is missing: run 'zmake dev' first" >&2; exit 2; }
engine="${CONTAINER_ENGINE:-podman}"
command -v "$engine" >/dev/null || { echo "$engine is not on the PATH" >&2; exit 2; }

# The default cases cover a sidecar, L7 traffic, each gateway type, SDS, two
# datacenters and an Envoy extension.
cases=("$@")
if [[ ${#cases[@]} -eq 0 ]]; then
  cases=(
    case-basic
    case-http
    case-grpc
    case-l7-intentions
    case-lua
    case-api-gateway-http-simple
    case-api-gateway-http-failover
    case-api-gateway-tcp-simple
    case-api-gateway-http-file-system-certificate
    case-ingress-gateway-simple
    case-ingress-gateway-sds
    case-terminating-gateway-simple
    case-gateways-local
    case-gateways-remote
  )
fi

run_pattern="^TestEnvoy\$/^($(IFS='|'; echo "${cases[*]}"))\$"

export ENVOY_VERSION="${ENVOY_VERSION:-1.40.2}"
export XDS_TARGET="${XDS_TARGET:-server}"
export CONTAINER_ENGINE="$engine"

echo "==> Envoy ${ENVOY_VERSION}, xDS target ${XDS_TARGET}, ${engine}: ${cases[*]}"
"${GO:-go}" test -tags integration -count=1 -timeout 90m -v \
  -run "$run_pattern" ./test/integration/connect/envoy
