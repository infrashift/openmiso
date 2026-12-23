---
x-okfw-id: "01a260d9-042f-701a-bb1e-2640e8965337"
title: "ADR-0004: Rename to OpenMiso"
type: "ADR"
tags:
  - "adr"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "The project name is OpenMiso, the command is miso, and all names that users see change."
---

# ADR-0004: Rename to OpenMiso

**Status:** Accepted
**Date:** 2026-12-10


## Context

"Consul" is a trademark of HashiCorp. MPL-2.0 does not give rights to a trademark.

## Decision

- The project name is OpenMiso. The command is `miso`.
- The Go module path is `github.com/infrashift/openmiso`. The `api` and `sdk` modules are `github.com/infrashift/openmiso/api` and `github.com/infrashift/openmiso/sdk`.
- Change the `CONSUL_*` environment variables to `MISO_*`.
- Change the `X-Consul-*` HTTP headers to `X-Miso-*`. [ADR-0039](/decisions/adr-0039-consul-names-for-three-response-headers--01a2a49b799c.md) adds the Consul names of three response headers.
- Change the metric prefix to `miso.`.
- Change the DNS domain from `.consul` to `.miso`. The Connect trust domain is `<cluster-id>.miso`.
- Change the protobuf packages from `hashicorp.consul.*` to `openmiso.*`, for example `openmiso.dataplane` and `openmiso.internal.peering`. The gRPC method paths, the type URLs and the buf module name (`buf.build/infrashift/openmiso`) change with them. The `.proto` files keep their HashiCorp copyright lines.
- Use the paths `/etc/miso.d` for the configuration and `/opt/miso` for the data in the documents and the examples. The binary has no built-in default path: the operator gives the data directory and the configuration files.
- Keep the ports 8500, 8501, 8502, 8503, 8300, 8301, 8302 and 8600.
- Do not change the HashiCorp copyright lines.

## Consequences

- A client that speaks to Consul does not speak to OpenMiso without a change. Examples are Envoy bootstrap scripts, consul-template, the Vault and OpenBao Consul secrets engines, and OpenRonin.
- Phase 3 does the rename. The build variable `BINARY` changes from `consul` to `miso`.
- Phase 3 also changes these internal names to `miso`:
  - the catalog service of the servers and the serf role tag
  - the reserved metadata key prefix `miso-`
  - the built-in CA provider and the intention source type
  - the Envoy metadata namespace
  - the syslog tag, the default log file `miso.log` and the internal gRPC scheme
- The Envoy extension field `ConsulVersion` is `MisoVersion`. Its constraint checks the OpenMiso version.
- Messages, errors and help text use the name OpenMiso. An error for a feature that only Consul Enterprise has says that OpenMiso does not support the feature yet.
- Some names stay until a later phase:
  - Phase 5: the `consul { ... }` block of the agent configuration and the config source names `consul` and `consul-dev`. The CUE schema replaces them.
  - Phase 6: the Go identifiers that contain `Consul`, for example `ConsulServiceName`. Phase 6 also changes the help text of 8 metric definition tables that are package variables: `agent.Gauges`, `agent.CatalogCounters`, `consul.ACLCounters`, `consul.ClientCounters`, `consul.RPCCounters`, `usagemetrics.Gauges`, `grpcmiddleware.StatsGauges` and `grpcmiddleware.StatsCounters`. A change to these tables makes the NASA P10 rule 6 check fail, and Phase 6 removes the package variables.
