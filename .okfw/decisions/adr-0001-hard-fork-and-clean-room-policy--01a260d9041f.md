---
x-okfw-id: "01a260d9-041f-7c23-8a8f-505e1f24d7f6"
title: "ADR-0001: Hard fork and clean-room policy"
type: "ADR"
tags:
  - "adr"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "OpenMiso forks Consul 1.16.3 under MPL-2.0 and never copies BUSL or Enterprise code."
---

# ADR-0001: Hard fork and clean-room policy

**Status:** Accepted
**Date:** 2026-12-10


## Context

HashiCorp released Consul 1.16.3 on 2023-10-31 under the Mozilla Public License 2.0 (MPL-2.0). It is the last Consul release under MPL-2.0. Later Consul releases use the Business Source License 1.1 (BUSL). Consul Enterprise code is not public.

## Decision

- OpenMiso starts from commit `1123b47` (Consul 1.16.3). OpenMiso does not merge changes back into Consul.
- OpenMiso keeps the MPL-2.0 license.
- Do not copy code from Consul 1.16.4 or later, from Consul 1.17 or later, or from Consul Enterprise. Do not translate that code line by line.
- You can read public security bulletins, changelog lines, issue text and product documentation. Write each change from that text.
- Do not open the diff of an upstream fix pull request.
- Keep each HashiCorp copyright line and each SPDX line (MPL-2.0 section 3.4).
- You can copy code from repositories that still use MPL-2.0, and from OpenRonin. Record the source repository and the commit.
- Do not copy code from an MPL-2.0 repository when the code says that it came from Consul 1.16.4 or later. Write that change again from its description.

## Consequences

- We write each security fix and each bug fix again from the start. Each fix has a regression test.
- Reviewers must check that a change does not come from BUSL code or from Enterprise code.
- The Enterprise features of [ADR-0013](/decisions/adr-0013-enterprise-features-in-the-ce-seams--01a260d9045f.md) use the public product documentation only.
