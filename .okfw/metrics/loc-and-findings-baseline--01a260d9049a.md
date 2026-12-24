---
x-okfw-id: "01a260d9-049a-724e-9917-d1ad9917ae81"
title: "LOC and findings baseline"
type: "Metric"
tags:
  - "metrics"
  - "loc"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "Line counts and lint findings at the start and after each phase."
---

# LOC and findings baseline

## How to measure

- Lines of code: run `zmake loc` (`scripts/loc-report.sh`). It counts the lines of the files that git tracks. `scripts/common.sh` gives the pattern of generated Go files.
- semscope: `semscope scan -r nasa-p10 -r .semscope --fail-level none --format sarif .`, then count the results of each rule.
- govulncheck: `zmake vuln`. The reports are in `bin/reports/`.
- whac: `whac scan --format sarif .`, then count the results of each level.

Measure at the end of each phase. Add one row to each table.

## Lines of code

| Phase | Commit | Handwritten Go | Go tests | Generated Go | Other text | Binary files | Tracked files |
|---|---|---|---|---|---|---|---|
| Start (Consul 1.16.3) | `1123b47` | 256,468 | 342,714 | 52,296 | 513,671 | 188 | 10,243 |
| End of Phase 0 | `f4bbb15` | 257,231 | 343,097 | 52,295 | 491,396 | 180 | 9,224 |
| End of Phase 1 | `6ed3243` | 253,553 | 339,539 | 50,863 | 319,417 | 29 | 8,353 |
| End of Phase 2 | `2c0f52a` | 241,130 | 323,330 | 39,895 | 117,214 | 19 | 3,212 |
| End of Phase 2b | `15b5d5b` | 242,166 | 324,826 | 40,181 | 117,588 | 19 | 3,237 |
| End of Phase 2c | `f9fe768` | 243,163 | 327,608 | 40,173 | 118,037 | 19 | 3,293 |
| End of Phase 3 | `dede128` | 243,191 | 327,145 | 39,964 | 117,184 | 19 | 3,287 |
| End of Phase 4 | `9d6d693` | 244,355 | 328,274 | 34,729 | 115,108 | 19 | 3,315 |
| End of Phase 4b | `dd6088f` | 244,510 | 328,329 | 34,729 | 114,580 | 19 | 3,316 |
| End of Phase 5 | `e80f51a` | 245,629 | 326,167 | 34,729 | 112,351 | 19 | 3,323 |
| End of Phase 5b | `e6f94e8` | 246,279 | 325,443 | 34,729 | 112,318 | 19 | 3,343 |
| End of Phase 6 | `f411267` | 246,142 | 323,378 | 34,725 | 113,329 | 16 | 3,341 |
| End of Phase 6b | `b026370` | 247,889 | 324,028 | 34,692 | 113,324 | 16 | 3,348 |
| End of Phase 7 | `2654cc24` | 261,492 | 335,547 | 34,860 | 115,280 | 16 | 3,524 |
| End of Phase 9 | `6110d2ad` | 261,734 | 336,906 | 34,860 | 115,374 | 16 | 3,542 |
| v0.2.0 | `361b5dff` | 261,828 | 337,050 | 34,860 | 115,548 | 16 | 3,548 |
| v0.3.0 | `27508d42` | 262,095 | 337,482 | 34,860 | 115,637 | 16 | 3,553 |
| Gateway entries with service rights (ADR-0037) | the ADR-0037 commit | 262,134 | 337,706 | 34,860 | 115,742 | 16 | 3,556 |
| Node write in each namespace (ADR-0024, finding J5) | the J5 commit | 262,139 | 337,757 | 34,860 | 115,759 | 16 | 3,556 |
| Envoy drain strategy (ADR-0038, finding J4) | the ADR-0038 commit | 262,161 | 337,782 | 34,860 | 115,833 | 16 | 3,557 |
| Consul names for three response headers (ADR-0039, finding J10) | the ADR-0039 commit | 262,167 | 337,805 | 34,860 | 115,930 | 16 | 3,559 |
| Status 400 for a missing namespace (ADR-0024, finding J8) | the J8 commit | 262,172 | 337,844 | 34,860 | 115,947 | 16 | 3,559 |
| Auth method filter and partition (ADR-0024, ADR-0025, finding J16) | the J16 commit | 262,211 | 338,029 | 34,860 | 116,010 | 16 | 3,561 |

"Other text" includes the web UI source (`ui/`) and the website (`website/`).

