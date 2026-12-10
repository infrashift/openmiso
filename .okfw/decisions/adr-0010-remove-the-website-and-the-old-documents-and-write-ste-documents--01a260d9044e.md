---
x-okfw-id: "01a260d9-044e-7f16-8abe-b5caffdfbc09"
title: "ADR-0010: Remove the website and the old documents, and write STE documents"
type: "ADR"
tags:
  - "adr"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "The HashiCorp website and docs go; new documents follow ASD-STE100."
---

# ADR-0010: Remove the website and the old documents, and write STE documents

**Status:** Accepted
**Date:** 2026-12-10


## Context

Consul 1.16.3 has `website/` (32 MB) and `docs/` (1.9 MB). These documents use the Consul names and HCL examples. They do not follow ASD-STE100.

## Decision

- Phase 1 removes `website/`, `docs/` and `contributing/`.
- Phase 1 moves `CHANGELOG.md` to `CHANGELOG-HASHICORP-CONSUL-1.16.3.md` with no change. A new `CHANGELOG.md` follows Keep a Changelog 1.1.0.
- New documents go in `docs/`. They follow ASD-STE100. `zmake lint-docs` checks them. See [Style guide](/guides/asd-ste100-style-guide--01a260d9048d.md).
- The CUE schema gives the configuration reference.

## Consequences

- Each phase writes the documents for the features that it changes.
