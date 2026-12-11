---
x-okfw-id: "01a2655d-c6e1-76b7-8098-0b104c421696"
title: "ADR-0022: go-msgpack v2 replaces the codec of consul-net-rpc"
type: "ADR"
tags:
  - "adr"
  - "security"
  - "dependencies"
x-okfw-created: "2026-12-11T07:49:34-06:00"
x-okfw-timestamp: "2026-12-11T07:49:34-06:00"
description: "The go-msgpack v2 codec and the internal msgpackrpc package replace the codec of consul-net-rpc, to fix CVE-2026-87106."
---

# ADR-0022: go-msgpack v2 replaces the codec of consul-net-rpc

**Status:** Accepted
**Date:** 2026-12-11

## Context

- CVE-2026-87106 (HCSEC-2026-35): the msgpack decoder in `consul-net-rpc` allocates the length that a message gives before it reads the data. One request header or body with a length of 4 GiB makes the server allocate 4 GiB or more. An array of 4 Gi strings stops the process. The decoder reads the header before the ACL check, so a client with no token can send it.
- The newest `consul-net-rpc` (2026-04-22) has the same decoder. Its codec changes are lint changes only.
- `github.com/hashicorp/go-msgpack/v2` (MIT) starts each string, slice and map at a small size and grows it as the data arrives (`MaxInitLen`). `raft` 1.7 and later use it.
- [ADR-0002](/decisions/adr-0002-no-compatibility-with-consul-1-16-3-data--01a260d90424.md) removes the need to read the msgpack data of Consul 1.16.3.

## Decision

- `github.com/hashicorp/go-msgpack/v2/codec` replaces `github.com/hashicorp/consul-net-rpc/go-msgpack/codec` for the RPC messages, the Raft log, the snapshots and the user events.
- The package `internal/msgpackrpc` replaces `consul-net-rpc/net-rpc-msgpackrpc`. It gives `NewCodecFromHandle` and `CallWithCodec`. Each codec keeps its own sequence number, so the package has no package variable. `Close` is safe when two goroutines call it.
- OpenMiso keeps `consul-net-rpc/net/rpc`, the copy of the Go `net/rpc` package.
- The handles keep the behavior of the old codec in three places:
  - They read only the `codec` struct tag. go-msgpack v2 also reads the `json` tag by default, and the tag `json:"-"` on `CAConfiguration.ClusterID` removed the cluster ID from the Raft entry. Then the CA did not start.
  - They write a positive integer as an unsigned integer (`PositiveIntUnsigned`). A value in a `map[string]any` comes back as a `uint64`, as before.
  - The codec gives the read or write error of the connection itself, for example `io.EOF` or a timeout. go-msgpack v2 puts these errors in its own type, which has no `Unwrap` method.
- go-msgpack v2 decodes a zero-length byte value as an empty slice. The old codec gave nil. The state store keeps an empty KV value as nil, so the HTTP API gives null for it, as before. `TestStateStore_KVSSet_EmptyValueIsNil` checks this.
- A decoded time is in UTC. The old codec gave the local time zone. The time does not change, only its zone.
- `depguard` stops a new import of the old codec and of `net-rpc-msgpackrpc`.
- `structs.MsgpackHandle` stays a package variable, because the handle keeps the cache of the encode and decode function of each type. See the [Rule map](/guides/nasa-power-of-10-rule-map-for-go--01a260d90494.md).

## Consequences

- An OpenMiso server cannot read the Raft log, a snapshot or an RPC message of Consul 1.16.3 or of an OpenMiso build before this change. The two codecs do not write all types in the same way.
- `TestEncodeDecode_KeepsJSONSkippedFields` in `agent/structs` and `TestCodec_ConnErrors` in `internal/msgpackrpc` fail without the first and the third item above.
- The HTTP API gives a time from a server in UTC.
- `TestCodec_LengthLimit` in `internal/msgpackrpc` is the regression test. With the old codec, 4 of its 5 cases fail: two allocate 4 GiB and two stop with "out of memory".
- The upgrade moved `golang.org/x/crypto`, `x/net`, `x/sys`, `x/text` and `google.golang.org/protobuf` to the versions that go-msgpack v2 needs.
