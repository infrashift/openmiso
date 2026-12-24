---
x-okfw-id: "01a2759a-f2a1-7c42-acba-d8dff5d1fa0d"
title: "ADR-0024: Namespaces in the default partition"
type: "ADR"
tags:
  - "adr"
  - "namespaces"
  - "phase-7"
x-okfw-created: "2026-12-14T11:30:18-06:00"
x-okfw-timestamp: "2026-12-14T11:30:23-06:00"
description: "OpenMiso adds namespaces from the public Consul documents, in the default partition only, in eight steps."
sources:
  - resource: "https://developer.hashicorp.com/consul/api-docs/namespaces"
    id: "ns-api"
  - resource: "https://developer.hashicorp.com/consul/commands/namespace"
    id: "ns-cli"
  - resource: "https://developer.hashicorp.com/consul/docs/reference/namespace"
    id: "ns-ref"
  - resource: "https://developer.hashicorp.com/consul/docs/reference/acl/rule"
    id: "acl-rules"
  - resource: "https://developer.hashicorp.com/consul/api-docs/acl/auth-methods"
    id: "auth-methods"
  - resource: "https://developer.hashicorp.com/consul/docs/discover/service/static"
    id: "dns"
  - resource: "https://developer.hashicorp.com/consul/docs/secure-mesh/intention"
    id: "intentions"
  - resource: "https://developer.hashicorp.com/consul/docs/reference/service"
    id: "service-def"
---

# ADR-0024: Namespaces in the default partition

**Status:** Accepted
**Date:** 2026-12-14

## Context

- Namespaces are the first feature of Phase 7 in the [Roadmap](/roadmap--01a260d9041a.md). [ADR-0013](/decisions/adr-0013-enterprise-features-in-the-ce-seams--01a260d9045f.md) gives the rules: the feature goes in the CE seams, and it comes from public documents only ([ADR-0001](/decisions/adr-0001-hard-fork-and-clean-room-policy--01a260d9041f.md)).
- In OpenMiso, `acl.EnterpriseMeta` is an empty struct. Each object is in the namespace `default`, and the code ignores a namespace in a request. The `api` module, the CLI flags of 1.16.3 and the protobuf message `pbcommon.EnterpriseMeta` already have a `Namespace` field.
- The public documents give these facts (see the sources of this concept):
  - The namespace definition has the fields `Name`, `Description`, `ACLs` (with `PolicyDefaults` and `RoleDefaults`), `Meta`, `CreateIndex`, `ModifyIndex` and `DeletedAt`. The name "must be a valid DNS hostname label".
  - The HTTP endpoints are `PUT /v1/namespace`, `GET /v1/namespace/:name`, `PUT /v1/namespace/:name`, `DELETE /v1/namespace/:name` and `GET /v1/namespaces`. A write needs `operator:write`. A read needs `operator:read`, or any access in the namespace. A client can wait on the read and the list endpoints until the data changes.
  - A delete marks the namespace. Then Consul deletes the data of the namespace in the background, and after that the namespace.
  - Policy rules have `namespace` and `namespace_prefix` blocks. A namespace other than `default` does not accept the rules `operator`, `event`, `keyring` and `query`, or a `node` rule with `write`.
  - The policy defaults and the role defaults of a namespace apply only when no rule of the linked policies, roles and service identities applies.
  - An auth method has a `Namespace` and `NamespaceRules`. The first namespace rule that matches gives the namespace of the token.
  - The DNS name of a service can have a `.ns` label. A node name has no namespace label.
  - The intention precedence table has nine levels with the source namespace and the destination namespace.
- The documents do not give some details. This ADR decides them, and it marks each decision as an OpenMiso decision.

## Decision

### Scope

- OpenMiso adds namespaces in the default partition only. Admin partitions are the second feature of Phase 7, with their own ADR. `EnterpriseMeta` gets a `Namespace` field and no `Partition` field. A request that gives a partition other than `default` gets an error.
- Nodes, coordinates, prepared queries, peerings, the CA, federation states and the system metadata stay global. They are in the namespace `default`.
- These objects are in a namespace: services, the checks of services, KV entries, sessions, intentions and the config entries of a service.
- The ACL tokens, policies, roles, binding rules and auth methods are also in a namespace.

