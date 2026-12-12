---
x-okfw-id: "01a260d9-0470-7960-bde6-6cb86cd3e4ed"
title: "HCL inventory"
type: "Architecture"
tags:
  - "hcl"
  - "cue"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "Where Consul 1.16.3 parses HCL, and what phase 5 changes."
---

# HCL inventory

Measured on commit `1123b47`.

## Modules

- `github.com/hashicorp/hcl` v1.0.0 is the only direct HCL import (`go.mod`). After Phase 5 step 5, the main module does not import it. It is an indirect module of `github.com/openbao/openbao/api/v2`, and the `tools` module imports it for `tools/hcl2cue`.
- `github.com/hashicorp/hcl/v2` was an indirect import. It came from `hashicorp/hcdiag`, which `command/debug/debug.go` imported. Phase 2 removed the `-since` flag of `consul debug` and the `hcdiag` module, so `hcl/v2` is gone.
- Nothing writes HCL.

## Parse sites

| Use | File | Note |
|---|---|---|
| Agent configuration | `agent/config/config.go` (`FileSource.Parse`) | `hcl.Decode` into a map, then `mapstructure`. Phase 5 step 4 changed this site to CUE |
| ACL policy rules | `acl/policy_ce.go` (`parse`) | Decodes into the structs of `acl/policy.go` with `hcl:` tags. The rules are stored as HCL text in Raft. Phase 5 step 2 changed this site to CUE |
| Config entries | `command/helpers/decode_shim.go` | CLI only. The HTTP API accepts JSON. Phase 5 step 3 changed this site to CUE |

## Other HCL text

- `agent/config/default.go` holds the defaults and the dev configuration as HCL text. Phase 5 step 4 changed them to CUE.
- `agent/consul/acl.go` makes an HCL rule with `fmt.Sprintf`. Phase 5 step 2 changed it to CUE.
- `agent/testagent.go` and 407 test call sites give HCL text to a test agent. Phase 5 step 4 changed them to CUE.
- `agent/config/runtime_test.go` (7,651 lines) has an HCL form and a JSON form for about 190 cases. Phase 5 step 4 left one CUE form for each case.
- The Envoy integration cases have 208 `.hcl` files. Phase 5 step 4 changed the 206 agent files to `.cue`. The 2 Packer files in `test/load/packer` are HCL2 for Packer, not agent configuration, and they stay.
- `test/integration/consul-container` gives `-hcl` to the agent in `test/ratelimit/ratelimit_test.go`. The gates do not run this suite (ADR-0005). Phase 5b changes how the agent gets its configuration, and it must change this test.
- 82 `hcl:` struct tags in 18 files outside `acl/` have no use. Phase 2 removed 30, and Phase 5 step 5 removed the last 52.
- `lib/decode/decode.go` has hooks for HCL blocks and for key aliases. Phase 5 step 5 removed the hook for HCL blocks. The hook for key aliases stays.

Related: [ADR-0007](/decisions/adr-0007-cue-replaces-hcl--01a260d9043e.md).
