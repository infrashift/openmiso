---
x-okfw-id: "01a260d9-0459-7dcf-9b72-bb0d26ab62df"
title: "ADR-0012: First release is v0.1.0"
type: "ADR"
tags:
  - "adr"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "Version numbers start again at v0.1.0, with SemVer and a CalVer build tag."
---

# ADR-0012: First release is v0.1.0

**Status:** Accepted
**Date:** 2026-12-10


## Context

OpenMiso is a new product with a new name ([ADR-0004](/decisions/adr-0004-rename-to-openmiso--01a260d9042f.md)). It is not compatible with Consul 1.16.3 ([ADR-0002](/decisions/adr-0002-no-compatibility-with-consul-1-16-3-data--01a260d90424.md)). The code compares the versions of servers with Consul version numbers.

## Decision

- The first release of OpenMiso is **v0.1.0**.
- Version numbers obey SemVer 2.0.0. Before v1.0.0, a minor release can break the API.
- Each release also has a CalVer number in the form `YYYYMM.N`. `YYYYMM` is the year and the month of the release in UTC. `N` starts at 1 in each month. `zmake calver` prints the next number.
- A release has two git tags on the same commit: the SemVer tag (for example `v0.1.0`) and the CalVer tag (for example `202612.1`).
- The build puts the CalVer number in the version as SemVer build metadata, for example `0.1.0+202612.1`.
- Phase 3 sets the version, after phase 2 removes the version gates.

## Consequences

- If the version changes to 0.1.0 before the version gates go, the servers turn off features. Remove each gate first.
