---
x-okfw-id: "01a260d9-0424-7d1a-bfce-4dd5b7b7777b"
title: "ADR-0002: No compatibility with Consul 1.16.3 data"
type: "ADR"
tags:
  - "adr"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "OpenMiso does not read Consul 1.16.3 Raft data or snapshots and does not join a mixed cluster."
---

# ADR-0002: No compatibility with Consul 1.16.3 data

**Status:** Accepted
**Date:** 2026-12-10


## Context

Consul 1.16.3 keeps code for old data formats, old configuration keys, legacy ACLs, legacy intentions and mixed-version clusters. This code makes the program larger and harder to understand.

## Decision

- An OpenMiso server does not read the Raft log, the Raft snapshots or the `consul snapshot` files of Consul 1.16.3.
- An OpenMiso agent does not join a cluster that has Consul agents.
- Do not keep a shim for an old format. Do not renumber a message type to keep an old number free.
- Remove the version gates that compare the version of a server or an agent with a Consul version.
- An operator moves data with export and import tools (for example the KV export and import commands), or starts a new cluster.

## Consequences

- Phase 2 can remove the deprecated configuration keys, the legacy intentions, the old ACL token names and the protobuf compatibility code.
- Phase 2 did not remove the legacy intentions. Phase 6 removed them before it cleaned `agent/consul/state/intention.go`. The removed parts are the `connect-intentions` table, the snapshot records and the transaction operation. Also removed are the leader routines that moved the intentions, the `ft_si` serf tag and the system metadata key `intention-format`.
- Each phase that removes code records its commit in this wiki.