### Names (OpenMiso decision)

- A namespace name has 1 to 63 characters: lowercase letters, digits and hyphens. It starts and ends with a letter or a digit. This is a DNS hostname label in one case.
- The server makes each namespace name in a request lowercase before it validates the name. DNS names do not have case, so two names that differ only in case are the same namespace.
- `default` always exists. Its description is "Builtin Default Namespace". A delete of `default` gets an error.
- `*` is the wildcard. A read or a list can use it. A write cannot use it, and no namespace can have the name `*`.

### Data

- `acl.EnterpriseMeta` gets the field `Namespace string` with `omitempty` in JSON and in msgpack. An empty value means `default`. Old raft logs and old snapshots have no value, so each old object is in `default`.
- `structs.Namespace` has the fields of the public definition. `Meta` uses the limits of the service metadata. `PolicyDefaults` and `RoleDefaults` are lists of `ACLLink`. The server keeps the ID of each link.
- Two raft message types are new: `NamespaceUpsertRequestType` (44) and `NamespaceDeleteRequestType` (45). The FSM snapshot writes the namespaces.
- The state store has no row for `default` until a write changes it. A read or a list gives the built-in definition when the row is not there. So no server writes a namespace raft entry before each server can read it (OpenMiso decision). Step 2 changed this decision. The first plan was that the leader writes the row when it starts.
- The state store adds the namespace as the last part of each index key of a table in a namespace. memdb builds the indexes again at each start, so the stored data does not change. memdb finds each key that starts with the query key. So a query with the wildcard namespace leaves out the namespace part, and it finds the key in each namespace. This is an OpenMiso decision. Step 2 changed it: the first plan put the namespace first.
- An index that has no namespace part, for example the node index of the services, gets a filter. The filter removes the objects of the other namespaces. A node delete uses the node index without the filter, so it removes the services and the checks of each namespace.
- The KV table and the tombstones put the namespace first in the key, because most KV queries use a prefix of the key. So a KV query cannot use the wildcard namespace. The lock delay of a key also has the namespace (OpenMiso decision).
- A session ID is unique in all namespaces, so the ID index of the sessions has no namespace part. A read compares the namespace of the session after the lookup. A KV lock can use a session of another namespace. Each key of a session uses its own namespace when the session ends.
- A service check of a session without a namespace is in the namespace of the session. The node checks of a session are in `default`.
- The checks of a node have no service. They are in the namespace `default`. A health query for a service in a namespace gets the checks of the node and the checks of the service.
- The key of a config entry is the kind, the name and then the namespace. A list of a kind has no namespace part in its key, so the store filters the list by namespace. The link index of the discovery chain and the source index of the intentions also end with the namespace.
- A service-intentions entry is the destination of its intentions. So a list of the intentions in a namespace keeps the entries in that namespace. A source can be in a different namespace.
- The name keys of the ACL policies, the ACL roles and the auth methods end with the namespace. So two namespaces can have a policy with the same name. The auth method key of the binding rules and the service name key of the tokens also end with the namespace.
- An ACL ID is unique in all namespaces. A read by ID with a namespace compares the namespace of the object after the lookup. A read by ID without a namespace finds the object in each namespace. The resolver uses this form. A read of a token by its secret ID also finds the token in each namespace.
- A token has the field `AuthMethodNamespace`, the namespace of its auth method. A rule of an auth method in `default` can put the token in another namespace. So the auth method key of the tokens uses this field.
- The filter `authmethod` of the token list gives the tokens of the auth methods with that name in each namespace. The parameter `authmethod-ns` selects one namespace, and `default` is a permitted value. The upstream documents use the namespace of the request when the parameter is absent. Then a list of `infra` is empty when the auth method is in `default`, and nothing tells the operator why. So OpenMiso does not do this (OpenMiso decision). The cause was finding J16 of the OpenRonin Ansible collection. Each token in the list shows its `AuthMethodNamespace`.
- The index table keeps one entry for each table and each service name, for all namespaces. So a query that waits for a change can return when an object of another namespace changes. The result is the same, and the code stays simple (OpenMiso decision).
- A write into a namespace that does not exist gets the error `namespace not found`. A write into a namespace that has a `DeletedAt` value gets the error `namespace is being deleted`. Until step 4, the server and the agent refuse each namespace other than `default`, as 1.16.3 does. The server does this in `validateEnterpriseRequest`. So steps 1 to 3 do not change the behavior.
- A read or a list in a namespace that does not exist gives an empty result (OpenMiso decision).

