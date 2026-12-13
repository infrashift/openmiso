---
x-okfw-id: "01a260d9-0449-7793-989d-04afc45b51e0"
title: "ADR-0009: Remove the web UI"
type: "ADR"
tags:
  - "adr"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "OpenMiso has no web UI; the HTTP API, the CLI and the DNS interface stay."
---

# ADR-0009: Remove the web UI

**Status:** Accepted
**Date:** 2026-12-10


## Context

Consul 1.16.3 has an Ember web UI in `ui/` (28 MB of source) and embeds the built UI in `agent/uiserver/dist` (5.7 MB). The UI has its own dependency tree. HCSEC-2024-16 is a vulnerability in the UI build tools.

## Decision

- Phase 2 removes `ui/`, `agent/uiserver`, the UI routes of the HTTP server, the UI metrics proxy and the `ui_config` settings.

## Consequences

- The binary is smaller and has no JavaScript dependencies.
- Operators use the CLI and the HTTP API.
- The agent answers `/` with a short text that names the HTTP API path. It answers `/ui/` with status 404.
- The server keeps the internal RPC endpoints that only the UI used, for example `Internal.GatewayIntentions`. A later phase removes the endpoints that have no caller.
- Phase 6 removes `Internal.ServiceTopology` and the `mesh-topology` table of the state store. Only the UI read the table. Each write of a service or a gateway also wrote the table. Now these writes do less work.
