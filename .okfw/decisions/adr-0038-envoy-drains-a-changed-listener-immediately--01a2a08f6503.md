---
x-okfw-id: "01a2a08f-6503-7178-8eff-f2daebb0e9c2"
title: "ADR-0038: Envoy drains a changed listener immediately"
type: "ADR"
tags:
  - "adr"
  - "security"
  - "envoy"
  - "mesh"
x-okfw-created: "2026-12-22T19:41:21-06:00"
x-okfw-timestamp: "2026-12-22T19:41:21-06:00"
description: "miso connect envoy uses --drain-strategy immediate, so a new intention applies to an open HTTP connection."
---

# ADR-0038: Envoy drains a changed listener immediately

**Status:** Accepted
**Date:** 2026-12-22

## Context

- A new intention changes the RBAC filter in the public listener of a sidecar. Envoy keeps the listener and replaces its filter chain. An open connection stays on the old filter chain until it closes. So it keeps the old RBAC filter.
- OpenRonin found on a Google Cloud lab that a deny intention took effect after 17.8 s to 70.6 s (finding J4). The listener in Envoy changed 0.7 s to 3.0 s after the write. So the delay is in Envoy, not in OpenMiso.
- Up to Envoy 1.39, a change of a filter chain always used the drain strategy `immediate`. Envoy then closed an open HTTP connection at its next response. Since Envoy 1.40.0, it uses the option `--drain-strategy`, and the default is `gradual`. The release notes of Envoy 1.40.0 give this change in the area "drain".
- With `gradual`, each response closes the connection at random. The probability increases from 0 to 1 in the first half of the drain time (300 s of 600 s). A connection with no requests stays for 400 s to 600 s.
- The integration tests in `test/integration/connect/envoy` start Envoy with `--drain-time-s 1`. So they cannot find this.

## Decision

- `miso connect envoy` starts Envoy with `--drain-strategy immediate`.
- It does not add the option when the user gives `--drain-strategy` after `--`. Envoy does not accept the option two times.
- It does not add the option when the user gives a hot restart option. During a hot restart, the gradual drain moves the connections to the new process slowly.
- The drain time stays at the default of 600 s. At the end of this time, Envoy closes each connection that is still on the old filter chain. It does this also in the middle of a request. Also, `--drain-time-s` turns hot restart on in this command.
- The bootstrap does not set the runtime guard `envoy.reloadable_features.filter_chain_drain_uses_configured_strategy`. Envoy removes such a guard after some releases, and Envoy 1.37 to 1.39 do not know it.

## Consequences

- With HTTP, a new intention takes effect at the second request on each open connection. The first request can get the old answer, and its response closes the connection.
- With TCP, nothing changes. Envoy examines a TCP connection only when it opens. A connection that is open when the access stops stays until the end of the drain time of 600 s. This is so in each Envoy version.
- `miso connect envoy -bootstrap` only writes the bootstrap. A program that starts Envoy itself must give the option. OpenRonin does this (OpenRonin ADR-0055).

## Results

- `TestExecEnvoy` checks the default, the value of the user in its two forms, and the hot restart options.
- The Connect root check of OpenRonin checks the effect with Envoy 1.40.2 (OpenRonin ADR-0055).