### ACL

- `acl.AuthorizerContext` gets the namespace. The authorizer of a token uses the namespace of the resource.
- The policy rules parser accepts `namespace: "<name>": { }` and `namespace_prefix: "<prefix>": { }` blocks in the CUE form and in the JSON form of the rules. OpenMiso has no HCL form of the rules ([ADR-0007](/decisions/adr-0007-cue-replaces-hcl--01a260d9043e.md)). A block accepts `policy`, `acl`, `key`, `key_prefix`, `session`, `session_prefix`, `service`, `service_prefix`, `node` and `node_prefix`.
- `acl.AuthorizerContext` gets the namespace of the resource. The authorizer uses the rules in this order: the exact namespace block, the block of the longest namespace prefix, and then the top-level rules. The top-level rules apply only in the namespace of the token. A context with the wildcard namespace uses the namespace of the token. The endpoints check each object with its own namespace (OpenMiso decision).
- A token in a namespace other than `default` gets no access from the rules `agent`, `event`, `keyring`, `mesh`, `peering`, `operator` and `query`. It also gets no snapshot access and no node write access. This is also true for a linked policy from `default` (OpenMiso decision).
- A token or a role outside `default` cannot have node identities, because a node identity gives node write access (OpenMiso decision).
- A policy, a role or a token in a namespace other than `default` grants access only in its namespace. Its rules cannot have a namespace block (OpenMiso decision). They cannot have the rules `operator`, `event`, `keyring` or `query`, or a `node` rule with `write`.
- A token or a role in a namespace can link a policy or a role of its namespace or of `default`. The rules of a linked policy from `default` apply in the namespace of the token. The namespace blocks of that policy apply only to a token in `default` (OpenMiso decision).
- The resolver reads the policy defaults and the role defaults of the namespace each time that it resolves a token. So a change of the defaults applies to all tokens in the namespace, and not only to new tokens (OpenMiso decision). The defaults come after the rules of the token and before the default policy of the agent. A server reads the namespace from its state store. A client cannot read the defaults until step 4 adds an RPC for them.
- A create, an update or a delete of a namespace needs `operator:write`, or `policy = "write"` in a namespace block that matches the name. A read needs `operator:read`, or any access in the namespace. The list shows only the namespaces that the token can read, and it sets the header `X-Miso-Results-Filtered-By-ACLs`.
- An auth method in `default` can have `NamespaceRules`. Each rule has a `Selector` and a `BindNamespace`, which can have template values. The first rule that matches gives the namespace of the token. Without a match, the token is in the namespace of the auth method. The server makes the computed namespace lowercase and checks the name. A login into a namespace that does not exist gets `namespace not found`.
- The server refuses a namespace rule without a `BindNamespace`, or with a `Selector` that does not compile for the identity of the auth method type. The commands `miso acl auth-method create` and `update` set the rules with the flags `-namespace-rule-selector` and `-namespace-rule-bind-namespace`. The two flags at the same position make one rule. In `update`, the flags replace all the rules, and without the flags the rules do not change.

### Requests

- A request selects a namespace in this order:
  1. the `Namespace` field of the body
  2. the `ns` query parameter
  3. the `X-Miso-Namespace` header. Phase 3 changed the `X-Consul-` prefix of the headers to `X-Miso-`.
  4. the namespace of the request token
  5. `default`
