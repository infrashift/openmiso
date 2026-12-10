---
x-okfw-id: "01a260d9-0465-7213-8929-5ce9c08d1e6d"
title: "ADR-0014: Remove the HCP link and the update check"
type: "ADR"
tags:
  - "adr"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "OpenMiso does not connect to HashiCorp Cloud Platform and does not check for updates."
---

# ADR-0014: Remove the HCP link and the update check

**Status:** Accepted
**Date:** 2026-12-10


## Context

- `agent/hcp` (3,634 lines) links an agent to HashiCorp Cloud Platform (HCP) with `hcp-sdk-go` and SCADA.
- `command/agent/agent.go` uses `go-checkpoint` to send a request to a HashiCorp service and ask for a new version.

## Decision

- Phase 1 removes `agent/hcp`, the HCP configuration fields, `CONSUL_HCP_ENABLED` and the HCP dependencies.
- Phase 1 removes the update check and the `disable_update_check` setting.

## Consequences

- An OpenMiso agent connects to no service that the operator did not configure.
- Phase 1 removed the `hcp` provider of `retry_join` and the HCP management token too.
- The proxy setting `envoy_hcp_metrics_bind_socket_dir` has a length check in `agent/structs`. Phase 2 removes it with the other Envoy changes.