Phase 2 removed the web UI (`ui/`, 28 MB), the v2 resource API and the compatibility code. From the start, handwritten Go went down by 15,338 lines (6.0 %) and tracked files by 7,031 (68.6 %).

Phase 2b added 1,036 lines of handwritten Go and 1,496 lines of tests for the 20 CVE fixes. The fixes add checks, limits and settings, so the count goes up. Phase 6 makes the functions shorter.

Phase 2c added 997 lines of handwritten Go and 2,782 lines of tests for the bug fixes of the [bug register](/bugs/bug-register--01a260d90487.md). Each fix has a regression test, and some rows have a guard test for a bug that 1.16.3 does not have.

Phase 3 renamed the project to OpenMiso and moved `envoyextensions`, `troubleshoot` and `proto-public` into the root module. Handwritten Go went up by only 28 lines. The fixes of the test agent and of the RPC metric added lines. Phase 3 removed the duplicate metrics, and that took lines away. The `dist` task is a shell script, so it is in "other text".

Phase 4 added 1,164 lines of handwritten Go. The largest parts are:

- the Hydra test helpers in `oidcauthtest` (299 lines)
- the RPC codec of ADR-0022 in `internal/msgpackrpc` (191 lines)
- the Envoy 1.37 to 1.40 support in `agent/xds` and `troubleshoot` (320 lines)
- the `log/syslog` writer (83 lines)
- the reverse-name parser that replaces coredns (75 lines)

Generated Go went down by 5,235 lines, because the new protobuf generator makes shorter files. Other text went down by 2,076 lines, because the `go.sum` files lost the old modules.

Phase 5b added 650 lines of handwritten Go and removed 724 lines of tests. The new code is:

- the conflict check of auto-config in `agent/config/conflict.go` (154 lines)
- the `@tag` injector in `internal/cueconfig/tags.go` (118 lines)
- the unified source, the partial check and the secret files of the builder

Phase 5b removed most of `flags.go` and `flagset.go` (208 lines) and the `miso validate` command (85 lines). The tests lost the 43 flag cases. The tracked files went up by 20, because the full configuration test reads its secrets from files in `agent/config/testdata/secrets`.

Phase 4b added 155 lines of handwritten Go. The GCP login request of the vault CA provider and the safe `Stop` of the SDK test server add lines. Phase 4b removed the AliCloud auth method, and that took lines away. `go.sum` lost 557 lines, because the Vault modules, AWS SDK v1 and the AliCloud SDK are gone.

Phase 5 added 1,119 lines of handwritten Go. The converter `tools/hcl2cue` has 1,148 lines, and the gates run it only in its tests. `internal/cueconfig` (123 lines) and the CUE rules parser of `acl` (148 lines) are new. `lib/decode` lost 87 lines with the HCL hook. Without the converter, handwritten Go went down by 29 lines. Go tests went down by 2,162 lines. Each case of `runtime_test.go` has one CUE form, not an HCL form and a JSON form. Other text went down by 2,229 lines.

Phase 6 cleaned `acl`, `agent/consul/state`, `agent/consul/fsm`, `tlsutil`, `agent/connect/ca`, `agent/xds`, `agent/proxycfg`, `agent/dns`, `api` and `command`. Handwritten Go went down by 137 lines and the tests by 2,065 lines. The new helpers and the split functions add lines, and the removed copies and the dead code take more lines away. Other text went up by 1,011 lines: the wiki and `CHANGELOG.md` grew. The three binary files that went away are the hcdiag archives of the bug register.

Phase 6b moved the code from go-hclog to `log/slog`. Handwritten Go went up by 1,747 lines and the tests by 650 lines. The largest parts are the slog handler, the hclog adapter and the bridges of `logging`. The handler of `log-drop` and the test handler of `sdk/testutil` add lines too. The lint ratchet also counted each long function that a batch touched, so about 20 long functions became helper functions with doc comments. Only `logging` imports go-hclog.

Phase 7 added the clean-room features. Handwritten Go went up by 13,603 lines and the tests by 11,519 lines. The largest parts are the namespaces and the admin partitions. They have the authorizers of `acl`, the delete routines, the replication and the gossip pool of each partition. These features are smaller:

- the audit log
- the read replicas
- the snapshot agent
- the OIDC auth method
- the CUE admission policies
- the metrics for the leaf certificates
- the file system certificates
- the templated ACL policies

The 176 new tracked files are mostly new Go files, because each feature keeps its code apart from the files of HashiCorp.