- The auth method API documents this order, and OpenMiso uses it for each endpoint.
- The agent keeps its local services and checks by namespace and ID. A service definition has a `namespace` field. A service does not get the namespace of its token.
- The HTTP flags of the CLI get `-namespace`. The `api` module already reads the environment variable `MISO_NAMESPACE`.
- The agent endpoints accept a namespace, but not the wildcard, because each local service and check is in one namespace. `ServiceID.String()` and `CheckID.String()` put the namespace in front of the ID outside `default`, for the logs and the errors. The watch IDs of `proxycfg` keep the 1.16.3 form until step 7 (OpenMiso decision).
- The server refuses a request for a namespace that does not exist with `namespace not found`. A read can use a namespace with a delete request. The state store refuses a write into it.
- The HTTP API answers such a request with the status 400, as for a partition that does not exist (ADR-0025). The status is not 404, because 404 tells that the object is not in the namespace. Before v0.4.4 the status was 500 (finding J8 of OpenRonin).
- A client agent reads the namespace defaults from the servers with the token of the request. It keeps at most 128 namespaces for the role TTL (OpenMiso decision).
- The policies `global-management` and `global-read-only` get a `namespace_prefix ""` block. The block gives write or read access to the keys, services, intentions, sessions and ACL data of each namespace. It has no node rules, because the nodes are not in a namespace (OpenMiso decision).
- A health result has a node and a service. So the authorizer reads the node with the block of the namespace first. Then it uses the top-level node rules of a token in `default`. A node rule in the block has priority. The token also needs read access to the service in its namespace. A token outside `default` does not change (OpenMiso decision).
- A node write uses the same order. First it uses the node rule of the block of the namespace. Then it uses the top-level node rules of a token in `default`. So the node identity of an agent can deregister a service of its node in each namespace. The agent uses its own token for this when the token of the service is gone. Before v0.4.1 the top-level node rules did not apply to a write outside `default`, and such a service stayed in the catalog (OpenMiso decision, 2026-12-22).
- Each type with a namespace puts it in the ACL context. Some 1.16.3 types had an empty `FillAuthzContext` method: `DirEntry`, `TxnServiceOp`, `TxnCheckOp` and the intention types. Batch 4c found that a `default` token could then write keys in each namespace. Batch 4c fixed this before the endpoints accepted other namespaces (OpenMiso decision).

### Endpoints and CLI

- The HTTP endpoints are the five endpoints of the public API. The `partition` query parameter accepts only `default`.
- An update replaces the definition. A `Name` in the body must be empty or the same as the name in the path (OpenMiso decision).
- The RPC endpoints are `Namespace.Apply`, `Namespace.Read` and `Namespace.List`. `Namespace.Apply` has the operations `upsert` and `delete`. The server finds the ID of each ACL default by its ID or its name, first in the namespace and then in `default`. A read of a namespace that does not exist gives no namespace and no error.
- `miso namespace` has the subcommands `create`, `read`, `update`, `write`, `delete` and `list`, with the flags of the public CLI documents. `update -merge-acls` and `update -merge-meta` merge in the CLI. `write` reads JSON or CUE, because CUE replaces HCL ([ADR-0007](/decisions/adr-0007-cue-replaces-hcl--01a260d9043e.md)).

### Delete

- A delete sets `DeletedAt` through raft. A read of the namespace still works.
- A leader routine deletes the data of each marked namespace, table by table. Each raft write deletes at most 128 objects. When no data stays, the routine deletes the namespace with `NamespaceDeleteRequestType`.
- `DeletedAt` is in the state, so a new leader continues the delete.
- The routine deletes the data in this order. First, one transaction deletes the services, the checks, the sessions and the KV entries. It keeps the data that peers imported (changed in batch 8b of [ADR-0025](/decisions/adr-0025-admin-partitions--01a278b018b1.md)). Then it deletes the config entries. Last, it deletes the ACL tokens, binding rules, auth methods, roles and policies. It deletes the config entries that use other entries first, so that each delete keeps the discovery chains valid (OpenMiso decision).
- Each raft write deletes at most 128 objects, and the routine does at most 10 raft writes each second. When a delete fails, the routine waits 10 seconds and tries again (OpenMiso decision).
- A secondary datacenter deletes only its own data and its local tokens. The primary datacenter deletes the config entries, the global ACL data and the namespace (OpenMiso decision).

