---
x-okfw-id: "01a260d9-0487-7a57-aa1a-cfbffab54603"
title: "Bug register"
type: "Register"
tags:
  - "bugs"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "Each upstream bug that applies to Consul 1.16.3 and each flaky test, with its priority and state."
---

# Bug register

## Scope

This register lists the bugs that apply to Consul 1.16.3, and the tests that pass only on a rerun.

## Sources

- The issues of the Consul repository, and the changelog lines of Consul 1.16.4 and later. Read the text only ([ADR-0001](/decisions/adr-0001-hard-fork-and-clean-room-policy--01a260d9041f.md)).
- The rerun reports of the test scripts (`bin/reports/test-reruns-*.txt`).

## Rules

- Write each fix clean-room, with a regression test.
- Priorities: 1 data loss, 2 security, 3 wrong result, 4 crash or stop, 5 speed, 6 cosmetic.
- Fix the bugs in the order of their priority.

## Register

| Reference | Component | Priority | Group | State |
|---|---|---|---|---|
| Local: `TestController_API/error_retries` fails under load, passes on a rerun (Phase 0) | `internal/controller` test | 6 | deletion | open: phase 2 removes the v2 resource API ([ADR-0015](/decisions/adr-0015-remove-the-experimental-v2-resource-api--01a260d9046a.md)) |
| Local: the `EnvoyExtensions` of `service-defaults` (Lua, property override) can change a proxy with only `service:write` (Phase 2c) | `agent/structs`, ACL | 2 | fixed | closed: Phase 2c, `TestServiceConfigEntry_CanWrite_EnvoyEscapeHatch` ([ADR-0020](/decisions/adr-0020-envoy-escape-hatches-and-extensions-need-mesh-write--01a262193822.md)) |
| Local: a remote JWKS cluster without `jwks_cluster` got the type `STATIC` with a host name, and Envoy rejected it (Phase 2c) | `agent/xds/clusters.go` | 3 | fixed | closed: Phase 2c, `TestMakeJWTProviderCluster_DNS` |
| Local: `TestAgentKeyring_ACL` fails under load, passes on a rerun (Phase 0) | `agent` test | 6 | to triage | open |
| Local: `TestAgent_HealthServicesACLEnforcement` fails under load, passes on a rerun (Phase 0) | `agent` test | 6 | to triage | open |
| Local: `TestHTTPHandlers_AgentMetrics_LogVerifier_Prometheus` fails when it runs after `TestHTTPHandlers_AgentMetrics_WAL_Prometheus` (Phase 0). The two tests and the leadership test use the same metric prefixes `agent_4` to `agent_6` in the global Prometheus registry. Consul 1.16.3 has the same fault | `agent` metrics tests | 6 | fix | fixed in Phase 1: each test uses its own prefixes |
| Local: `TestOperator_Usage` fails under load, passes on a rerun (Phase 0) | `agent` test | 6 | to triage | open |
| Local: `TestAgent_OneTwelveRPCMetrics` fails under load, passes on a rerun (Phase 0). Alone, it fails about 4 times in 6 at commit `2c0f52a` and after it: the `Status.Ping` RPC metric has the value 0. Cause: the RPC recorder cut the call time to whole microseconds, so a call shorter than 1 microsecond recorded 0 (Phase 3) | `agent/rpc/middleware` | 5 | fixed: the recorder keeps the nanoseconds; regression test `TestElapsedMilliseconds`. The test passes 8 of 8 runs | closed |
| Local: `TestNodesWatch` fails under load, passes on a rerun (Phase 0) | `api/watch` test | 6 | to triage | open |
| Local: `TestLabelsToAttributes/combinedLabels` fails one time, passes on a rerun (Phase 0) | `agent/hcp/telemetry` test | 6 | deletion | closed in Phase 1: the HCP link is gone ([ADR-0014](/decisions/adr-0014-remove-the-hcp-link-and-the-update-check--01a260d90465.md)) |
| Local: `TestSubscribeBackend_IntegrationWithServer_TLSReload` failed 3 times under load with the expired test CA. It passes alone with the new CA (Phase 0) | `agent/consul` test | 6 | to triage | open |
| Local: `TestConfigurator_AuthorizeInternalRPCServerConn` wrote `cert.pem` and `cert.key` into the package directory (Phase 0) | `tlsutil` test | 6 | fix | fixed in Phase 0: the test writes into `t.TempDir()` |
| Local: `TestSnapshot_Options` failed one time with "ACL system must be bootstrapped" under load average 11. It passes alone (Phase 1). `GET#02` failed one time and passed on the rerun at the end of Phase 2c | `agent` test | 6 | to triage | open |
| Local: the DNS answer limit tests (`TestDNS_ServiceLookup_ARecordLimits`, `TestDNS_ServiceLookup_AnswerLimits`, `TestDNS_TCP_and_UDP_Truncate`) fail under load, pass on a rerun (Phase 1) | `agent` DNS tests | 6 | to triage | open |
| Local: the blocking query tests (`TestAgent_Service`, `TestCatalogServiceNodes_MergeCentralConfigBlocking`, `TestHealthServiceNodes_MergeCentralConfigBlocking`, `TestHealthServiceNodes_NodeMetaFilter`) fail under load, pass on a rerun (Phase 1) | `agent` tests | 6 | to triage | open |
| Local: `TestAgent_JoinWAN_viaMeshGateway` stopped for 25 minutes under load average 15, and the `agent` package went past the 30-minute limit. It passes alone in 20 seconds (Phase 1) | `agent` test | 5 | to triage | open |
| Local: `TestAuthMethodUpdateCommand_config`, `TestAuthMethodUpdateCommand_k8s_noMerge` and `TestTokenDeleteCommand` fail under load, pass alone (Phase 1) | `command/acl` tests | 6 | to triage | open |
| Local: `TestOperatorBackend_TransferLeader` fails about 1 time in 6 at commit `e4eb1d2` and after it. The new leader is not elected before the retry stops (Phase 2) | `agent/consul` test | 6 | to triage | open |
| Local: `TestAgentKeyring_ACL` and `TestAgent_HealthServicesACLEnforcement` fail about 1 time in 6 at commit `e4eb1d2` and after it, also with a low load (Phase 2) | `agent` tests | 6 | to triage | open |
| Local: `agent/checks.TestCheck/should_pass_for_healthy_service` fails about 1 time in 10 at commit `52e4746` and after it. The gRPC health check of the test server does not answer in the 1s deadline under load (Phase 2b). At the end of Phase 2c, `should_pass_for_healthy_server` also failed one time in `zmake verify` and passed on the rerun | `agent/checks` test | 6 | to triage | open |
| Local: `TestHTTPHandlers_AgentMetrics_CACertExpiry_Prometheus` fails when it runs with `TestAgent_OneTwelveRPCMetrics`, and passes alone. The two tests share the global metrics sink (Phase 2b) | `agent` metrics test | 6 | to triage | open |
| Local: `TestHTTP_Peering_Integration`, `TestHealthServiceChecks_NodeMetaFilter` and `TestDNS_ServiceLookup_ARecordLimits/udp-edns-max` passed only on a rerun in the agent group at commit `15b5d5b`. Each one passed 5 times in 5 alone (Phase 2b) | `agent` tests | 6 | to triage | open |
| Local: `redirecttraffic.TestGenerateConfigFromFlags` and `instances.TestUsageInstances_formatNodesCounts` passed only on a rerun in the command group at commit `15b5d5b`. Each one passed 5 times in 5 alone (Phase 2b) | `command` tests | 6 | to triage | open |
| Local: `TestAPI_ClientTLSOptions/client_without_cert,_validation` failed with "connection reset by peer" or "broken pipe". In TLS 1.3 the client can write the request before the "certificate required" alert comes, and the test accepted only the alert (Phase 3) | `api` tests | 6 | fixed | closed: Phase 3, the test also accepts the two errors of a closed connection |
| Local: `/v1/agent/metrics` returns HTTP 500 "json: unsupported value: NaN" when a gauge has the value NaN, for example an autopilot gauge before the first autopilot run. `TestAPI_AgentMetrics` showed it in Phase 3 (Phase 3) | `agent/metrics` endpoint | 4 | to fix | open |
| Local: when two RPC calls need a new connection to the same server at the same time, the second call waits for the dial of the first. If that dial fails, the second call got only "lead thread didn't get connection" and the cause, for example a TLS error, was lost. `TestServer_TLSForceOutgoingToNoTLS` failed in about 1 of 6 runs because of this (Phase 3) | `agent/pool` | 4 | fixed: the waiting call now gets the dial error; regression test `TestConnPool_WaiterGetsLeadDialError` | closed |
| Local: `TestClient_LANReap` fails alone in about 1 of 5 runs, also at the last commit before the domain change. After the server stops, the client still lists it as `alive` or `failed` when the retry time ends (Phase 3) | `agent/consul` serf reap test | 5 | to fix | open |
| Local: `TestVaultCAProvider_AutoTidyExpiredIssuers` reads only the minor version of the `vault` binary. With Vault 2.2.1 on `PATH`, it expects the behavior of Vault 1.2 and fails. The test runs only when `vault` is on `PATH` (Phase 3) | `agent/connect/ca` test | 6 | to fix in Phase 4b with the OpenBao test server | open |
| Local: `TestAgentAntiEntropy_NodeInfo` failed once in the quick group: the node had no locality yet when the test read it. It passed on the rerun (Phase 3) | `agent/local` test | 6 | load-dependent | open |
| Local: `TestAgentConnectCALeafCert_aclServiceWrite` failed once in the agent group and passed on the rerun (Phase 3) | `agent` leaf certificate test | 6 | load-dependent | open |
| Local: `TestAgent_ForceLeavePrune` failed once in the agent group and passed on the rerun (Phase 3) | `agent` serf test | 6 | load-dependent | open |
| Local: `TestSessionTTLRenew` failed once with "session should have renewed" in the agent group and passed on the rerun (Phase 3) | `agent` session test | 6 | load-dependent | open |
| Local: `TestAgentAntiEntropy_EnableTagOverride` failed once in the quick group: the agent still had the tag `tag1` where the test expected `tag1_mod`. It passed on the rerun (Phase 3) | `agent/local` test | 6 | load-dependent | open |
| Local: under high load, 43 command tests failed in one run of the command group with "ACL system must be bootstrapped before making any requests". `TestPolicyListCommand` then panicked on a nil policy after the failed create, so gotestsum did not rerun the tests. The next run of the group passed all 1,111 tests. The same error made `TestLoginCommand_aws_iam`, `TestLoginCommand_k8s`, `TestLogoutCommand` and `TestUserEventToken` fail once each in a later run (Phase 3) | `command/acl`, `command/login`, `command/logout` and `agent` tests | 5 | to fix: wait for the ACL bootstrap in the test agent, and stop the test after a failed create | open |
| Local: `TestLogoutCommand_k8s` failed once with "ACL system must be bootstrapped" in the command group and passed on the rerun. It passes 5 of 5 alone (Phase 3) | `command/logout` test | 6 | load-dependent | open |
| Local: `TestManager_workflow_good/test_blocking_queries_update_leaf_cert` failed once with "blocking query did not wake up during rotation" and passed on the rerun. It passes 5 of 5 alone (Phase 3) | `agent/leafcert` test | 6 | load-dependent | open |
| Local: `TestPolicyCreateCommand` failed one time with "ACL system must be bootstrapped" under load average 12 and passed on the rerun. It passes alone (Phase 3) | `command/acl/policy/create` test | 6 | to triage | open |
| Local: `TestTokenListCommand_JSON` and `TestTokenListCommand_Pretty` used the token before they checked the error of the token create. Under load the create failed one time, and the nil token stopped the test binary (Phase 3) | `command/acl/token/list` tests | 6 | fixed | closed: Phase 3, the tests check the error first |
| Changelog 1.16.4 to 2.1.0: 15 fixes of the web UI | `ui` | - | removed | closed: Phase 2 removed the web UI ([ADR-0009](/decisions/adr-0009-remove-the-web-ui--01a260d90449.md)) |
| Changelog 1.18.2 and 1.19.0: two fixes of the HCP link and the SCADA provider | `agent/hcp` | - | removed | closed: Phase 1 removed the HCP link ([ADR-0014](/decisions/adr-0014-remove-the-hcp-link-and-the-update-check--01a260d90465.md)) |
| Changelog 1.17.3 to 1.18.3: six fixes of the v2 resource API, its controllers, its logs and the v2 DNS server | `internal` | - | removed | closed: Phase 2 removed the v2 resource API ([ADR-0015](/decisions/adr-0015-remove-the-experimental-v2-resource-api--01a260d9046a.md)) |
| Changelog 1.20.3: a log error in the OpenBSD build | build | - | removed | closed: OpenMiso builds only for Linux ([ADR-0003](/decisions/adr-0003-linux-only--01a260d90429.md)) |
| Changelog 1.16.4 to 2.1.0: 21 fixes of Enterprise features. These are audit logs, the snapshot agent, licenses, sameness groups, multiport services, OBO, namespaces and admin partitions | Enterprise | - | N/A | open: phase 7 reads these lines again when it adds each feature |
| Changelog 1.19.1 and 2.0.3: four fixes of regressions in code that came after 1.16.3 (the DNS server of 1.19 and the API gateway route synthesis of 2.0) | `agent/dns`, `api-gateway` | - | N/A | closed |
| Changelog 1.18.0 to 1.19.1: three fixes for mixed versions, downgrades and Enterprise snapshots | `agent/consul` | - | N/A | closed: OpenMiso has no mixed clusters ([ADR-0002](/decisions/adr-0002-no-compatibility-with-consul-1-16-3-data--01a260d90424.md)) |
| Changelog 1.19.0 to 2.1.0: four lines for docs, a build tag of a newer metrics module, the `operator utilization` command and the `default_intention_policy` setting. 1.16.3 does not have them | other | - | N/A | closed |
| Changelog 2.0.3: the agent wrote the ACL token to the debug log of the Content-Type check. 1.16.3 does not have this log, and the Phase 2b fix writes no log | `agent` | 2 | N/A | closed |
| Changelog 2.1.0: `PUT /v1/kv/` did not limit a chunked body to `kv_max_value_size` | `agent` | 2 | fixed | closed: `809f415` (Phase 2b) limits each KV body |
| Changelog 1.21.19: A token with `service:write` can set the Envoy escape-hatch keys (`envoy_*_json`) of a proxy. These keys must need `mesh:write`. The key match ignores the letter case | `agent/structs`, ACL | 2 | fixed | closed: Phase 2c, `TestServicePreApply_EnvoyEscapeHatch` ([ADR-0020](/decisions/adr-0020-envoy-escape-hatches-and-extensions-need-mesh-write--01a262193822.md)) |
| Changelog 1.21.15: The inbound HTTP listener sends the `x-forwarded-client-cert` header of the client to the local service. The proxy must remove the header that the client sent | `agent/xds/listeners.go` | 2 | fixed | closed: Phase 2c, `TestInboundListener_XFCC` ([ADR-0019](/decisions/adr-0019-inbound-proxies-do-not-forward-the-xfcc-elements-of-the-client--01a2620c0437.md)) |
| Changelog 1.18.7: The API gateway filter chains with inline certificates do not use the TLS versions and cipher suites of their listener | `agent/xds/listeners_apigateway.go` | 2 | fixed | closed: Phase 2c, `TestAPIGatewayInlineCertificates_ListenerTLS` |
| Changelog 1.19.0: A streaming blocking query returns the last value at its timeout and drops a stored ACL error | `agent/submatview` | 2 | fixed | closed: Phase 2c, `TestMaterializer_QueryReturnsStoredError` |
| Changelog 2.1.0: The XFCC regular expression of the RBAC rules fails when more fields follow `URI=`. Peered requests from an API gateway get 403 | `agent/xds/rbac.go` | 3 | fixed | closed: Phase 2c, `TestXFCCPrincipal_FieldsAfterURI` |
| Changelog 1.21.17: The WAN flood-join skips a server that is in the WAN pool with the status left or failed. A server that joins again stays failed | `agent/router/serf_flooder.go` | 3 | fixed | closed: Phase 2c, `TestFloodIndex` |
| Changelog 1.21.17: The inbound listener of a gRPC service does not forward the XFCC header | `agent/xds/listeners.go` | 3 | fixed | closed: Phase 2c, `TestInboundListener_XFCC` |
| Changelog 2.0.3: One bad route of an API gateway listener stops the xDS configuration of all routes of the listener | `agent/consul/discoverychain/gateway.go` | 3 | fixed | closed: Phase 2c, `TestSynthesizeChains_BadRoute` |
| Changelog 1.21.14: Peered API gateway upstreams get no mesh gateway configuration and the wrong endpoints. The cause is in `agent/xds/endpoints.go`: the code read the mode and the local gateways of a connect proxy | `agent/xds/endpoints.go` | 3 | fixed | closed: Phase 2c, `TestPeerLoadAssignment_APIGatewayLocalMode` |
| Changelog 1.21.15: In remote mode, a mesh gateway with a DNS host name goes into EDS, and Envoy rejects it | `agent/xds/endpoints.go` | 3 | fixed | closed: Phase 2c, `TestRemoteGatewayHostnames` |
| Changelog 1.21.15: The API gateway route synthesis can ignore the service subsets of a resolver. Confirmed: it ignores the default subset when the service also has a service router | `agent/consul/discoverychain/gateway.go` | 3 | fixed | closed: Phase 2c, `TestSynthesize_DefaultSubset` |
| Changelog 1.21.14: The HTTP transaction endpoint does not check the KV key of an operation | `agent/txn_endpoint.go` | 3 | fixed | closed: Phase 2c, `TestTxnEndpoint_KV_MissingKey` |
| Changelog 1.18.17: `replacePrefixMatch = "/"` gives `//path`, and `replacePrefixMatch = ""` does not remove the prefix | `agent/xds/routes.go` | 3 | fixed | closed: Phase 2c, `TestApplyPrefixRewrite`, `TestHTTPRouteFiltersToDestinationPrefixRewrite` |
| Changelog 1.21.4: The `debug` command skips pprof when `enable_debug` is false, also for a token with `operator:read` | `command/debug` | 3 | fixed | closed: Phase 2c, `TestAgentServesPprof` |
| Changelog 1.21.3: A service registration accepts a malformed IP address in `Address` and `TaggedAddresses` | `agent`, `command/services` | 3 | fixed | closed: Phase 2c, `TestNodeService_Validate_Addresses` |
| Changelog 1.21.2: A catalog registration with no service name and no service ID gives no clear error | `agent/consul/catalog_endpoint.go` | 3 | fixed | closed: Phase 2c, `TestServicePreApply_NoNameNoID` |
| Changelog 1.21.2: The WAN flood-join writes an IPv6 address without brackets | `agent/consul/server.go` | 3 | fixed | closed: Phase 2c, `TestWanFloodAddr` |
| Changelog 1.15.16: When one upstream target stops, its peer endpoint watches stop for the other targets too | `agent/proxycfg/upstreams.go` | 3 | fixed | closed: Phase 2c, `TestStopPeerTargetWatch` |
| Changelog 1.18.5: The JWKS cluster of a JWT provider uses the Envoy DNS default, which prefers IPv6 | `agent/xds/clusters.go` | 3 | fixed | closed: Phase 2c, `TestMakeJWTProviderCluster_DNS` |
| Changelog 1.18.3: Port numbers from text go to `uint32` with no range check | `agent/xds` | 3 | fixed | closed: Phase 2c, `TestParsePort_Callers` |
| Changelog 1.15.12, 1.17.0: The terminating gateway trusts only the local CA roots. Clients in a peered cluster cannot reach a linked TCP service or an external node service | `agent/xds/listeners.go` | 3 | fixed | closed: Phase 2c, `TestListenersFromSnapshot` case `terminating-gateway-with-peer-trust-bundle` |
| Changelog 1.17.4: A PTR query with no record gives SERVFAIL, not NXDOMAIN, when the agent has no recursors | `agent/dns.go` | 3 | fixed | closed: Phase 2c, `TestDNS_ReverseLookup_NotFound` |
| Changelog 1.16.6: The SAN match of a terminating gateway with SNI compares the SNI as an exact value. Not confirmed: the changelog of 1.16.5 says that 1.16.5 and 1.17.2 brought the too strict SAN check. 1.16.3 does not have it | `agent/xds/clusters.go` | - | N/A | closed |
| Changelog 1.16.6: Envoy extensions fail on a public listener in permissive mTLS mode | `envoyextensions` | 3 | fixed | closed: Phase 2c, `TestPatchListenerFilterChains_PermissiveMTLS` |
| Changelog 1.15.8: Proxies with many upstreams lose endpoints, because EDS uses the Envoy initial fetch timeout. No setting changes it | `agent/xds/clusters.go` | 3 | fixed | closed: Phase 2c, `TestClustersFromSnapshot_XDSFetchTimeout` |
| Changelog 1.15.8: The delta xDS server does not send a child resource again after its parent changes, if the child has a pending update | `agent/xds/delta.go` | 3 | fixed | closed: Phase 2c, `TestEnsureChildResend_PendingUpdate` |
| Changelog 1.17.0: The TLS of a check sets `ServerName` to the node name, not to the host of the check | `tlsutil/config.go` | 3 | fixed | closed: Phase 2c, `TestConfigurator_OutgoingTLSConfigForCheck` |
| Changelog 1.21.19: Data race: the API gateway controller adds to a `WatchSet` after it gives the set to a trigger | `agent/consul/gateways` | 4 | fixed | closed: Phase 2c, `TestReconcileRoute_TriggerAfterAllReads` (fails with `go test -race` before the fix) |
| Changelog 1.21.19: The watches of a proxy state keep running after the state stops with an error | `agent/proxycfg/state.go` | 4 | fixed | closed: Phase 2c, `TestState_StopAfterPanicCancelsWatches`. A terminal error already stopped them. A panic did not |
| Changelog 1.21.19: A transparent proxy starts a new health watch for each imported peered service at each update, and does not stop the old watches | `agent/proxycfg/connect_proxy.go` | 4 | fixed | closed: Phase 2c, `TestConnectProxy_PeeredUpstreamsWatchOnce` |
| Changelog 2.0.4: The Envoy of an API gateway can crash at start: the aggregate failover cluster comes before its endpoints. Confirm the bug first | `agent/xds/clusters.go` | 4 | to confirm | open: moved to Phase 4. The crash is a timing fault at the start of Envoy workers. This code supports Envoy 1.23 to 1.26, and the upstream fix is for a later Envoy. Confirm it with the new Envoy versions in the Podman tests |
| Changelog 1.21.15: A late serf event for an old server name removes the live leader from the server lookup | `agent/consul/server_lookup.go` | 4 | fixed | closed: Phase 2c, `TestServerLookup_LateRemoveOfOldName` |
| Changelog 1.15.13: An alias check panics when its node does not exist | `agent/checks/alias.go` | 4 | fixed | closed: Phase 2c, `TestCheckAlias_ServiceExistsOnMissingNode` |
| Changelog 1.15.11: The receive goroutine of a delta xDS stream can block forever | `agent/xds/delta.go` | 4 | fixed | closed: Phase 2c, `TestRecvDeltaRequests_Done` |
| Changelog 1.15.11: A fetch error in the catalog config source can block each later `Watch` | `agent/proxycfg-sources/catalog` | 4 | fixed | closed: Phase 2c, `TestConfigSource_LaterFetchError` |
| Changelog 1.15.8: `acl policy delete -name` panics for a policy that does not exist | `command/acl` | 4 | fixed | closed: Phase 2c, `TestPolicyDeleteCommand_UnknownName` |
| Changelog 1.17.1: When the CA setup fails after `Configure`, the renewal goroutine of the Vault provider leaks | `agent/consul/leader_connect_ca.go` | 4 | fixed | closed: Phase 2c, `TestCAManager_Initialize_StopsProviderOnError` |
| Changelog 1.18.6: A manual virtual IP update with the same IP addresses increases the modify indexes | `agent/consul/state/catalog.go` | 5 | fixed | closed: Phase 2c, `TestStateStore_AssignManualVirtualIPs_SameIPs` |
| Changelog 1.15.11: Dataplane xDS sessions do not use streaming for the health queries of a remote datacenter | `agent/proxycfg-glue` | 5 | fixed | closed: Phase 2c, `TestServerHealth_RemoteRequestHasNoSourceNode`. The source node of the request turned off streaming |
| Changelog 1.15.10: The xDS capacity controller can block autopilot for up to one minute | `agent/consul/xdscapacity` | 5 | fixed | closed: Phase 2c, `TestController_SetServerCountDoesNotWait` |
| Changelog 1.21.15: `config write` errors do not name the gateway or router that uses the entry | `command/config` | 6 | fixed | closed: Phase 2c, `TestStore_ConfigEntry_ErrorsNameTheEntry`. The errors come from the server, in `agent/consul/state` and `agent/consul/discoverychain` |
| Changelog 1.17.0: In dev mode, each HTTP response has indented JSON and a new line, also without `?pretty` | `agent/http.go` | 6 | fixed | closed: Phase 2c, `TestHTTPHandlers_MarshalJSON_DevMode` |
| Changelog 1.17.0: Client agents do not send the version metric | `agent` | 6 | fixed | closed: Phase 2c, `TestHTTPHandlers_AgentMetrics_ClientVersion_Prometheus` |
| Changelog 1.18.17: ACL policy replication fails when the primary datacenter is not consistent. The line does not say which value is wrong | `agent/consul/acl_replication.go` | 6 | - | closed: N/A. No failing path in 1.16.3 is clear from the line. Each datacenter reads `primary_datacenter` from its own config. Open a new row with a reproduction |
| Changelog 1.18.17: RBAC fails when two exported services from different peers have the same name. The failing path is not clear | `agent/xds/rbac.go` | 3 | - | closed: N/A. 1.16.3 gives one principal for each peer, for L4 and HTTP. The guard test is `TestMakeRBACRules_SameNameFromTwoPeers` |
| Changelog 1.15.18: AWS auth requests have a URL with more than one trailing slash. The code is in the `consul-awsauth` module | `agent/consul/authmethod/awsauth` | 4 | to fix | open: moved to Phase 4. Confirmed: `consul-awsauth` adds `RequestURI()` to an endpoint that ends in `/`, which gives `//`. The module takes no HTTP client, so the fix needs a later module or a fork in this tree |
| Changelog 1.15.10: A second write of the same HTTP `proxy-defaults` fails with a protocol error. The trigger is not clear | `agent/consul/state/config_entry.go` | 4 | - | closed: N/A. A change of 1.17.1 (protocol parse at write time) caused it. The guard test is `TestStore_ConfigEntry_RewriteHTTPProxyDefaults` |
| Changelog 1.17.1: Mesh gateways with host name WAN addresses do not start. The failing path is not clear | `agent/proxycfg/mesh_gateway.go` | 4 | - | closed: N/A. The 1.16.3 release has this fix |
| Changelog 1.15.8: WAN federation through mesh gateways crashes when LAN IP addresses overlap. No crash path is clear | `agent/pool` | 4 | fixed | closed: Phase 2c, `TestConnPool_SameNodeAndAddressInTwoDatacenters`. The connection pool keyed a connection by node name and address only, and the dial limiter by address only. Servers in two datacenters with the same node name and address shared a connection |
| Changelog 1.17.0 to 2.0.2: nine fixes that 1.16.3 does not need. The code already does the right thing: client certificates of TLS files, path prefix routes, partition names in errors, the TTL log of prepared queries, Vault token renewal, `RequestTimeout` JSON, Vault namespaces, catalog filters and gRPC keepalive settings | other | - | N/A | closed |

Related: [ADR-0011](/decisions/adr-0011-fix-cves-then-bugs--01a260d90454.md).
