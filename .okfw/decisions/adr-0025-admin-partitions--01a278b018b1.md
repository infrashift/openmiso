---
x-okfw-id: "01a278b0-18b1-74ba-9347-da61c4c6ff78"
title: "ADR-0025: Admin partitions"
type: "ADR"
tags:
  - "adr"
  - "partitions"
  - "phase-7"
x-okfw-created: "2026-12-15T01:52:16-06:00"
x-okfw-timestamp: "2026-12-15T01:52:16-06:00"
description: "OpenMiso adds admin partitions from the public Consul documents, in eight steps, with a LAN gossip pool for each partition."
sources:
  - resource: "https://developer.hashicorp.com/consul/docs/multi-tenant/admin-partition"
    id: "ap-overview"
  - resource: "https://developer.hashicorp.com/consul/api-docs/admin-partitions"
    id: "ap-api"
  - resource: "https://developer.hashicorp.com/consul/commands/partition"
    id: "ap-cli"
  - resource: "https://developer.hashicorp.com/consul/docs/reference/config-entry/exported-services"
    id: "exported-services"
  - resource: "https://developer.hashicorp.com/consul/docs/reference/acl/rule"
    id: "acl-rules"
  - resource: "https://developer.hashicorp.com/consul/docs/discover/service/static"
    id: "dns"
---

# ADR-0025: Admin partitions

# ADR-0025: Admin partitions

**Status:** Accepted
**Date:** 2026-12-15

## Context

- Admin partitions are item 2 of Phase 7 in the [Roadmap](/roadmap--01a260d9041a.md). [ADR-0013](/decisions/adr-0013-enterprise-features-in-the-ce-seams--01a260d9045f.md) gives the rules: the feature goes in the CE seams, and it comes from public documents only ([ADR-0001](/decisions/adr-0001-hard-fork-and-clean-room-policy--01a260d9041f.md)).
- [ADR-0024](/decisions/adr-0024-namespaces-in-the-default-partition--01a2759af2a1.md) added namespaces in the default partition. Each object now has a namespace. `acl.DefaultPartitionName` is "", and the code refuses each partition other than `default`.
- The public documents give these facts (see the sources of this concept):
  - A partition is one level above the namespaces. Each partition has its own namespaces, and it gets a `default` namespace when an operator makes it. The data of one partition is not visible in another partition.
  - The nodes are in a partition. The `proxy-defaults` and `mesh` config entries apply only in their partition.
  - The servers are in the `default` partition. A client agent is in one partition.
  - Each partition has its own LAN gossip pool. With `DisableGossip`, no client agent can join the partition.
  - The definition has the fields `Name`, `Description`, `DisableGossip`, `CreateIndex`, `ModifyIndex` and `DeletedAt`. The name is a DNS hostname label.
  - The API has `PUT /v1/partition`, `GET`, `PUT` and `DELETE /v1/partition/:name`, and `GET /v1/partitions`. A read needs `operator:read`, and a write needs `operator:write`. A token can always read its own partition.
  - A delete marks the partition. Then the servers delete its data in the background, and then the partition.
  - The `exported-services` entry of a partition names the consumers of its services: a peer or a partition.
  - The ACL rules have `partition` and `partition_prefix` blocks. Each block can have `namespace` and `namespace_prefix` blocks. The `mesh` and `peering` rules are in a partition block.
  - A DNS name has the label `.ap`. Without it, a query uses the partition of the agent.
  - WAN federation and the replication use only the `default` partition. An operator makes a partition only in the primary datacenter.
  - A peering between two partitions of one datacenter is not possible.

## Decision