### Datacenters

- In a WAN federation, the primary datacenter owns the namespaces. A write in a secondary datacenter goes to the primary datacenter. The secondary datacenters replicate the namespaces, as they replicate the ACL policies.
- The namespace replication uses the rate limits of the config entry replication. It needs a replication token with `operator:read`. The replication deletes each namespace that is not in the list. So when the primary datacenter hides a namespace from the token, the round stops with an error (OpenMiso decision).
- The ACL replication and the config entry replication read each namespace. An object can arrive before its namespace. Then the replication round fails with `namespace not found`, and the next round writes it (OpenMiso decision).
- When the primary datacenter deletes a namespace, a secondary datacenter deletes it at once if no data of it stays. Else the secondary marks it for delete. Its delete routine deletes the local data, waits for the ACL replication and the config entry replication, and then deletes the namespace (OpenMiso decision).

### DNS and the mesh

- A service name has the forms `[<tag>.]<service>.service[.<namespace>.ns][.<datacenter>.dc].<domain>` and `[<tag>.]<service>.service.<namespace>.<datacenter>.<domain>`. The `.connect` and the `.ingress` names use the same forms. A virtual IP name has the form `<service>.virtual[.<namespace>].<peer>.<domain>`. A `.ap` label accepts only `default`.
- A name without a namespace label uses `default`. OpenMiso does not add an option that changes this.
- The labels `ns`, `ap`, `dc` and `peer` can occur in each order, and each one time. A name with more than one of a label, a namespace name that is not valid, or the wildcard gets no answer (OpenMiso decision).
- The canonical name of a service outside `default` has the form `<service>.service.<namespace>.ns.<datacenter>.dc.<domain>`. A service in `default` keeps the form of Consul 1.16 (OpenMiso decision).
- The DNS token reads the services of another namespace only with a `namespace` block or a `namespace_prefix` block for that namespace.
- An upstream has `destination_namespace`. The SPIFFE ID and the SNI name of a service have its namespace.
- The intention match uses the nine levels of the public precedence table. When two intentions have the same level, `deny` wins.
- A destination namespace cannot be the wildcard, so the levels 1 to 3 do not occur. In one destination, each source is unique, so two intentions that match one request do not have the same level (OpenMiso decision).
- A match by source also reads the intentions with the source `*/*`. A match by destination does not use a wildcard namespace (OpenMiso decision).
- An upstream without `destination_namespace` uses the namespace of the local service. An explicit `default` stays `default`. An upstream of a peer keeps the namespace of the peer.
- A route, a split, a redirect and a failover without a namespace use the namespace of their config entry.
- The proxy-defaults, mesh and jwt-provider entries are only in the default namespace. They apply to the services of each namespace (OpenMiso decision).
- The string form of a service ID, a service name and an upstream ID is `<namespace>/<value>` outside `default`. In `default`, a value without a "/" keeps the form of Consul 1.16, so the cache keys and the Envoy names do not change. A value with a "/" gets the form `default/<value>` (OpenMiso decision).
- Peering sends the same string form for a service outside `default`. OpenMiso did not test a peer of another Consul version with a namespace (OpenMiso decision).
- The source of an intention can name a namespace that does not exist, as it can name a service that does not exist. The destination namespace must exist (OpenMiso decision).

### Mixed versions

- A server of an earlier OpenMiso version does not know the `Namespace` field. It can put the objects of each namespace in `default`. So the leader refuses a namespace create until each server runs a version with namespaces (OpenMiso decision).
- Each server sets the serf tag `ft_ns=1`, as `ft_fs` does for federation states. All OpenMiso versions report the same version number, so the leader uses this tag and not the version.

### Steps

