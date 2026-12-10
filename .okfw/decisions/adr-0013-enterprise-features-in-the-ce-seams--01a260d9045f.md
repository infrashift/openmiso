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

- Phase 2 removes the `!consulent` build tag from each `_ce.go` file. The files keep their names. Phase 2 removes `api/namespace_test.go`, because only an Enterprise server can pass it.
- Phase 6 moves each `_ce.go` file into its main file when it cleans the package. The ratchet counts each moved line as a changed line. So a move in Phase 2 makes the lint gates ask for a fix of each old finding in the moved code.
- Each stub function stays as a seam. Phase 6 adds a `TODO(ADR-0013)` comment to each seam.
- Keep `EnterpriseMeta` and the namespace and partition fields.
- Phase 7 writes the Enterprise features from public documents only ([ADR-0001](/decisions/adr-0001-hard-fork-and-clean-room-policy--01a260d9041f.md)). The [Roadmap](/roadmap--01a260d9041a.md) lists them.
- Each feature has its own ADR before the work starts.

## Consequences

- A reviewer must check that each feature comes from public documents only.
- The feature code goes in the seams. The seams show where the change goes.
- The proto tool `internal/tools/protoc-gen-consul-rate-limit` still writes the `consulent` tag for Enterprise files. OpenMiso does not use those files.