- OpenMiso adds admin partitions from the public documents. The steps below give the order.
- Where the documents do not give a rule, the partitions use the namespace rules of ADR-0024. These are the name rules, the lowercase names, the delete routine, the request order and the mixed versions (OpenMiso decision).
- The server refuses a delete of the `default` partition (OpenMiso decision).
- A partition has no `Meta` field, because the documents do not give one (OpenMiso decision).
- The partition of a request comes from the first source with a value. The order is: the body, the `partition` parameter, the header `X-Miso-Partition`, the token and the agent (OpenMiso decision).
- A partition is only in the primary datacenter. The secondary datacenters refuse a partition other than `default`. The replication copies only `default` (from the documents).
- Each partitioned table gets the partition in its index keys, immediately in front of the namespace part at the end of the key. memdb finds each key that starts with the query key. So a query with the wildcard namespace leaves out the namespace part, and a query with the wildcard partition leaves out both parts (OpenMiso decision). Step 2 changed this: the first plan put the partition first.
- Each partition has its own namespaces. The key of the namespace table is the partition and the name (OpenMiso decision).
- A node is in a partition. Each key that starts with a node name has the partition in front of the name, after the peer name. A query for one node cannot use the wildcard partition (OpenMiso decision).
- The rules of a token apply only in the partition of the token. The partition blocks apply only to a token in the `default` partition. The top-level rules of a block apply in the `default` namespace of the partition. Its `namespace` blocks apply in the namespaces of the partition (OpenMiso decision, like ADR-0024).
- A partition block can have the `acl`, `key`, `node`, `service`, `session`, `mesh` and `peering` rules and the `namespace` blocks. The `operator`, `keyring`, `event`, `query` and `agent` rules are not in a partition block. The `operator`, `keyring`, `event`, `query` and snapshot rules apply to the whole cluster, so only a token in `default` can use them. A policy in another partition cannot have them (OpenMiso decision).
- A token or a role links only the policies and the roles of its partition (OpenMiso decision).
- An auth method makes tokens only in its partition. A namespace rule can select a namespace of that partition. The token index and the delete of an auth method use the partition of the token as the partition of the auth method (OpenMiso decision). Up to v0.4.4, the login put the token in the `default` partition.
- A partition block gives read access to the partitions that it matches, like a namespace block (OpenMiso decision).
- The policies `global-management` and `global-read-only` have a `partition_prefix` block with all the rules of a partition (OpenMiso decision).
- The delete routine deletes the data of each namespace of the partition, then the nodes, then the namespaces, and last the partition. The state store refuses a partition delete while the partition has a namespace other than `default` (OpenMiso decision).
- The HTTP API reads the partition from the body, then the query parameter `partition`, then the header `X-Miso-Partition`. The token and then `default` give the partition of a request without one (OpenMiso decision).
- Until step 6, a server refuses to join, list or remove the gossip members of a partition other than `default`. Until batch 7e, the peering endpoints refuse a partition other than `default` (OpenMiso decision).
- The nodes, the coordinates, the peerings, the virtual IPs and the gateway services move into a partition. The ACL objects, the config entries, KV and the sessions get a partition with their namespace.

### Steps

1. The data model: `EnterpriseMeta.Partition`, the name rules and `structs.Partition`. Nothing writes another partition.
2. The state store: the partition table, the raft types, the FSM, the snapshot and the serf tag `ft_ap`. Also the partition in each index key.
3. ACL: the `partition` and `partition_prefix` blocks, the token in a partition, and the resolver.
4. The endpoints: RPC, HTTP, `miso partition` and the partition of a request. Step 6 has the `partition` setting of a client agent.
5. The delete routine: it deletes the namespaces of the partition first, and then the partition.
6. Gossip: the LAN gossip pool of each partition, `DisableGossip` and the `partition` setting of a client agent. The user decided this (see Gossip).
7. DNS and the mesh: the `.ap` labels, `destination_partition` and the partition consumers of `exported-services`. Also the SPIFFE IDs and the SNI names.
8. The end: the end conditions.

### Gossip

- Each partition has its own LAN gossip pool on the servers. This is the isolation that the documents give, and `DisableGossip` stops the pool of a partition (user decision, 2026-12-15).
- The user also considered a smaller choice: the client agents of each partition join the LAN pool of `default`. The user did not accept it, because the gossip traffic of the partitions is then not isolated.
- Step 6 is a large change to the gossip layer of the servers. Steps 1 to 5 and 7 do not depend on it. A client agent in a partition cannot join the servers before step 6, so step 6 also has the `partition` setting of a client agent.

#### Design of step 6 (OpenMiso decision)

- All the LAN pools of a server use the one serf LAN port. The pools do not get more ports, because an operator cannot open a new port for each new partition.
- The pool of a partition uses the memberlist label `partition:<name>`. Memberlist puts the label in front of each packet and each stream. With gossip encryption, AES-GCM uses the label as additional data, so a changed label makes the packet invalid. The pool of `default` has no label, so the agents of earlier versions continue to work.
- A routing transport has the one network listener. It removes the label of each packet and each stream, and gives the packet or the stream to the pool of the label. It drops a packet with an unknown label, and closes a stream with an unknown label. Each pool sets `SkipInboundLabelCheck`, because the routing transport does that check.
- Each server starts the pool of each partition that has no delete request and no `DisableGossip`. It stops the pool when the partition gets a delete request or `DisableGossip`. Each server watches the partition table, not only the leader.
- The merge check of a pool refuses a member with the tag of another partition.
- The leader puts the members of the pool of a partition into the catalog of that partition.
- The members, join, force-leave, event and keyring operations select the pool of the partition. A keyring operation changes the keys of each pool. All the pools of a server share one keyring, so a pool that starts later has the current keys. Only the pool of `default` writes the keyring file.
- A server finds the other servers in the pool of `default`. It joins its pool of a partition to the same pool on each of them.
- A client agent sets `partition` in its configuration. It sets the label and the tag `ap` of its pool. A server refuses a `partition` other than `default`.

