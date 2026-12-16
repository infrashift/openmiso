---
x-okfw-id: "01a27d0e-6be1-762e-b708-b4a51cd0e833"
title: "ADR-0031: File system certificates for API gateways"
type: "ADR"
tags:
  - "adr"
  - "api-gateway"
  - "tls"
  - "envoy"
  - "phase-7"
x-okfw-created: "2026-12-15T22:13:46-06:00"
x-okfw-timestamp: "2026-12-15T22:13:46-06:00"
description: "An API gateway reads its certificate and its private key from files, and Envoy gets only the paths."
sources:
  - resource: "https://developer.hashicorp.com/consul/docs/reference/config-entry/file-system-certificate"
    id: "entry"
  - resource: "https://developer.hashicorp.com/consul/docs/reference/config-entry/api-gateway"
    id: "gateway"
---

# ADR-0031: File system certificates for API gateways

**Status:** Accepted
**Date:** 2026-12-15

## Context

- The config entry `file-system-certificate` is feature 8b of Phase 7 in the [Roadmap](/roadmap--01a260d9041a.md).
- The config entry `inline-certificate` holds the private key. So the key is in Raft, in each snapshot and in the memory of each server.
- The public documents give the fields: `Certificate` and `PrivateKey` are paths. The API gateway proxy must have access to the files [^entry]. A change of the files applies without a restart of the gateway. A listener names the entry in `TLS.Certificates` [^gateway].
- The documents do not give the ACL rule or the result for a file that does not exist. They do not tell how a listener selects one of two certificates.

## Measurements

We gave file paths to a real Envoy 1.40.1:

| Case | Result |
|---|---|
| Two certificates in one TLS context | Envoy selects the certificate with the SNI. For an unknown host, it uses the first certificate. |
| A move of new files to the path | Envoy uses the new certificate. |
| A write into the old files | Envoy keeps the old certificate. |
| A move of a bad file to the path | Envoy keeps the old certificate. |
| The file does not exist when Envoy gets the path | Envoy rejects the secret. It does not read the file later, when the file exists. A restart of Envoy corrects this. |

## Decision

1. The config entry has the fields of the public documents. Each path must be absolute. A relative path depends on the directory in which Envoy starts. An error does not show the value of a field. An operator can put a private key there by mistake.
2. The ACL rule is the rule of `inline-certificate`: `mesh: "read"` and `mesh: "write"`.
3. The servers and the agents do not read the files. They send only the paths.
4. Envoy watches the files of a certificate only when the certificate is in a secret. So the xDS server sends the certificates as secrets on the stream that Envoy has already.
5. Envoy ignores the secrets of a TLS context that also has an inline certificate. So a listener with a `file-system-certificate` gets all its certificates as secrets. This includes the inline certificates.
6. The server does not know the host names in a file. So such a listener has one filter chain, and Envoy selects the certificate. A listener with only inline certificates does not change.

## Consequences

- The private key stays on the host of the gateway.
- For an unknown host, a listener with a `file-system-certificate` uses its first certificate. A listener with two or more inline certificates uses the leaf certificate of the service mesh, as before.
- An operator must move a new file to the path. A copy into the old file has no effect until Envoy starts again.
- An operator must put the files on the host before the gateway gets the config entry. If not, the operator must start Envoy again. Without a certificate, the listener stops each connection. It does not accept plain text.
- The status of the gateway does not show an error in a file. The agent writes the error of Envoy to its log.
- A token with `mesh: "write"` can name each path on the host of the gateway. Envoy uses a file only when it has a certificate or a key in PEM format.

## Verification

- The Envoy integration case `case-api-gateway-http-file-system-certificate` examines the SNI, the mixed certificates and the move of new files. `zmake test-envoy-integ` runs it.
- The golden files of `agent/xds` have a TCP listener and an HTTP listener with mixed certificates.
