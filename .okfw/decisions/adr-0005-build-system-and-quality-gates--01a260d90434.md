---
x-okfw-id: "01a260d9-0434-7373-aeed-83260afe84de"
title: "ADR-0005: Build system and quality gates"
type: "ADR"
tags:
  - "adr"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "zmake is the default with Make parity, and semscope, lexiscope, golangci-lint, whac and govulncheck gate each change."
---

# ADR-0005: Build system and quality gates

**Status:** Accepted
**Date:** 2026-12-10


## Context

OpenMiso uses the infrashift toolchain: zmake, semscope, lexiscope, whac, okfw and golangci-lint. OpenRonin uses the same toolchain and the same gates. OpenMiso copies them.

## Decision

- zmake is the default build tool. Use `zmake <task>`. `make <task>` also works. `scripts/run.sh` uses zmake, and uses GNU Make when zmake cannot run.
- The `Makefile` and the `ZMakefile` have the same targets and the same `## ` help lines. The `parity` task proves this. When you change one build file, change the other file in the same commit.
- `tools.lock` pins each tool. `zmake tools-install` installs the tools in `.tools/`. Go is 1.27.5.
- The quality gates are:
  - `lint-code`: semscope with the `nasa-p10` rules ([Rule map](/guides/nasa-power-of-10-rule-map-for-go--01a260d90494.md))
  - `lint-docs`: lexiscope with ASD-STE100 ([Style guide](/guides/asd-ste100-style-guide--01a260d9048d.md))
  - `lint-go`: golangci-lint in strict mode
  - `secrets`: whac
  - `vuln`: govulncheck. The source scan of the main module needs 17 GB of memory, and a GitHub runner has less. So the CI workflow uses `VULN_MODE=binary`, which scans the built program with 0.2 GB. At `5e0fef5`, the two scans find the same 10 vulnerabilities. Run the source scan on a developer computer.
  - `licenses`: the license of each Go module dependency, from the build and the tests (`scripts/licenses.sh`). A Business Source, Server Side Public or Elastic license fails the gate. A module with no license file fails the gate, unless `ci/license-allow.txt` gives the module and the reason ([ADR-0001](/decisions/adr-0001-hard-fork-and-clean-room-policy--01a260d9041f.md))
  - `wiki`: okfw
  - `changelog`: Keep a Changelog 1.1.0
- The gates apply to the lines that changed after commit `1123b47`, and to the paths in `.lint-clean`. This is the ratchet (`tools/ratchet`).
- `scripts/common.sh` holds the fork commit, the list of Go modules and the pattern of generated files. Each gate script reads it.
- `ci/test-core.json` puts each package of the main module in a test group. `zmake missing` fails when a package is in no group. `zmake test-modules` runs the tests of the other modules.
- gotestsum runs the tests. It runs a failed test again, up to 2 times. The file `bin/reports/test-reruns-<group>.txt` lists each test that passed only on a rerun. Add each one to the [Bug register](/bugs/bug-register--01a260d90487.md).
- One CI workflow (`.github/workflows/ci.yml`) runs `scripts/run.sh ci`.
- Dependabot is off since 2026-12-16. Each of its pull requests started the full CI workflow. The project owner plans a different solution for the dependency updates.

### Test groups of a batch (2026-12-15)

`zmake verify` runs only the `quick` test group and the other Go modules. It does not run the groups `agent`, `consul`, `command` and `connect` of `ci/test-core.json`. So `zmake verify` alone does not show that a change of these packages is correct.

- Before the commit of a batch, run `zmake verify`. Then run `zmake test GOTEST_GROUP=<group>` for each of the four groups.
- Run one group at a time. All groups at the same time cause timeouts. On 2026-12-15, 18 tests failed in such a run, and no test failed in the final result of the separate runs.
- Read `bin/reports/test-reruns-<group>.txt` after each run, and put each flaky test in the bug register.

## Consequences

- New code and changed code must pass all gates.
- Old code becomes clean one package at a time (phase 6).
- `sdk/testutil` runs the `consul` binary that it finds on `PATH`. The test scripts put `bin/` first on `PATH`. If you run `go test` without the tasks, put `bin/` first on `PATH`.
- The modules under `test/integration` need Docker. The gates do not run them.

## Phase 0 test findings

- Go 1.27.5 `go vet` found 3 problems. The deep-copy code of `RuntimeConfig` copied a `tls.Config` with its lock. The peering stream (`peerstream/stream_resources.go`) made a new heartbeat context for each heartbeat, and `go vet` could not prove that each cancel function ran. A timer replaces the context. `gofmt` aligned the fields of one test file again.
- The test certificates in `test/client_certs` were not valid after November 2023. `test/client_certs/generate.sh` now makes certificates that are valid for 100 years.
- The test CA certificate `test/ca/root.cer` was not valid after April 2024. `test/hostname/CertAuth.crt` is not valid after May 2027. Each one has a new signature with the same key and the same subject. They are valid until 2126. The certificates that they signed did not change. `test/ca_path/cert2.crt` is a copy of `test/ca/root.cer`. The golden files of `command/connect/envoy` hold the text of the CA.
- Go 1.21 and later send the TLS 1.3 alert `certificate_required`. `TestAPI_ClientTLSOptions` expected only `bad certificate`.
- Some tests fail under load and pass on a rerun. The [Bug register](/bugs/bug-register--01a260d90487.md) lists them.


## Protobuf generation (phase 2b)

- `zmake proto` runs `build-support/scripts/protobuf.sh`. The script uses the generators from `tools.lock`: buf 1.14.0, protoc-gen-go 1.30.0, protoc-gen-go-grpc 1.2.0, protoc-go-inject-tag 1.3.0 and protoc-gen-go-binary 0.1.0. These are the versions that made the generated files of Consul 1.16.3.
- mog 0.4.0 stops with a panic in `golang.org/x/tools` 0.6.0 when Go is 1.27. mog 0.4.3 (MPL-2.0, a build tool, not Consul code) with `golang.org/x/tools` 0.34.0 also cannot load the packages. `scripts/install-tools.sh` builds mog 0.4.3 in a temporary module that requires `golang.org/x/tools` 0.54.0. With this build, mog makes the same `*.gen.go` files as before.
- The script builds the plugin `protoc-gen-consul-rate-limit` from this repository into a temporary directory at each run.
- The first run changed only comment lines in 6 `*.pb.go` files. It also removed 11 rate limit entries from `agent/grpc-middleware/rate_limit_mappings.gen.go`. Phase 2 removed the v2 resource API that used them.
- `zmake deep-copy` runs the four `deep-copy.sh` scripts in `agent/`. `deep-copy` has the same `golang.org/x/tools` problem as mog, so `scripts/install-tools.sh` builds it the same way. Run the task after a change to a type with a `DeepCopy` method.
- Phase 4 upgrades the generators with the protobuf and gRPC modules: buf 1.76.0, protoc-gen-go 1.36.12, protoc-gen-go-grpc 1.6.2 and protoc-go-inject-tag 1.4.0. protoc-gen-go has the same version as the `google.golang.org/protobuf` module. protoc-gen-go-binary stays at 0.1.0, the last version. The buf configuration stays at version v1, which buf 1.76 reads. The run changed the 33 `*.pb.go` files and no `*.gen.go` file.
- `zmake envoy-packages` runs `scripts/envoy-packages.sh`. It writes `z_xds_packages.go` in `agent/xds` and `troubleshoot/proxy`. It reads the go-control-plane modules `envoy`, `contrib` and `ratelimit` from the module cache. Run the task after an upgrade of these modules.