#### Batches of step 6

- 6a: the routing transport. The pool of `default` uses it. Nothing else changes.
- 6b: the pool of each partition on the servers, the merge check and the operations of the pools.
- 6c: the catalog of the members of each partition. The `Partition` field of the server and client configuration in `agent/consul`. A client of a partition uses the label and the `ap` tag of the partition.
- 6d: the `partition` setting of a client agent in the agent configuration, and the tests of a client agent in a partition.

A client agent in a partition puts a request with no partition into its partition. It refuses a request for another partition with a 400 response. A request for a partition that does not exist also gets a 400 response.

#### Batches of step 7 (OpenMiso decision)

- 7a: the `.ap` label of a DNS query. A query without the label uses the partition of the agent. The canonical name of a service or a node outside `default` has the `.ap` label.
- 7b: `destination_partition` of an upstream, and the partition of the redirect and the failover targets of a service resolver.
- 7c: the partition consumers of `exported-services`.
- 7d-1: the partition in the identity of a service, an agent and a mesh gateway. This is the SPIFFE ID of a CSR and the Envoy node. Batch 7b already gives the partition to the SNI names.
- 7d-2: the partition of the source and the destination of an intention.
- 7d-3: the services of other partitions as upstreams of a transparent proxy.
- 7e: the peerings in a partition. The peering endpoints accept each partition that exists.
- 7f: a request for `default` from a token of another partition. Some requests lose the name `default`, and the server then uses the partition of the token.

#### Batches of step 8 (OpenMiso decision)

- 8a: the tests of the end conditions, and the ACL checks that did not use the partition.
- 8b: the partition and the namespace of a service in a health stream and a peering stream.

#### Design of batch 8b (OpenMiso decision)

- A health stream and a peering stream keep the partition and the namespace of a service, a check and a node.
- An imported service goes into the partition of the peering. It keeps the namespace that it has in the peer.
- The namespace of a peer is not a local namespace, also when the names are equal. So the importer does not need a namespace with that name, and a delete of the local namespace keeps the imported data.
- For an object of a peer, an ACL check uses the rules for the namespace of the token. The rules for imported services do not change: `service:write` on one name or read access to all services.

#### Design of batch 8a (OpenMiso decision)

- Each ACL check uses the partition and the namespace of the object. The checks of a node, a coordinate, a gossip member and a service of the local agent did not use them before.
- A register request needs write access to each stored object that it replaces. The server finds the stored objects in the partition of the node and in the namespace of the service.
- A check can be in a different namespace from the service of the request. Then the token needs write access to the stored service of the check.
- A policy in a partition cannot have the rule `operator`. To manage the namespaces of its partition, a token uses a `namespace` block with the policy `write`.

#### Design of batch 7f (OpenMiso decision)

- In a request, an empty partition is the partition of the token. The name `default` is the default partition. The same rule applies to the namespaces.
- In stored data, the normal form of `default` stays empty. So only the server gives a request its normal form, after it resolves the token.
- The HTTP API keeps the name `default` of the query parameter, the header and the body. The subscriptions, the discovery chain requests and the Envoy bootstrap requests also keep it.
- A proxy knows the partition and the namespace of each request. `DataSources.WithNames` puts the two names into the requests of a proxy, so the token has no effect on them.
- A DNS query always has the names. A query without the `.ap` label uses the partition of the agent, not the partition of the DNS token.

#### Design of batch 7e (OpenMiso decision)

- The keys of the peerings and the trust bundles have the partition in front of the peer name. So two partitions can have a peer with the same name, and a list reads only one partition.
- A peering token has the partition of its peering. The imported services, the nodes and the trust bundle go into the partition of the peering.
- Only a list can use the wildcard partition. The list has only the peerings that the token can read. A mesh gateway in `default` uses this list, so its token needs `peering:read` in each partition with a peering.
- A partition delete first marks each peering of the partition. The peering delete routine then deletes the imported data, the trust bundle and the peering. The partition delete continues after that.
- A request with the partition `default` uses `default`. A request with no partition uses the partition of the token.

#### Design of batch 7d-3 (OpenMiso decision)

