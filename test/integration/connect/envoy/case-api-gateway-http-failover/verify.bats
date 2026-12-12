#!/usr/bin/env bats

load helpers

@test "api gateway proxy admin is up on :20000" {
  retry_default curl -f -s localhost:20000/stats -o /dev/null
}

@test "api gateway should have been accepted and not conflicted" {
  assert_config_entry_status Accepted True Accepted primary api-gateway api-gateway
  assert_config_entry_status Conflicted False NoConflict primary api-gateway api-gateway
  assert_config_entry_status Bound True Bound primary http-route api-gateway-route-one
}

@test "api gateway should have an aggregate failover cluster for s1" {
  run retry_default sh -c "curl -s -f localhost:20000/config_dump | jq -e '[.configs[] | select(.[\"@type\"] == \"type.googleapis.com/envoy.admin.v3.ClustersConfigDump\") | .dynamic_active_clusters[].cluster | select(.cluster_type.name == \"envoy.clusters.aggregate\")] | length > 0'"
  [ "$status" -eq 0 ]
}

# Each failover target cluster has the name of the chain of s1. Target 0 is s1
# and target 1 is s2.
@test "api gateway should have healthy endpoints for s1 and s2" {
  assert_upstream_has_endpoints_in_status 127.0.0.1:20000 failover-target~0~s1 HEALTHY 1
  assert_upstream_has_endpoints_in_status 127.0.0.1:20000 failover-target~1~s1 HEALTHY 1
}

@test "api gateway should route to s1" {
  retry_long assert_expected_fortio_name s1 localhost 9999
}

@test "api gateway should fail over to s2 when s1 is in maintenance" {
  run curl -s -f -X PUT "localhost:8500/v1/agent/service/maintenance/s1?enable=true&reason=failover-test"
  [ "$status" -eq 0 ]
  retry_long assert_expected_fortio_name s2 localhost 9999
}

@test "api gateway proxy is still up after the failover" {
  retry_default curl -f -s localhost:20000/ready
  run sh -c "curl -s -f localhost:20000/server_info | jq -r .state"
  [ "$output" == "LIVE" ]
}