1. The data model: `EnterpriseMeta.Namespace`, the name rules and `structs.Namespace`. Nothing writes another namespace.
2. The state store: the namespace table, the raft types, the FSM, the index keys, the wildcards and the conversions. Batch 2a: the table, the raft types, the FSM, the snapshot and the serf tag. Batch 2b: the index keys of the catalog, the wildcards and the conversions. Batch 2c: the index keys of KV and sessions, and their write checks. Batch 2d: the index keys of the config entries and the intentions, and their write checks. Step 3 adds the index keys of the ACL tables.
3. ACL: the authorizer context, the rules parser, the ACL objects in a namespace, the defaults and the auth methods. Batch 3a: the index keys of the ACL tables, the link scope and the write checks. Batch 3b: the authorizer context and the namespace blocks of the rules. Batch 3c: the resolver and the defaults of a namespace. Batch 3d: the namespace rules of the auth methods.
4. The endpoints: RPC, HTTP, the namespace of a request, the local state of the agent and the CLI. Batch 4a: the RPC endpoint `Namespace` and its ACL checks. Batch 4b: the HTTP endpoints, the `api` module and `miso namespace`. Batch 4c: the namespace of each request and the namespace defaults on a client. Batch 4c also ends the guards of step 1. Batch 4d: the local state of the agent by namespace.
5. The delete routine.
6. The replication to the secondary datacenters.
7. DNS, the upstreams, the intentions and the names of the mesh. Batch 7a: the DNS names. Batch 7b-1: the identity of a service in a namespace. This is the SPIFFE ID of a CSR, the intentions, the authorize request and the Envoy node. Batch 7b-2: the upstreams, the discovery chain, the proxycfg IDs and the proxy defaults. Batch 7c: the intention precedence.
   - Security note (OpenMiso decision): the CE stubs gave `default` for the namespace of a SPIFFE ID and of an intention. So after step 4, a token for `default/web` could get a certificate for `team-a/web`. Also, the RBAC rules of Envoy did not separate the namespaces. Batch 7b-1 closes these gaps first.
8. The end: the end conditions and the metrics.

### End conditions

- For each table in a namespace, a test shows that a token in one namespace cannot read or write the objects of another namespace.
- Tests check each field of the namespace endpoints and of `miso namespace`.
- A delete removes all data of the namespace and then the namespace, also after a change of the leader.
- A snapshot from before Phase 7 restores, and each object is in `default`.
- Tests resolve each DNS name form of this ADR.

### Result

Step 8 checked each end condition. Each one is true:

- Isolation: `TestNamespaceIsolation` checks the catalog, the health checks, KV, the sessions, the config entries, the intentions and the ACL policies. `TestNamespaceEndpoint_RequestNamespace`, `TestConnectCASign_Namespace` and `TestMakeRBACNetworkFilter_SourceNamespace` check more paths.
- The fields: `TestNamespaceEndpoint_AllFields`, `TestNamespaceHTTP_AllFields` and `TestNamespaceCommands` check each field through RPC, HTTP and `miso namespace`.
- The delete: `TestLeader_NamespaceDeletion` deletes each kind of data. `TestLeader_NamespaceDeletion_NewLeader` stops the routine of the leader, moves the leadership, and the new leader completes the delete. `TestNamespaceReplication` checks a secondary datacenter.
- The snapshot: `TestFSM_RestoreSnapshotBeforePhase7` restores a snapshot of upstream Consul. Each object is in `default`, and only the `default` namespace exists.
- DNS: `TestDNS_ParseLocality_Namespaces` and `TestDNS_ServiceLookup_Namespaces` resolve each name form.

The LOC and findings metrics of Phase 7 go into the metrics page at the end of Phase 7.

## Consequences

- Phase 7 changes many functions of the state store, ACL and the endpoints. The ratchet counts each changed function, so many old functions become smaller helper functions.
- Each step adds lines to `CHANGELOG.md` for the changes that a user can see.
- OpenMiso does not try to be compatible with the snapshots or the raft logs of Consul Enterprise.
- A reviewer must check the source of each part of the feature. It must come from the public documents of this concept, or from this ADR.