- The intentions of a transparent proxy give its upstreams. A service in another partition is an upstream only when its partition exports it to the partition of the proxy. Before this batch, the services of all partitions were upstreams.
- The exports limit only the list of candidates. The intentions then allow or refuse each candidate, as for a service in the same partition.
- A change of the exports wakes the watch, so the proxy gets its new upstreams immediately.

#### Design of batch 7d-2 (OpenMiso decision)

- An intention is in the partition of its destination. A token needs `intentions:write` on the destination in that partition. A token with `intentions:read` on one end can read the intention.
- An empty partition in an intention request is the partition of the token. An empty partition of a source in a `service-intentions` entry is the partition of the entry.
- When an entry is not in `default`, a source in `default` keeps the name `default`. Without the name, the next write of the entry moves the source to the partition of the entry. The same rule applies to the namespaces.
- A partition name in an intention must be exact. The destination partition must exist.
- An intention with an ID (the legacy endpoints) can only be in the `default` partition.
- The authorize endpoint (`/v1/agent/connect/authorize`) still refuses a client from another partition.

Security note for batch 7d-1 (OpenMiso decision): the CE stubs dropped the partition of a SPIFFE ID before the ACL check of the CA. So a token for `web` in `default` could get a certificate for `web` in `p1`. The CA now does the check in the partition of the SPIFFE ID. It also refuses a CSR with a partition or a namespace that is not an exact name. The reason is that the ACL check uses the token values for a wildcard.

#### Design of batch 7c (OpenMiso decision)

The documents say that an export to a partition makes the service available in that partition. They also say that a read needs a token in the partition of the query, with `service:read` and `node:read`. They do not say that the export changes the rules of a token. The rules of a token apply only in its own partition (see Decision). So the export must give a limited read to the tokens of the consumer partition. These are the rules:

- The `exported-services` entry of partition A can name partition B as a consumer. The name must be valid. The wildcard and A itself are not valid.
- A token of B can read the service S in namespace N of A, and its sidecar proxy, when two conditions are true. A exports N/S to B, and the rules of the token give `service:read` for S in namespace N of B.
- A token of B can read a node of A when two conditions are true. The node has an instance of a service that A exports to B. Also, the rules of the token give `node:read` for the node name in B.
- The export gives only read access. It does not give `service:write`, `intention:read` or any other access in A. The read access is the full `service:read` access to S. It includes the config entries with the name S and the discovery chain of S in A.
- An export adds access only when the rules of the token give no decision for A. So a `deny` rule in a partition block has precedence over an export.
- An exact export has precedence over a wildcard export, as with the exports to a peer. A wildcard does not export the service of the servers (`miso`). A service that comes from a peer is not an export.
- Only the servers use these rules, because they read the exports from the state store. The rules read the current exports at each check, so each new request uses a change of the exports.
- A change of the exports closes the event subscriptions of the tokens in the old and the new consumer partitions. The subscribers then connect again and get a new snapshot. A query that waits for an index does not stop for a change of the exports. It uses the change when it returns.
- The name of an `exported-services` entry is the name of its partition. The partition of the entry must exist. The consumer partition can be absent. If an operator makes a partition with that name later, the export applies to it.

### End conditions

- For each partitioned table, a test shows that a token in one partition cannot read or write the objects of another partition.
- Tests check each field of the partition endpoints and of `miso partition`.
- A delete removes all data of the partition and then the partition, also after a change of the leader.
- A snapshot from before this ADR restores, and each object is in `default`.
- Tests resolve each DNS name form with `.ap`.

### Result

Step 8 checked each end condition. Each one is true:

- Isolation: `TestPartitionIsolation` reads and writes each table with a token of another partition. `TestPeering_Partition` checks the peerings. `TestConnectCASign_Partition`, `TestRequestForDefaultPartition` and `TestCatalogRegister_StoredObjects` check more paths.
- The fields: `TestPartitionEndpoint_ApplyReadList`, `TestPartitionHTTP` and `TestPartitionCommands` check each field through RPC, HTTP and `miso partition`.
- The delete: `TestLeader_PartitionDeletion` deletes each kind of data. `TestLeader_PartitionDeletion_NewLeader` stops the routine of the leader, moves the leadership, and the new leader completes the delete.
- The snapshot: `TestFSM_RestoreSnapshotBeforePhase7` restores a snapshot of upstream Consul. Each object is in `default`, and only the `default` partition exists.
- DNS: `TestDNS_ParseLocality_Partitions` and `TestDNS_Partitions` resolve each name form.

The LOC and findings metrics of Phase 7 go into the metrics page at the end of Phase 7.

## Consequences

- Each index key gets one more part. The step 2 of ADR-0024 showed the size of this work.
- The CE refusals of a partition, for example in the peering backend and in the resolver redirects, go away step by step.
