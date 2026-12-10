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
  - `vuln`: govulncheck
  - `wiki`: okfw
  - `changelog`: Keep a Changelog 1.1.0
- The gates apply to the lines that changed after commit `1123b47`, and to the paths in `.lint-clean`. This is the ratchet (`tools/ratchet`).
- `scripts/common.sh` holds the fork commit, the list of Go modules and the pattern of generated files. Each gate script reads it.
- `ci/test-core.json` puts each package of the main module in a test group. `zmake missing` fails when a package is in no group. `zmake test-modules` runs the tests of the other modules.
- gotestsum runs the tests. It runs a failed test again, up to 2 times. The file `bin/reports/test-reruns-<group>.txt` lists each test that passed only on a rerun. Add each one to the [Bug register](/bugs/bug-register--01a260d90487.md).
- One CI workflow (`.github/workflows/ci.yml`) runs `scripts/run.sh ci`.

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

