---
x-okfw-id: "01a29b46-afc2-7dc6-ab13-5c4ed8eab70a"
title: "ADR-0036: Refresh of a login token"
type: "ADR"
tags:
  - "adr"
  - "security"
  - "acl"
x-okfw-created: "2026-12-21T19:03:50-06:00"
x-okfw-timestamp: "2026-12-21T19:03:50-06:00"
description: "A new bearer token of the same identity refreshes a login token, and the token keeps its secret."
---

# ADR-0036: Refresh of a login token

**Status:** Accepted
**Date:** 2026-12-21

## Context

- A token from `POST /v1/acl/login` has the expiration time `MaxTokenTTL` of its auth method. Before this change, no request could make this time later. `TokenSet` refuses a change of the expiration time.
- OpenRonin logs in with the workload identity of a task or a service (OpenRonin ADR-0046 and ADR-0050). Before a token expires, the client logs in again and gets a new secret. Envoy reads its token only at its start, so OpenRonin restarts each Connect sidecar for a new token.
- To make the restarts rare, the OpenRonin example uses a `MaxTokenTTL` of 30 days. When a node stops for good, nothing logs out its tokens. They stay valid for up to 30 days.
- This work is clean-room ([ADR-0001](/decisions/adr-0001-hard-fork-and-clean-room-policy--01a260d9041f.md)). The design comes from the code of OpenMiso and OpenRonin only.

## Decision

The operator decided (2026-12-21): a login token can get a new expiration time with a new bearer token of the same identity.

- New RPC `ACL.Refresh`, HTTP `POST /v1/acl/refresh` and API `ACL().Refresh`. The request has the token in the usual token header, and the auth method and the new bearer token in the body (`ACLLoginParams`).
- The server refuses the refresh (403) in two cases. The token is not a token of that auth method. Or the binding rules give the new identity other grants than the token has. It compares the roles (by ID), the service identities, the node identities, the templated policies and the namespace. A token that does not exist, or a token after its expiration time, gives "ACL not found".
- The auth method checks the bearer token again, as for a login. So only a process with a valid identity can refresh a token. A stolen token alone cannot get a longer life.
- The new expiration time is now plus `MaxTokenTTL`. A refresh never makes the time earlier. A token without an expiration time, or an auth method without `MaxTokenTTL`, gives the token as it is.
- The token keeps its accessor, its secret, its `CreateTime` and its grants. `ExpirationTTL` of the reply is the time from the refresh to the new expiration time. So a client does not need the clock of the server.
- A global token in a secondary datacenter goes to the primary datacenter, as for a logout. The rate limit sees the refresh as an ACL write.

## Consequences

- A client can keep one secret for the life of a workload. OpenRonin can stop the restart of a Connect sidecar for a new token.
- The `MaxTokenTTL` can be short, for example 1 hour. A token that nobody refreshes then expires soon, also the token of a lost node.
- When an operator changes a binding rule so that an identity gets other grants, the next refresh fails. The client must log in again to get a token with the new grants.
- Each refresh is a Raft write, as a login is.

## Plan

1. `ACL.Refresh`, the HTTP route, the rate limit entry, the metric `acl.refresh` and `ACL().Refresh`. Done.
2. Tests: `TestACLEndpoint_Refresh` (RPC, ten cases), `TestACLEndpoint_Refresh_jwt` (HTTP with a `jwt` method) and `TestAPI_ACLRefresh` (the API with a real agent). Done.
3. OpenRonin uses the refresh for the tokens of tasks and services (OpenRonin ADR-0051). Open.

## Results

- The refresh writes the new expiration time to the token, and the expires index of the state store has the new time. The reaper of the expired tokens uses this index.
- `TestAPI_ACLRefresh` signs an ES256 JWT with the standard library, because the API module has no JWT library.
