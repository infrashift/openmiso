---
x-okfw-id: "01a2620c-0437-70ee-a14c-b3664fcb1b8b"
title: "ADR-0019: Inbound proxies do not forward the XFCC elements of the client"
type: "ADR"
tags:
  - "adr"
  - "security"
  - "mesh"
x-okfw-created: "2026-12-10T16:21:24-06:00"
x-okfw-timestamp: "2026-12-10T16:21:24-06:00"
description: "The local service gets only the XFCC element of the real connection."
---

# ADR-0019: Inbound proxies do not forward the XFCC elements of the client

**Status:** Accepted
**Date:** 2026-12-10

## Context

- A client can send an `x-forwarded-client-cert` (XFCC) header with a false identity. It can do this through an outbound TCP upstream, which does not change HTTP headers.
- The inbound HTTP listener used `APPEND_FORWARD`. Envoy added the element of the real connection after the elements of the client. The local service got all the elements. A service that reads the first element read the false identity.
- The RBAC rules read the XFCC header only for a peered L7 intention. Also, the connection must come from a local mesh gateway. The false elements do not change the intention result.
- The changelog of Consul 1.21.15 says that the proxy must remove the header of the client. OpenMiso writes the fix from that line and the Envoy documents ([ADR-0001](/decisions/adr-0001-hard-fork-and-clean-room-policy--01a260d9041f.md)).

## Decision

- An inbound HTTP listener without peered L7 intentions uses `SANITIZE_SET`. The local service gets one element, for the connection of the client.
- An inbound HTTP listener with peered L7 intentions keeps `APPEND_FORWARD`, because the RBAC rules must read the element from the mesh gateway. The route then removes the header before it sends the request to the local service.
- The same rule applies to each HTTP service of a terminating gateway. Its RDS routes remove the header.
- `sanitize_x_forwarded_client_cert = true` in the mesh config entry still gives `SANITIZE`.
- The gRPC listener uses the same rules. Before, it used `SANITIZE`, so peered L7 intentions for a gRPC service denied each request.
- A custom public listener does not change.

## Consequences

- A service gets one XFCC element: the identity of the proxy that connects to it.
- A service behind a proxy with peered L7 intentions gets no XFCC header.
- The xDS golden files of each inbound HTTP listener show `SANITIZE_SET`.
