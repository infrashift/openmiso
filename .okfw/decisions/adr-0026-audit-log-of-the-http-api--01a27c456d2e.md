---
x-okfw-id: "01a27c45-6d2e-72e8-947b-ee6990661895"
title: "ADR-0026: Audit log of the HTTP API"
type: "ADR"
tags:
  - "adr"
  - "audit"
  - "phase-7"
x-okfw-created: "2026-12-15T18:34:14-06:00"
x-okfw-timestamp: "2026-12-15T18:34:14-06:00"
description: "OpenMiso writes two JSON events without secrets for each HTTP request. The format comes from the public Consul documents."
sources:
  - resource: "https://developer.hashicorp.com/consul/docs/monitor/log/audit"
    id: "audit"
  - resource: "https://developer.hashicorp.com/consul/docs/reference/agent/configuration-file/log"
    id: "config"
---

# ADR-0026: Audit log of the HTTP API

**Status:** Accepted
**Date:** 2026-12-15

## Context

- The audit log is item 3 of Phase 7 in the [Roadmap](/roadmap--01a260d9041a.md). [ADR-0013](/decisions/adr-0013-enterprise-features-in-the-ce-seams--01a260d9045f.md) gives the rules: the feature comes from public documents only.
- The public documents give the configuration keys, the fields of an event and the two stages of a request [^audit] [^config]. They say that the log records only the HTTP API, and that a reload does not change the configuration.
- The documents do not say what occurs when a write fails. They do not tell the default mode of a file, the limit of the number of sinks, or how the log protects secrets.
- The public documents no longer have a page for `/v1/operator/audit-hash`.

## Decision

### Behavior from the public documents

- The configuration block `audit` has `enabled` and `sink`. Each sink has a name and the keys `type`, `format`, `path`, `delivery_guarantee`, `mode`, `rotate_duration`, `rotate_bytes` and `rotate_max_files`.
- The only type is `file`, the only format is `json`, and the only delivery guarantee is `best-effort`.
- The audit log needs ACLs. A file needs `rotate_duration` or `rotate_bytes`.
- Each request gives the event `OperationStart` before the agent handles it, and the event `OperationComplete` after that. Only the second event has the response status.
- Only a restart of the agent changes the configuration. Each agent has its own audit log, so the operator must set it on each agent.

### OpenMiso decisions

- **An agent does not run without its audit log.** An incorrect setting, or a file that the agent cannot open, stops the start of the agent.
- **A write error does not stop a request.** The agent log shows the error, and the metric `miso.audit.write_failed` counts it. An error of one sink does not stop the other sinks.
- **No secrets.** An event has the accessor ID of the token, and never the secret ID. It has no query string and no body. It hides the token in the path of an old ACL endpoint.
- **An unknown token** gives an event with the field `auth.error`. The field has a constant text.
- **More fields.** `request.id` is the same in the two events of a request. `request.partition` and `request.namespace` have the values of the query or the headers, because a request can name another partition.
- **All paths.** The log also records a request for an unknown path, a refused method and a profile endpoint.
- **The mode** of a file is `0600` when the configuration has no `mode`. The umask does not change the mode.
- **Devices.** A path below `/dev` is a device and has no rotation. The agent writes to its own stream for `/dev/stdout` and `/dev/stderr`.
- **More than one sink** is possible. Two sinks cannot have the same path.
- `audit.rpc_enabled` has no effect and gives a warning. The public documents do not have the key.

## Consequences

- The agent finds the token before it handles the request. On a client agent, the first request of a token waits for a server. Then the ACL cache has the token for the endpoint and for later requests.
- The log does not record DNS, gRPC or an RPC between agents.
- A request that continues for more than 1 second after the shutdown starts can have no `OperationComplete` event.
- The log does not have the changed data. Use the path, the status and the time to find the change.
- `api.Operator.AuditHash` stays in the `api` module ([ADR-0023](/decisions/adr-0023-the-api-module-keeps-the-exported-names-of-consul--01a272cb4d8b.md)), but no server has the endpoint.

## Example

```cue
acl: enabled: true
audit: {
	enabled: true
	sink: "main": {
		type:             "file"
		format:           "json"
		path:             "/var/log/miso/audit.json"
		mode:             "0640"
		rotate_duration:  "24h"
		rotate_bytes:     25165824
		rotate_max_files: 15
	}
}
```

## Tests

- `TestLoad_Audit` and `TestLoad_AuditErrors` check each configuration key.
- `TestEvent_JSON` checks the field names. `TestLog_ConcurrentWritesAndMode`, `TestLog_Rotation` and `TestLog_OneSinkFails` check the files.
- `TestHTTP_AuditLog` checks the events of 7 requests, and that no secret is in the file.
- `TestHTTP_AuditLog_Network`, `TestHTTP_AuditLog_WriteFails` and `TestWithAudit_Panic` check a stream, a full device and a panic.

[^audit]: The audit log page of the public documents.
[^config]: The log reference page of the agent configuration.
