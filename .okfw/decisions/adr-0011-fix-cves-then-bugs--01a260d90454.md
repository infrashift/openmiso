---
x-okfw-id: "01a260d9-0454-76fa-bbee-0fa4b8f87967"
title: "ADR-0011: Fix CVEs, then bugs"
type: "ADR"
tags:
  - "adr"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "Phase 2b fixes the CVEs that apply to Consul 1.16.3, and phase 2c fixes the bugs."
---

# ADR-0011: Fix CVEs, then bugs

**Status:** Accepted
**Date:** 2026-12-10


## Context

Consul 1.16.3 has known vulnerabilities. Some are in Consul code and some are in dependencies.

## Decision

- The [CVE register](/security/cve-register--01a260d90481.md) lists each published vulnerability that applies to Consul 1.16.3. Each row has a group: Fix, Removed, Upgrade or N/A.
- Phase 2b writes a clean-room fix and a regression test for each Fix row ([ADR-0001](/decisions/adr-0001-hard-fork-and-clean-room-policy--01a260d9041f.md)).
- Phase 4 closes the Upgrade rows.
- Phase 2c fixes the bugs in the [Bug register](/bugs/bug-register--01a260d90487.md), in the order of their priority.

## Consequences

- `VULN_STRICT=1 zmake vuln` passes after phase 4.
