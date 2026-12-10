---
x-okfw-id: "01a26219-3822-7b00-abcf-6ceace210010"
title: "ADR-0020: Envoy escape hatches and extensions need mesh write"
type: "ADR"
tags:
  - "adr"
  - "security"
  - "acl"
  - "mesh"
x-okfw-created: "2026-12-10T16:35:49-06:00"
x-okfw-timestamp: "2026-12-10T16:46:08-06:00"
description: "A proxy config with raw Envoy JSON or an Envoy extension needs mesh:write."
---

# ADR-0020: Envoy escape hatches and extensions need mesh write

**Status:** Accepted
**Date:** 2026-12-10

## Context

- The Envoy escape hatches are proxy config keys with raw Envoy JSON, such as `envoy_public_listener_json` and `envoy_cluster_json`. They can change each listener and each cluster of a proxy. This includes the RBAC filters of the intentions.
- Envoy extensions (`builtin/lua`, `builtin/wasm`, `builtin/property-override`, `builtin/ext-authz`, `builtin/aws-lambda`) can also change the filters and clusters of a proxy.
- In Consul 1.16.3, a token with `service:write` can set them. The proxy config is in the service registration, and the upstream config is in `service-defaults`.
- Later Consul changelogs say that these keys need `mesh:write`. The key match must follow the config decoders, which ignore the letter case and accept the Go field name (HCSEC-2026-47). OpenMiso writes the check from these lines ([ADR-0001](/decisions/adr-0001-hard-fork-and-clean-room-policy--01a260d9041f.md)).

## Decision

- A key is an escape hatch when it matches the key name or the Go field name of a raw JSON field. The match ignores `_` and `-`, and uses the Unicode case fold (`strings.EqualFold`).
- These writes need `mesh:write` when the proxy config or an upstream config has an escape hatch, or when they set an Envoy extension:
  - a service registration on the agent, and its sidecar
  - a catalog registration and a transaction service operation on the server
  - a `service-defaults` entry with `EnvoyExtensions`, or with `EnvoyListenerJSON` or `EnvoyClusterJSON` in its upstream config
- `proxy-defaults` already needs `mesh:write`.
- A test reads the `mapstructure` tags of the proxy and bootstrap config types. Each tag with `json` must match an escape hatch, so a new raw JSON field cannot skip the check.

## Consequences

- A tool that registers proxies with escape hatches or extensions needs a token with `mesh:write`.
- The owner of a service cannot add an extension to it with `service:write` only. An operator with `mesh:write` adds it.
- A service in the agent config with an escape hatch needs a token with `mesh:write` for the catalog sync.
