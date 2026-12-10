---
x-okfw-id: "01a260d9-045f-781f-bda3-306dddbc7c8c"
title: "ADR-0013: Enterprise features in the CE seams"
type: "ADR"
tags:
  - "adr"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "Remove the consulent build tag, keep EnterpriseMeta, and write Enterprise features from public documents."
---

# ADR-0013: Enterprise features in the CE seams

**Status:** Accepted
**Date:** 2026-12-10


## Context

Consul 1.16.3 is the community version (CE). 162 files end in `_ce.go`. 159 files have the build tag `!consulent`. The type `EnterpriseMeta` (3,117 uses) carries the namespace and the partition, but the CE code ignores them. See [Enterprise seams](/architecture/enterprise-seams--01a260d9047b.md).

## Decision

- Phase 2 removes the `consulent` build tag. Each `_ce.go` file goes into its main file. Each stub function stays as a seam with a `TODO(ADR-0013)` comment.
- Keep `EnterpriseMeta` and the namespace and partition fields.
- Phase 7 writes the Enterprise features from public documents only ([ADR-0001](/decisions/adr-0001-hard-fork-and-clean-room-policy--01a260d9041f.md)). The [Roadmap](/roadmap--01a260d9041a.md) lists them.
- Each feature has its own ADR before the work starts.

## Consequences

- A reviewer must check that each feature comes from public documents only.
- The feature code goes in the seams. The seams show where the change goes.