Phase 0 added the gate tools (`tools/ratchet`, `tools/missing`, `lib/assert`: +763 lines of handwritten Go). It removed the old `docs/`, `.changelog/` and the HashiCorp workflows (1,019 files).

## semscope findings (nasa-p10 and the `.semscope` overlay)

Run on commit `1123b47`, with Go 1.27.5.

| Rule | Severity | Start | End of Phase 6 (`f411267`) | End of Phase 6b (`b026370`) | End of Phase 7 (`2654cc24`) |
|---|---|---|---|---|---|
| 01 no goto or recursion | error | 111 | 64 | 62 | 62 |
| 02 bounded loops | error | 183 | 136 | 120 | 116 |
| 03 no dynamic allocation | warning | 3,095 | 2,819 | 2,855 | 3,007 |
| 04 short functions | error | 541 | 269 | 254 | 254 |
| 05 assertion density | error | 2 assertions in 12,975 functions | 1 finding | 1 finding | 1 finding |
| 06 smallest scope | error | 1,029 | 542 | 540 | 535 |
| 07 checked returns | error | 140 | 83 | 82 | 80 |
| 09 pointer indirection | error | 595 | 390 | 375 | 374 |
| 10 zero warnings | error | 26 | 34 | 33 | 32 |

In Phase 6b, the split functions and the allow comments with a reason took away findings of rules 02, 04 and 09. Rule 03 went up by 36, because the new handlers make slices and strings. The findings at the end of Phase 6 are in the packages that Phase 6 did not clean. The gates scan the clean paths with no error. Rule 10 finds 23 `unsafe` imports, most of them in the generated protobuf code. It also finds 11 `nolint` directives with no reason, outside the clean paths.

In Phase 7, no error rule went up. Rule 03 is a warning and went up by 152, because the new code makes slices and maps. Three functions grew to more than 60 lines, and the ratchet did not find them. It examines only changed lines, and the finding is on the first line of the function. So compare the count of rule 04 at the end of each phase.

## govulncheck (reachable vulnerabilities)

| Phase | Main module | `api` | `sdk` | `envoyextensions` | `troubleshoot` | `proto-public` |
|---|---|---|---|---|---|---|
| Start, Go 1.27.5 | 33 (8 modules) | 0 | 0 | 0 | 6 | 7 |
| Phase 4, after the raft and gossip upgrade (`5e0fef5`) | 10 (2 modules) | 0 | 0 | — | — | — |
| Phase 4, after the gRPC upgrade | 0 | 0 | 0 | — | — | — |
| End of Phase 4 (`9d6d693`) | 0 | 0 | 0 | — | — | — |
| End of Phase 4b (`dd6088f`) | 0 | 0 | 0 | — | — | — |
| End of Phase 5 (`e80f51a`) | 0 | 0 | 0 | — | — | — |
| End of Phase 5b (`e6f94e8`) | 0 | 0 | 0 | — | — | — |
| End of Phase 6 (`f411267`) | 0 | 0 | 0 | — | — | — |
| End of Phase 6b (`b026370`) | 0 | 0 | 0 | — | — | — |
| End of Phase 7 (`2654cc24`) | 0 | 0 | 0 | — | — | — |

The 8 modules of the main module are `coredns/coredns` (14), `golang.org/x/net` (9), `google.golang.org/grpc` (4), `go.opentelemetry.io/otel/sdk` (2), `go-retryablehttp`, `golang.org/x/crypto`, `golang.org/x/text` and `google.golang.org/protobuf` (1 each).

Phase 3 moves `envoyextensions`, `troubleshoot` and `proto-public` into the main module, so their columns have no value after Phase 3. At `5e0fef5` the 10 findings are in `golang.org/x/net` (6) and `google.golang.org/grpc` (4). x/net 0.65.0 and grpc 1.86.0 fix them. `VULN_STRICT=1 zmake vuln` passes from the gRPC upgrade on.

## whac (secret findings in the work tree)

| Phase | Findings | Error level | Warning level |
|---|---|---|---|
| Start | 1,355 | 39 | 1,316 |
| End of Phase 4 | 1,139 | 25 | 1,114 |
| End of Phase 4b | 1,131 | 25 | 1,106 |
| End of Phase 5 | 1,100 | 19 | 1,081 |
| End of Phase 5b | 1,092 | 19 | 1,073 |
| End of Phase 6 | 1,028 | 19 | 1,009 |
| End of Phase 6b | 1,028 | 19 | 1,009 |
| End of Phase 7 | 1,027 | 19 | 1,008 |

Most findings are test keys, test tokens and example values in the docs and the website.

