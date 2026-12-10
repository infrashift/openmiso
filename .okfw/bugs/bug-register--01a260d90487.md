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
| Local: `TestAgentKeyring_ACL` fails under load, passes on a rerun (Phase 0) | `agent` test | 6 | to triage | open |
| Local: `TestAgent_HealthServicesACLEnforcement` fails under load, passes on a rerun (Phase 0) | `agent` test | 6 | to triage | open |
| Local: `TestHTTPHandlers_AgentMetrics_LogVerifier_Prometheus` fails when it runs after `TestHTTPHandlers_AgentMetrics_WAL_Prometheus` (Phase 0). The two tests and the leadership test use the same metric prefixes `agent_4` to `agent_6` in the global Prometheus registry. Consul 1.16.3 has the same fault | `agent` metrics tests | 6 | fix | fixed in Phase 1: each test uses its own prefixes |
| Local: `TestOperator_Usage` fails under load, passes on a rerun (Phase 0) | `agent` test | 6 | to triage | open |
| Local: `TestAgent_OneTwelveRPCMetrics` fails under load, passes on a rerun (Phase 0). Alone, it fails about 4 times in 6 at commit `2c0f52a` and after it: the `Status.Ping` RPC metric has the value 0 | `agent` metrics test | 6 | to triage | open |
| Local: `TestNodesWatch` fails under load, passes on a rerun (Phase 0) | `api/watch` test | 6 | to triage | open |
| Local: `TestLabelsToAttributes/combinedLabels` fails one time, passes on a rerun (Phase 0) | `agent/hcp/telemetry` test | 6 | deletion | closed in Phase 1: the HCP link is gone ([ADR-0014](/decisions/adr-0014-remove-the-hcp-link-and-the-update-check--01a260d90465.md)) |
| Local: `TestSubscribeBackend_IntegrationWithServer_TLSReload` failed 3 times under load with the expired test CA. It passes alone with the new CA (Phase 0) | `agent/consul` test | 6 | to triage | open |
| Local: `TestConfigurator_AuthorizeInternalRPCServerConn` wrote `cert.pem` and `cert.key` into the package directory (Phase 0) | `tlsutil` test | 6 | fix | fixed in Phase 0: the test writes into `t.TempDir()` |
| Local: `TestSnapshot_Options` failed one time with "ACL system must be bootstrapped" under load average 11. It passes alone (Phase 1) | `agent` test | 6 | to triage | open |
| Local: the DNS answer limit tests (`TestDNS_ServiceLookup_ARecordLimits`, `TestDNS_ServiceLookup_AnswerLimits`, `TestDNS_TCP_and_UDP_Truncate`) fail under load, pass on a rerun (Phase 1) | `agent` DNS tests | 6 | to triage | open |
| Local: the blocking query tests (`TestAgent_Service`, `TestCatalogServiceNodes_MergeCentralConfigBlocking`, `TestHealthServiceNodes_MergeCentralConfigBlocking`, `TestHealthServiceNodes_NodeMetaFilter`) fail under load, pass on a rerun (Phase 1) | `agent` tests | 6 | to triage | open |
| Local: `TestAgent_JoinWAN_viaMeshGateway` stopped for 25 minutes under load average 15, and the `agent` package went past the 30-minute limit. It passes alone in 20 seconds (Phase 1) | `agent` test | 5 | to triage | open |
| Local: `TestAuthMethodUpdateCommand_config`, `TestAuthMethodUpdateCommand_k8s_noMerge` and `TestTokenDeleteCommand` fail under load, pass alone (Phase 1) | `command/acl` tests | 6 | to triage | open |
| Local: `TestOperatorBackend_TransferLeader` fails about 1 time in 6 at commit `e4eb1d2` and after it. The new leader is not elected before the retry stops (Phase 2) | `agent/consul` test | 6 | to triage | open |
| Local: `TestAgentKeyring_ACL` and `TestAgent_HealthServicesACLEnforcement` fail about 1 time in 6 at commit `e4eb1d2` and after it, also with a low load (Phase 2) | `agent` tests | 6 | to triage | open |
| Local: `agent/checks.TestCheck/should_pass_for_healthy_service` fails about 1 time in 10 at commit `52e4746` and after it. The gRPC health check of the test server does not answer in the 1s deadline under load (Phase 2b) | `agent/checks` test | 6 | to triage | open |
| Local: `TestHTTPHandlers_AgentMetrics_CACertExpiry_Prometheus` fails when it runs with `TestAgent_OneTwelveRPCMetrics`, and passes alone. The two tests share the global metrics sink (Phase 2b) | `agent` metrics test | 6 | to triage | open |
| Local: `TestHTTP_Peering_Integration`, `TestHealthServiceChecks_NodeMetaFilter` and `TestDNS_ServiceLookup_ARecordLimits/udp-edns-max` passed only on a rerun in the agent group at commit `15b5d5b`. Each one passed 5 times in 5 alone (Phase 2b) | `agent` tests | 6 | to triage | open |
| Local: `redirecttraffic.TestGenerateConfigFromFlags` and `instances.TestUsageInstances_formatNodesCounts` passed only on a rerun in the command group at commit `15b5d5b`. Each one passed 5 times in 5 alone (Phase 2b) | `command` tests | 6 | to triage | open |

Related: [ADR-0011](/decisions/adr-0011-fix-cves-then-bugs--01a260d90454.md).
