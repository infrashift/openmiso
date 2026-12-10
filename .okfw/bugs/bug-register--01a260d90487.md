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
| Local: `TestHTTPHandlers_AgentMetrics_LogVerifier_Prometheus` and `TestHTTPHandlers_AgentMetrics_WAL_Prometheus` fail under load, pass on a rerun (Phase 0). The metrics tests can share the global go-metrics sink | `agent` metrics tests | 6 | to triage | open |
| Local: `TestOperator_Usage` fails under load, passes on a rerun (Phase 0) | `agent` test | 6 | to triage | open |
| Local: `TestAgent_OneTwelveRPCMetrics` fails under load, passes on a rerun (Phase 0) | `agent` metrics test | 6 | to triage | open |
| Local: `TestNodesWatch` fails under load, passes on a rerun (Phase 0) | `api/watch` test | 6 | to triage | open |
| Local: `TestLabelsToAttributes/combinedLabels` fails one time, passes on a rerun (Phase 0) | `agent/hcp/telemetry` test | 6 | deletion | open: phase 1 removes the HCP link ([ADR-0014](/decisions/adr-0014-remove-the-hcp-link-and-the-update-check--01a260d90465.md)) |
| Local: `TestSubscribeBackend_IntegrationWithServer_TLSReload` failed 3 times under load with the expired test CA. It passes alone with the new CA (Phase 0) | `agent/consul` test | 6 | to triage | open |
| Local: `TestConfigurator_AuthorizeInternalRPCServerConn` wrote `cert.pem` and `cert.key` into the package directory (Phase 0) | `tlsutil` test | 6 | fix | fixed in Phase 0: the test writes into `t.TempDir()` |

Related: [ADR-0011](/decisions/adr-0011-fix-cves-then-bugs--01a260d90454.md).
