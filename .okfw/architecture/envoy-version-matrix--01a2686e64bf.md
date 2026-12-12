---
x-okfw-id: "01a2686e-64bf-756b-8d3d-5fb520d3a05e"
title: "Envoy version matrix"
type: "Architecture"
tags:
  - "envoy"
  - "xds"
  - "mesh"
x-okfw-created: "2026-12-11T22:06:34-06:00"
x-okfw-timestamp: "2026-12-11T22:06:34-06:00"
description: "The Envoy versions that OpenMiso supports, and how the tests check the generated configuration against a real Envoy."
---

# Envoy version matrix

## Supported versions

| Envoy | Latest patch | Status |
|---|---|---|
| 1.40 | 1.40.2 | Supported, default |
| 1.39 | 1.39.6 | Supported |
| 1.38 | 1.38.9 | Supported |
| 1.37 | 1.37.11 | Supported, oldest |

- The list is `EnvoyVersions` in `envoyextensions/xdscommon/proxysupport.go`.
  The first entry is the version that the tests use.
- `miso connect envoy` and the xDS server reject an Envoy before 1.37.0.
  `TestDetermineEnvoyVersionFromNode` tests each patch of each supported
  minor version, and `TestCheckEnvoyVersionCompatibility` tests the bounds.
- Consul 1.16.3 supported Envoy 1.23 to 1.26. All of these versions are out
  of support at Envoy. OpenMiso has no feature gates for old Envoy versions.

## Checks against the real Envoy

Two tests give the generated configuration to `envoy --mode validate`. They
run only when an `envoy` binary is on the PATH, and `testing.Short` skips
them.

- `TestGoldenEnvoyValidate` in `agent/xds` puts the latest cluster and
  listener golden files of each case into a static bootstrap. The test
  replaces the short test certificate values with the certificates in
  `test/client_certs`. A route can name a cluster from another file. The
  test adds a stub for each cluster that is not in the case.
- `TestBootstrapGoldenEnvoyValidate` in `command/connect/envoy` validates
  each bootstrap golden file.
- Each test has a skip list. OpenMiso does not accept the input of a
  skipped case from an operator. Examples are two upstreams on one local
  port, and a custom listener without `stat_prefix`.

## Faults that the checks found (Phase 4, Envoy 1.40.1)

- A remote JWKS cluster with `DiscoveryType = "STATIC"` and a host name in
  the URI. Envoy rejects a STATIC cluster with a host name. OpenMiso now
  rejects this config entry.
- A local JWKS that is base64 but not a JSON key set. Envoy rejects the
  listener. OpenMiso now requires a JSON Web Key Set with one or more
  keys in the config entry.
- `miso connect envoy` with a TLS gRPC port and no CA wrote an empty
  `trusted_ca`, and Envoy did not start. The command now stops with an error
  that names `-grpc-ca-file` and `-grpc-ca-path`.

## Open work

- Port the Envoy integration tests in `test/integration/connect/envoy` to
  Podman, and run them with Envoy 1.37 and 1.40.
- Verify the API gateway cold-start crash in the
  [bug register](/bugs/bug-register--01a260d90487.md) with these versions.
