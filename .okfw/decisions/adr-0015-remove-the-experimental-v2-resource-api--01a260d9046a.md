---
x-okfw-id: "01a260d9-046a-7c09-8860-3a84e2bdef69"
title: "ADR-0015: Remove the experimental v2 resource API"
type: "ADR"
tags:
  - "adr"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "Phase 2 removes the v2 catalog and the v2 resource API."
---

# ADR-0015: Remove the experimental v2 resource API

**Status:** Accepted
**Date:** 2026-12-10


## Context

Consul 1.16.3 has an experimental v2 resource API in `internal/catalog`, `internal/mesh`, `internal/resource`, `internal/storage` and `internal/controller` (about 8,300 lines), and in `proto-public/pbresource`, `pbcatalog` and `pbmesh`. The `experiments` setting turns it on. It is not complete.

## Decision

- Phase 2 removes the v2 resource API, its protobuf files, its gRPC service and the `experiments` setting.

## Consequences

- The v1 catalog and the config entries stay the only data model.
- Phase 2 removed `internal/{catalog,mesh,resource,storage,controller}`, `internal/testing`, `agent/grpc-external/services/resource`, `proto-public/{pbresource,pbcatalog,pbmesh}` and `proto/private/pbstorage`.
- The Raft message type 42 and the RPC type byte 9 are not used. The v2 resource API used them. Do not use them again for a different purpose.
- The `experiments` setting is gone, because it has no more values.
