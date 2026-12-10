---
x-okfw-id: "01a261c5-1132-78ad-bd49-57dc2f860a2c"
title: "ADR-0018: Safe request normalization defaults for L7 intentions"
type: "ADR"
tags:
  - "adr"
  - "security"
  - "mesh"
x-okfw-created: "2026-12-10T15:03:54-06:00"
x-okfw-timestamp: "2026-12-10T15:03:54-06:00"
description: "Mesh proxies normalize the path of each inbound HTTP request by default."
---

# ADR-0018: Safe request normalization defaults for L7 intentions

**Status:** Accepted
**Date:** 2026-12-10

## Context

- The RBAC filter of the L7 intentions compares the request path. Envoy does not normalize the path by default. A request for `/public/../admin`, `//admin` or `/public%2F..%2Fadmin` did not match a deny intention for `/admin`. The application can read each of these paths as `/admin` (CVE-2024-10005, HCSEC-2024-22).
- The public Consul documents for 1.20.1 describe a fix with settings in the mesh config entry. There, only path normalization is on by default.
- OpenMiso has no compatibility with Consul 1.16.3 ([ADR-0002](/decisions/adr-0002-no-compatibility-with-consul-1-16-3-data--01a260d90424.md)). The defaults can be the safe values.

## Decision

- The mesh config entry gets `http.incoming.request_normalization`. OpenMiso writes the settings from the public documents and from the Envoy documents ([ADR-0001](/decisions/adr-0001-hard-fork-and-clean-room-policy--01a260d9041f.md)).
- The zero value is the safe value:
  - `insecure_disable_path_normalization = false`: the proxy removes `.` and `..` path segments.
  - `insecure_keep_repeated_slashes = false`: the proxy merges repeated slashes.
  - `path_with_escaped_slashes_action = "UNESCAPE_AND_REDIRECT"` (the default): the proxy sends a redirect to the path without `%2F` or `%5C`. The other values are `KEEP_UNCHANGED`, `REJECT_REQUEST` and `UNESCAPE_AND_FORWARD`.
  - `headers_with_underscores_action = "ALLOW"` (the default). The other values are `REJECT_REQUEST` and `DROP_HEADER`.
- The settings apply to each inbound HTTP connection manager that applies intentions. These are:
  - the public listener of a sidecar
  - a custom public listener (`envoy_public_listener_json`)
  - the service filter chains of a terminating gateway
- For a custom public listener, the mesh config entry values replace the values of the user listener.
- Outbound listeners do not change.

## Consequences

- An application that needs `%2F` in a path gets a redirect. Set `path_with_escaped_slashes_action = "KEEP_UNCHANGED"` for it, and write the intentions for the escaped path.
- An application that expects `//` in a path gets one `/`. Set `insecure_keep_repeated_slashes = true` for it.
- The xDS golden files of each inbound HTTP listener show the three settings.
