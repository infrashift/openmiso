#!/usr/bin/env bash
# Compare the installed tools with tools.lock.
set -euo pipefail

tools="${TOOLS:-$(cd "$(dirname "$0")/.." && pwd)/.tools}"

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/.." && pwd)"
lock() { "$here/lock-value.sh" "$1" "$repo/tools.lock"; }

fail=0
pass() { printf 'PASS  %s\n' "$1"; }
bad()  { printf 'FAIL  %s\n' "$1"; fail=1; }

go_cmd="${GO:-$tools/go/bin/go}"
want_go="$(lock GO_VERSION)"
have_go="$("$go_cmd" env GOVERSION 2>/dev/null || echo absent)"
if [[ "$have_go" == "$want_go" ]]; then pass "go $have_go"; else bad "go '$have_go' != '$want_go'"; fi

if [[ "$("$go_cmd" env GOTOOLCHAIN 2>/dev/null)" == "local" ]]; then
  pass "GOTOOLCHAIN=local"
else
  bad "GOTOOLCHAIN is '$("$go_cmd" env GOTOOLCHAIN 2>/dev/null)', want 'local'"
fi

gl_cmd="${GOLANGCI_LINT:-$tools/bin/golangci-lint}"
want_gl="$(lock GOLANGCI_LINT_VERSION)"
have_gl="$("$gl_cmd" --version 2>/dev/null | sed -n 's/.*version \([0-9][0-9.]*\).*/\1/p' | head -n 1 || true)"
if [[ "$have_gl" == "$want_gl" ]]; then pass "golangci-lint $have_gl"; else bad "golangci-lint '${have_gl:-absent}' != '$want_gl'"; fi

zm_cmd="${ZMAKE:-$tools/bin/zmake}"
want_zm="$(lock ZMAKE_COMMIT)"
have_zm="$("$zm_cmd" --version 2>/dev/null | sed -n 's/^zmake [^ ]* (\(.*\))$/\1/p' || true)"
if [[ "$have_zm" == "$want_zm" ]]; then pass "zmake $want_zm"; else bad "zmake '${have_zm:-absent}' != '$want_zm'"; fi

okfw_cmd="${OKFW:-$tools/bin/okfw}"
want_okfw="$(lock OKFW_VERSION)"
have_okfw="$("$okfw_cmd" --version 2>/dev/null | awk '{ print $NF }' || true)"
if [[ "$have_okfw" == "$want_okfw" ]]; then pass "okfw $have_okfw"; else bad "okfw '${have_okfw:-absent}' != '$want_okfw'"; fi

sem_cmd="${SEMSCOPE:-$tools/bin/semscope}"
want_sem="$(lock SEMSCOPE_COMMIT)"
have_sem="$("$sem_cmd" version 2>/dev/null | awk '/^commit:/ { print $2 }' || true)"
if [[ "$have_sem" == "$want_sem" ]]; then pass "semscope $have_sem"; else bad "semscope '${have_sem:-absent}' != '$want_sem'"; fi

lex_cmd="${LEXISCOPE:-$tools/bin/lexiscope}"
want_lex="$(lock LEXISCOPE_COMMIT)"
have_lex="$("$lex_cmd" version 2>/dev/null | sed -n 's/.*commit: \([0-9a-f]*\).*/\1/p' || true)"
if [[ "$have_lex" == "$want_lex" ]]; then pass "lexiscope $have_lex"; else bad "lexiscope '${have_lex:-absent}' != '$want_lex'"; fi

sc_cmd="${SHELLCHECK:-$tools/bin/shellcheck}"
want_sc="$(lock SHELLCHECK_VERSION)"
have_sc="v$("$sc_cmd" --version 2>/dev/null | awk '/^version:/ { print $2 }')"
if [[ "$have_sc" == "$want_sc" ]]; then pass "shellcheck $have_sc"; else bad "shellcheck '$have_sc' != '$want_sc'"; fi

whac_cmd="${WHAC:-$tools/bin/whac}"
want_whac="$(lock WHAC_COMMIT)"
have_whac="$("$whac_cmd" version 2>/dev/null | sed -n 's/.*commit \([0-9a-f]*\).*/\1/p' || true)"
if [[ "$have_whac" == "$want_whac" ]]; then pass "whac $have_whac"; else bad "whac '${have_whac:-absent}' != '$want_whac'"; fi

vc_cmd="${GOVULNCHECK:-$tools/bin/govulncheck}"
want_vc="$(lock GOVULNCHECK_VERSION)"
have_vc="$("$vc_cmd" -version 2>/dev/null | awk '/^Scanner:/ { print $2 }' | sed 's/^govulncheck@//' || true)"
if [[ "$have_vc" == "$want_vc" ]]; then pass "govulncheck $have_vc"; else bad "govulncheck '${have_vc:-absent}' != '$want_vc'"; fi

gts_cmd="${GOTESTSUM:-$tools/bin/gotestsum}"
want_gts="$(lock GOTESTSUM_VERSION)"
have_gts="$("$gts_cmd" --version 2>/dev/null | awk '{ print $3 }' || true)"
if [[ "$have_gts" == "$want_gts" ]]; then pass "gotestsum $have_gts"; else bad "gotestsum '${have_gts:-absent}' != '$want_gts'"; fi

# The protobuf generators. Three of them print no version, so the check reads
# the stamp that install-tools.sh writes for each one.
for gen in buf:BUF_VERSION protoc-gen-go:PROTOC_GEN_GO_VERSION \
  protoc-gen-go-grpc:PROTOC_GEN_GO_GRPC_VERSION protoc-go-inject-tag:PROTOC_GO_INJECT_TAG_VERSION \
  protoc-gen-go-binary:PROTOC_GEN_GO_BINARY_VERSION; do
  name="${gen%%:*}"
  want_gen="$(lock "${gen#*:}")"
  have_gen="$(cat "$tools/.stamps/$name" 2>/dev/null || true)"
  if [[ "$have_gen" == "$want_gen" && -x "$tools/bin/$name" ]]; then pass "$name $have_gen"; else bad "$name '${have_gen:-absent}' != '$want_gen'"; fi
done
for gen in mog:MOG_VERSION deep-copy:DEEP_COPY_VERSION; do
  name="${gen%%:*}"
  want_gen="$(lock "${gen#*:}")+$(lock GENERATOR_X_TOOLS_VERSION)"
  have_gen="$(cat "$tools/.stamps/$name" 2>/dev/null || true)"
  if [[ "$have_gen" == "$want_gen" && -x "$tools/bin/$name" ]]; then pass "$name $have_gen"; else bad "$name '${have_gen:-absent}' != '$want_gen'"; fi
done

want_vault="$(lock VAULT_VERSION)"
have_vault="$("$tools/bin/vault" version 2>/dev/null | sed -n '1s/^[A-Za-z]* v\([0-9.]*\).*/\1/p' || true)"
if [[ "$have_vault" == "$want_vault" ]]; then pass "vault $have_vault"; else bad "vault '${have_vault:-absent}' != '$want_vault'"; fi

exit "$fail"
