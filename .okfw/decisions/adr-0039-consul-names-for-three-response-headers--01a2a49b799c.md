---
x-okfw-id: "01a2a49b-799c-7a6f-88cc-f21edab0c2f4"
title: "ADR-0039: Consul names for three response headers"
type: "ADR"
tags:
  - "adr"
  - "api"
  - "prometheus"
x-okfw-created: "2026-12-23T14:33:02-06:00"
x-okfw-timestamp: "2026-12-23T14:33:02-06:00"
description: "OpenMiso also sends the index, leader and last contact headers with their Consul names, for Prometheus."
---

# ADR-0039: Consul names for three response headers

**Status:** Accepted
**Date:** 2026-12-23

## Context

- [ADR-0004](/decisions/adr-0004-rename-to-openmiso--01a260d9042f.md) changed the `X-Consul-*` headers to `X-Miso-*`, with no alias.
- The Consul discovery of Prometheus (`consul_sd_configs`) uses the public Consul API client. This client reads the index of a response from `X-Consul-Index`.
- With no such header, the client gives the index 0 and no error. Prometheus compares the index with its last index, which is also 0. So it finds no change, and it discovers no target (finding J10 of the OpenRonin Ansible collection).
- An operator cannot change the header name in Prometheus.

## Decision

- OpenMiso also sends `X-Consul-Index`, `X-Consul-KnownLeader` and `X-Consul-LastContact`. Each has the same value as its `X-Miso-*` header.
- `setIndex`, `setKnownLeader` and `setLastContact` write the two names. So a response never has only one of them.
- No other response header has an alias.
- OpenMiso does not accept a request header with a Consul name. `X-Consul-Token` has no effect. A client sends its token with `Authorization: Bearer`.
- This decision changes ADR-0004 only for these three response headers.

## Consequences

- Prometheus discovers the services of OpenMiso. Use `authorization` with `credentials` or `credentials_file` in `consul_sd_configs`. The `token` field of Prometheus sends `X-Consul-Token`, so it does not operate.
- Without a valid token and with default deny, the service list is empty and Prometheus shows no error.
- Other clients of the Consul API can also read the index. OpenMiso does not promise that they operate. The names of the metadata keys, the DNS domain and the environment variables stay different.

## Results

- `TestSetMeta` checks the headers. `TestParseTokenFromHeaders_ConsulName` checks that `X-Consul-Token` has no effect.
- A test with Prometheus 3.15.1 and default deny used the two forms of the discovery: all services, and a list of names. With v0.4.2, Prometheus found no target in 20 s. With this change, it found each service in 5 s or less. It also found a new service, a new instance and a removed instance. The queries block, so an idle Prometheus sent no request in 8 s.
