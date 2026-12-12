---
x-okfw-id: "01a260d9-043e-778e-94ca-a2ad70d070e3"
title: "ADR-0007: CUE replaces HCL"
type: "ADR"
tags:
  - "adr"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "CUE replaces HCL for the agent configuration, ACL policy rules, config entries and service definitions."
---

# ADR-0007: CUE replaces HCL

**Status:** Accepted
**Date:** 2026-12-10


## Context

Consul 1.16.3 imports `github.com/hashicorp/hcl` (HCL version 1). It parses HCL in three places. See [HCL inventory](/architecture/hcl-inventory--01a260d90470.md). `hashicorp/hcdiag` also brings in HCL version 2 through `consul debug`. There is no HCL version 3.

HCL has no types and no schema. Consul merges many HCL and JSON sources, and the last source wins. The merge code is large. It is hard for an operator to find where a value comes from.

## Decision

- CUE (`cuelang.org/go`) is the only configuration language. CUE accepts JSON, because JSON is a subset of CUE.
- The CUE field names are the same as the API JSON field names.
- An embedded CUE schema holds the types, the constraints and the defaults.
- The agent configuration, the ACL policy rules, the config entries and the service definitions use CUE.
- The server stores the ACL policy rules as CUE text. It checks each rule against the embedded `#Policy` schema before it stores it.
- The HTTP API for config entries accepts JSON only. The CLI reads CUE files and sends JSON.
- Phase 5 removes `hashicorp/hcl`, the HCL hooks of `lib/decode` and the `hcl:` struct tags. After phase 5, no package of OpenMiso imports an HCL module. The OpenBao client still requires `hashicorp/hcl` v1 for its SSH agent code, so `go mod why` finds that one path ([ADR-0017](/decisions/adr-0017-the-openbao-api-client-replaces-the-vault-api-client--01a26117e0c7.md)).

## Consequences

- Each test that gives HCL to a test agent changes to CUE. A tool in `tools/` converts the 407 test snippets.
- The golden tests of `agent/config` use one format, CUE. Now each case has an HCL form and a JSON form.
