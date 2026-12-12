#!/usr/bin/env bash
# Start or stop the test OpenID Connect provider: an Ory Hydra container with
# an in-memory database and no token hook. The OIDC and JWT auth method tests
# use it.
# Usage: scripts/oidc-test-idp.sh start|stop|env
#   start  start the container and wait until Hydra is ready
#   stop   stop and remove the container
#   env    print the environment variables of the tests
# Environment:
#   CONTAINER_ENGINE        the container program (default: podman)
#   MISO_TEST_HYDRA_PUBLIC  the host port of the public API (default: 5744)
#   MISO_TEST_HYDRA_ADMIN   the host port of the admin API (default: 5745)
# SPDX-License-Identifier: MPL-2.0
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/.." && pwd)"
engine="${CONTAINER_ENGINE:-podman}"
name="miso-test-hydra"
public="${MISO_TEST_HYDRA_PUBLIC:-5744}"
admin="${MISO_TEST_HYDRA_ADMIN:-5745}"
issuer="http://127.0.0.1:${public}/"

print_env() {
  echo "export MISO_TEST_OIDC_ISSUER=${issuer}"
  echo "export MISO_TEST_OIDC_ADMIN_URL=http://127.0.0.1:${admin}"
}

start() {
  local image secret
  image="$("$here/lock-value.sh" HYDRA_IMAGE "$repo/tools.lock")"
  "$engine" rm -f "$name" >/dev/null 2>&1 || true
  # The system secret encrypts the data in memory. A new value at each start
  # is correct, because the data does not stay after a stop.
  secret="$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n')"
  # The login and consent URLs are not used. The tests accept each challenge
  # through the admin API.
  "$engine" run -d --name "$name" \
    -p "127.0.0.1:${public}:4444" -p "127.0.0.1:${admin}:4445" \
    -e DSN=memory \
    -e "SECRETS_SYSTEM=${secret}" \
    -e "URLS_SELF_ISSUER=${issuer}" \
    -e "URLS_LOGIN=http://127.0.0.1:${public}/unused/login" \
    -e "URLS_CONSENT=http://127.0.0.1:${public}/unused/consent" \
    -e STRATEGIES_ACCESS_TOKEN=opaque \
    "$image" serve all --dev >/dev/null

  local _
  for _ in $(seq 1 60); do
    if curl -fs "http://127.0.0.1:${admin}/health/ready" >/dev/null &&
       curl -fs "${issuer}.well-known/openid-configuration" >/dev/null; then
      echo "Hydra is ready: issuer ${issuer}" >&2
      return 0
    fi
    sleep 0.5
  done
  "$engine" logs --tail 20 "$name" >&2 || true
  echo "FAIL  Hydra did not become ready in 30 seconds" >&2
  return 1
}

stop() {
  "$engine" rm -f "$name" >/dev/null 2>&1 || true
}

case "${1:-}" in
  start) start ;;
  stop) stop ;;
  env) print_env ;;
  *) echo "usage: $0 start|stop|env" >&2; exit 2 ;;
esac
