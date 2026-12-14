---
x-okfw-id: "01a260d9-0494-710b-8690-fad413a07f3d"
title: "NASA Power of 10 rule map for Go"
type: "Guide"
tags:
  - "nasa-p10"
  - "lint"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "How semscope and golangci-lint apply each NASA Power of 10 rule to OpenMiso Go code."
---

# NASA Power of 10 rule map for Go

## Tool

`zmake lint-code` runs semscope with the `nasa-p10` ruleset and the overlay in `.semscope/`. `zmake lint-go` runs golangci-lint in strict mode.

## Rule map

| Rule | Setting | Other checks |
|---|---|---|
| 01 no goto, no recursion | Error | — |
| 02 bounded loops | Error. A service event loop needs a comment that gives the reason: `// semscope: allow(NASA-P10-02) <reason>` on the line above the loop. | A retry loop needs a maximum count or a deadline |
| 03 no dynamic allocation | Warning. Go has a garbage collector. | Preallocate, use bounded channels |
| 04 functions of 60 lines or less | Error | `funlen`, `gocognit`, `nestif` |
| 05 two assertions in each function (average) | Error for new code. The full scan of an inherited clean path omits it. See [ADR-0006](/decisions/adr-0006-assertions-only-for-program-invariants--01a260d90439.md). | No `panic` in request paths |
| 06 smallest scope | Error. A codec handle that keeps a cache for each type can be a package variable, with a comment that gives the reason: `// semscope: allow(NASA-P10-06) <reason>` on the line above the variable. | `gochecknoglobals` |
| 07 check return values | Error | `errcheck`, `forcetypeassert` |
| 08 limited preprocessor | Error. Linux only. | `depguard` for `unsafe` and cgo |
| 09 pointer indirection | Error. Depth 1. | — |
| 10 zero warnings | Error | `go vet`, staticcheck, gosec, govulncheck |

## Ratchet

- `tools/ratchet` reads a SARIF report and keeps only the findings on lines that changed after commit `1123b47`. A line that you remove does not count. An untracked file counts as fully changed.
- `zmake lint-code` (semscope), `zmake lint-docs` (lexiscope) and `zmake secrets` (whac) use the SARIF mode. `zmake lint-go` uses the patch mode: the ratchet writes a patch, and golangci-lint reads it with `--new-from-patch`.
- A finding without a location, for example the rule 05 average, does not refer to a line. Only the full scan of a clean path checks it.
- When a path is clean, add it to `.lint-clean`. Then the gates scan all of that path, and all findings count.

## Known semscope defect

semscope reports rule 01 recursion when a method calls a method of a struct field that has the same name as the receiver. An example is `l.l.Lock()` in `func (l *Lock) Lock()`. A minimal test confirmed it in Phase 6 Batch 25a. Do not add an `allow` comment for it. Rename the field, for example to `mu`.

## Generated code

The overlay in `.semscope/openmiso.cue` excludes the generated files: protobuf, deep-copy and mockery output. `scripts/common.sh` has the same pattern.

## Assertions

See [ADR-0006](/decisions/adr-0006-assertions-only-for-program-invariants--01a260d90439.md).

## Baseline

See [LOC and findings baseline](/metrics/loc-and-findings-baseline--01a260d9049a.md).

Related: [ADR-0005](/decisions/adr-0005-build-system-and-quality-gates--01a260d90434.md).
