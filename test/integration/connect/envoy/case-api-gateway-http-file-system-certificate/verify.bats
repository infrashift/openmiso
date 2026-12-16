#!/usr/bin/env bats
# SPDX-License-Identifier: MPL-2.0

load helpers

CERT_DIR=/workdir/primary/data/certs

@test "api gateway proxy admin is up on :20000" {
  retry_default curl -f -s localhost:20000/stats -o /dev/null
}

@test "api gateway should have been accepted and not conflicted" {
  assert_config_entry_status Accepted True Accepted primary api-gateway api-gateway
  assert_config_entry_status Conflicted False NoConflict primary api-gateway api-gateway
}

@test "api gateway should have healthy endpoints for s1" {
  assert_config_entry_status Bound True Bound primary http-route api-gateway-route-one
  assert_upstream_has_endpoints_in_status 127.0.0.1:20000 s1 HEALTHY 1
}

@test "api gateway should connect to s1 with a certificate from a file" {
  run retry_long curl -s -f -d hello --cacert $CERT_DIR/one.crt \
    --resolve one.example.com:9999:127.0.0.1 https://one.example.com:9999
  [ "$status" -eq 0 ]
  [[ "$output" == *"hello"* ]]
}

@test "api gateway should select the certificate with the SNI" {
  assert_cert_has_cn localhost:9999 one.example.com
  assert_cert_has_cn localhost:9999 two.example.com
  assert_cert_has_cn localhost:9999 inline.example.com
}

@test "api gateway should use the first certificate for an unknown host" {
  assert_cert_has_cn localhost:9999 one.example.com other.example.com
}

@test "api gateway should use a new certificate after a move of the files" {
  mv $CERT_DIR/new/one.key $CERT_DIR/one.key
  mv $CERT_DIR/new/one.crt $CERT_DIR/one.crt
  retry_default assert_cert_has_cn localhost:9999 renewed.example.com one.example.com
  assert_cert_has_cn localhost:9999 two.example.com
}
