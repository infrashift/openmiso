---
x-okfw-id: "01a260d9-047b-7cf8-b0eb-eb791b0b44b8"
title: "Enterprise seams"
type: "Architecture"
tags:
  - "enterprise"
  - "namespaces"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "The places in Consul 1.16.3 where the Enterprise code goes, and their size."
---

# Enterprise seams

Measured on commit `1123b47`.

- 162 files end in `_ce.go` or `_ce_test.go` (15,283 lines). No file ends in `_ent.go`.
- 159 files have the build tag `!consulent`. One test file has the tag `consulent`.
- `EnterpriseMeta` has 3,117 uses. It carries the namespace and the partition.
- The CE code gives `default` for each namespace and each partition, and it ignores other values.
- The `sentinel/` package has a stub for Sentinel policies. [ADR-0030](/decisions/adr-0030-cue-admission-policies--01a27ccd5ecb.md) deletes it.

Phase 2 collapses the split. Phase 7 writes the features in the seams. See [ADR-0013](/decisions/adr-0013-enterprise-features-in-the-ce-seams--01a260d9045f.md).
