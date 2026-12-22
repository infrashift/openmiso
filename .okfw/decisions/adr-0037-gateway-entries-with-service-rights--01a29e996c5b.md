---
x-okfw-id: "01a29e99-6c5b-7b56-b933-5d80b5f0db9a"
title: "ADR-0037: Gateway entries with service rights"
type: "ADR"
tags:
  - "adr"
  - "security"
  - "acl"
  - "gateways"
x-okfw-created: "2026-12-22T10:33:04-06:00"
x-okfw-timestamp: "2026-12-22T10:33:04-06:00"
description: "A gateway entry needs mesh:write, or service:write on the gateway and its linked services."
---

# ADR-0037: Gateway entries with service rights

**Status:** Accepted
**Date:** 2026-12-22

## Context

- In Consul 1.16.3, a write of an `ingress-gateway` or a `terminating-gateway` entry needs `mesh:write`. The `mesh` rule applies to all the gateways and all the mesh entries, and OpenMiso uses it only for a token in the namespace `default`.
- OpenRonin writes the entry of each gateway of a job with a login token (OpenRonin ADR-0052). With `mesh:write`, a job that the binding rule selects can change each gateway in each namespace.
- A `terminating-gateway` gets the certificates of each linked service, and sends traffic as that service. The public Consul documents say that the token of the gateway needs `service:write` on the gateway and on each linked service.
- An `ingress-gateway` sends traffic to the services of its listeners as a client. The intentions of each service still control that traffic.
- This work is clean-room ([ADR-0001](/decisions/adr-0001-hard-fork-and-clean-room-policy--01a260d9041f.md)). The sources are the public documents of Consul and the code of OpenMiso.

## Decision

- `mesh:write` still allows the write of each gateway entry.
- Without `mesh:write`, a token can write a `terminating-gateway` entry when it has `service:write` on the gateway and on each linked service.
- Without `mesh:write`, a token can write an `ingress-gateway` entry when it has `service:write` on the gateway and `service:read` on each service of its listeners.
- A wildcard service (`*`) in the entry needs `mesh:write`.
- The check uses the namespace of the gateway for the gateway, and the namespace of each service for that service. So the narrow rights work in each namespace, not only in `default`.
- A `mesh` or `operator` rule with `read` or `deny` does not stop the narrow rights. This is the same as for `service-defaults`, which needs `service:write` only.
- A delete needs the same rights. A delete request has no services, so `service:write` on the gateway is enough.

## Consequences

- An operator can give a team the right to change its own gateways and nothing else.
- OpenRonin can log in with a service identity for the gateway. A role in the namespace of the group gives `service:write` on the linked services. Its gateway token then needs no `mesh:write`.
- The owner of a gateway can remove a linked service from it, also without `service:write` on that service. To remove a link takes rights away from the gateway.
- Eight old test cases expected a refusal for `service:write` with a `mesh` or `operator` rule of `read` or `deny`. They now expect the write to pass.
- A token in a namespace other than `default` cannot write an entry in `default`. OpenMiso puts an entry without a namespace, or in `default`, in the namespace of the token. This was already so before this change.

## Results

- `TestGatewayConfigEntries_ACLs` checks the rights of both kinds, with the wildcard and without services.
- `TestConfigEntry_Apply_GatewayServiceWrite` writes a `terminating-gateway` entry with a token in the namespace `team-a` and the default policy `deny`. OpenMiso refuses a link to a service with only `service:read`.
