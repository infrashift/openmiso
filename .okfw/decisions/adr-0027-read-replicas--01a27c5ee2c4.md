---
x-okfw-id: "01a27c5e-e2c4-7f26-827c-d92db608fe66"
title: "ADR-0027: Read replicas"
type: "ADR"
tags:
  - "adr"
  - "autopilot"
  - "phase-7"
x-okfw-created: "2026-12-15T19:02:02-06:00"
x-okfw-timestamp: "2026-12-15T19:02:02-06:00"
description: "A read replica is a server that gets the data of the cluster but never votes. Autopilot keeps it out of the quorum."
sources:
  - resource: "https://developer.hashicorp.com/consul/docs/manage/scale/read-replica"
    id: "replica"
  - resource: "https://developer.hashicorp.com/consul/commands/agent"
    id: "agent"
  - resource: "https://developer.hashicorp.com/consul/api-docs/operator/autopilot"
    id: "autopilot"
---

# ADR-0027: Read replicas

**Status:** Accepted
**Date:** 2026-12-15

## Context

- Read replicas are item 4 of Phase 7 in the [Roadmap](/roadmap--01a260d9041a.md). [ADR-0013](/decisions/adr-0013-enterprise-features-in-the-ce-seams--01a260d9045f.md) gives the rules: the feature comes from public documents only.
- The public documents say that a read replica gets the replication stream, and that it has no part in the quorum [^replica] [^agent]. They say that autopilot never promotes it, and they give the fields of the autopilot state [^autopilot].
- The documents do not tell how a voter becomes a read replica, or which settings the feature refuses.
- Consul 1.16.3 already had the setting, the serf tags and the bootstrap rule. But its autopilot promoter did not know read replicas, and it made each one a voter.

## Decision

### Behavior from the public documents

- `read_replica: true` makes a server a read replica. The old name `non_voting_server` is an error since [ADR-0035](/decisions/adr-0035-cue-decodes-directly-into-the-agent-configuration--01a29988bf70.md).
- A read replica does not vote, and autopilot never promotes it.
- The autopilot state has the list `ReadReplicas`. A server in it has `ReadReplica: true` and the `NodeType` `read-replica`.

### OpenMiso decisions

- **A voter can become a read replica.** Restart the server with `read_replica: true`. Autopilot then removes its vote.
- **One vote in a round.** Autopilot removes at most one vote in each round. It does this only if the other healthy voters are a majority without that vote, so the cluster continues to operate.
- **A leader that is a read replica** first gives the leadership to a healthy voter. A later round removes its vote.
- **No other healthy voter:** the votes do not change. A cluster with only read replicas continues to operate.
- **A read replica can become a voter.** Restart the server without the setting. Autopilot promotes it when it is stable.
- **An agent refuses the setting** if it is a client, is in dev mode, or has `bootstrap: true` or `bootstrap_expect: 1`. Such a server must vote.
- A read replica can have a larger `bootstrap_expect`. The bootstrap counts only the voters.

## Consequences

- A read replica adds no failure tolerance. If the voters lose their quorum, a read replica cannot help.
- A read replica answers a stale read from its own data. It sends a write, and a read in the default mode, to the leader.
- Autopilot removes a failed read replica, as it does for other failed servers.
- A mesh gateway does not send the server traffic to a read replica. That code came from Consul 1.16.3.
- Redundancy zones and automated upgrades stay on hold. The promoter does not know them.

## Example

```cue
server:       true
read_replica: true
retry_join: ["10.0.0.1", "10.0.0.2", "10.0.0.3"]
```

## Tests

- `TestReplicaPromoter` checks the promotions, the demotions and the change of the leader.
- `TestAutopilot_ReadReplica` checks a write and a stale read in a cluster, and that autopilot removes a failed read replica.
- `TestAutopilot_VoterBecomesReplica` restarts a voter as a read replica, and then as a voter.
- `TestLoad_ReadReplica` checks the settings, and `TestAutopilotStateToAPI_ReadReplicas` checks the API fields.

[^replica]: The read replica page of the public documents.
[^agent]: The agent command page, flag `-read-replica`.
[^autopilot]: The autopilot API page.
