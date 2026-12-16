---
x-okfw-id: "01a27c87-4338-769d-ab3f-cf4643b2a352"
title: "ADR-0028: Snapshot agent"
type: "ADR"
tags:
  - "adr"
  - "snapshot"
  - "phase-7"
x-okfw-created: "2026-12-15T19:46:09-06:00"
x-okfw-timestamp: "2026-12-15T19:46:09-06:00"
description: "The command miso snapshot agent takes verified snapshots on a schedule and keeps them in a local directory."
sources:
  - resource: "https://developer.hashicorp.com/consul/commands/snapshot/agent"
    id: "agent"
---

# ADR-0028: Snapshot agent

**Status:** Accepted
**Date:** 2026-12-15

## Context

- The snapshot agent is item 5 of Phase 7 in the [Roadmap](/roadmap--01a260d9041a.md). [ADR-0013](/decisions/adr-0013-enterprise-features-in-the-ce-seams--01a260d9045f.md) gives the rules: the feature comes from public documents only.
- The public documents give the purpose of the agent, its options, the lock, the two health checks and the ACL rules [^agent].
- The documents do not tell if the agent verifies a snapshot. They also do not give the file names, the retry time and the exit codes.
- On 2026-12-15 the project owner put the S3-compatible storage on hold, until there is a need for it.

## Decision

### Behavior from the public documents

- \`miso snapshot agent\` takes a snapshot in each \`interval\` and keeps the newest \`retain\` snapshots.
- More than one agent can operate. They use a lock in the KV store, and only the holder of the lock takes snapshots.
- After \`max_failures\` consecutive failures, the agent releases the lock. Another agent can then continue.
- Each agent is a service in the catalog. It has the check \`OpenMiso Snapshot Agent Alive\`. Only the holder of the lock has the check \`OpenMiso Snapshot Agent Saving Snapshots\`.
- With the interval \`0\`, the command takes one snapshot, deletes the old ones and stops. It does not use the lock and the catalog.
- \`-datacenter\` needs the interval \`0\`.

### OpenMiso decisions

- **Only local storage.** The configuration keeps the key \`backup_destinations\`, so S3 can come later without a change of the format. The list \`local_storage\` has exactly one item. Each other destination is an error.
- **Configuration in CUE or JSON** ([ADR-0007](/decisions/adr-0007-cue-replaces-hcl--01a260d9043e.md)). \`-config\` gives a file or a directory. Two files with different values are a conflict, and an unknown key is an error.
- **One source for each setting.** The connection, \`-token-file\`, \`-stale\` and \`-log-level\` are flags. The other settings are only in the files.
- **The agent verifies each snapshot** before the file gets its name. Bad data gives no file. Only after that, the agent deletes old snapshots.
- **The path has no default,** because a snapshot contains secrets. The agent does not make the directory: if it does not exist, the cause can be a disk that is not mounted. Each file has the mode \`0600\`.
- **File names:** \`miso-<id>.snap\`. The ID is a UNIX time in nanoseconds, and it always increases, also if the clock goes back. The agent deletes only files with such a name.
- **A restart does not add snapshots.** The first snapshot comes when the newest file is older than \`interval\`.
- **Retry:** after a failure, the agent tries again after one minute. A failed deletion of an old snapshot is also a failure.
- **Limits:** the minimum interval is one minute, and a snapshot has a time limit of 30 minutes.
- **Exit code:** 1 if the configuration is not correct, or if the one snapshot of the interval \`0\` fails. A stop with a signal gives 0.

## Consequences

- Agents on different hosts write to their own directories. After a change of the lock holder, the snapshots are in two directories. Use a shared file system to keep them together.
- The disk of the directory must be safe. Copy the files to another system, because the agent has no remote storage.
- The token needs \`acl: "write"\`. It also needs \`write\` for the lock key, for the service and for the session of the node.
- The local agent needs its own agent token to remove the service from the catalog. This is the same for each service.

## Example

\`\`\`cue
snapshot_agent: {
	snapshot: {
		interval: "1h"
		retain:   30
	}
	backup_destinations: local_storage: [{path: "/var/backups/miso"}]
}
\`\`\`

## Tests

- \`TestLoadSettings\` and \`TestLoadSettings_Errors\` check the configuration.
- \`TestLocalStore_Prune\` and \`TestLocalStore_SaveRefusesBadData\` check the files.
- \`TestSnapshotAgentCommand_OneSnapshot\` and \`TestSnapshotAgentCommand_Schedule\` check the command.
- \`TestRunner_Failover\` checks two agents with a failure and with a stop.

[^agent]: The snapshot agent page of the public documents.
