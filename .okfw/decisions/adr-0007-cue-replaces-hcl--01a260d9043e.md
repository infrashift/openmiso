---
x-okfw-id: "01a260d9-043e-778e-94ca-a2ad70d070e3"
title: "ADR-0007: CUE replaces HCL"
type: "ADR"
tags:
  - "adr"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "CUE replaces HCL for the agent configuration, ACL policy rules, config entries and service definitions."
---

# ADR-0007: CUE replaces HCL

**Status:** Accepted
**Date:** 2026-12-10


## Context

Consul 1.16.3 imports `github.com/hashicorp/hcl` (HCL version 1). It parses HCL in three places. See [HCL inventory](/architecture/hcl-inventory--01a260d90470.md). `hashicorp/hcdiag` also brings in HCL version 2 through `consul debug`. There is no HCL version 3.

HCL has no types and no schema. Consul merges many HCL and JSON sources, and the last source wins. The merge code is large. It is hard for an operator to find where a value comes from.

## Decision

- CUE (`cuelang.org/go`) is the only configuration language. CUE accepts JSON, because JSON is a subset of CUE.
- The CUE field names are the same as the API JSON field names.
- An embedded CUE schema holds the types, the constraints and the defaults.
- The agent configuration, the ACL policy rules, the config entries and the service definitions use CUE.
- The server stores the ACL policy rules as CUE text. It checks each rule against the embedded `#Policy` schema before it stores it.
- The HTTP API for config entries accepts JSON only. The CLI reads CUE files and sends JSON.
- Phase 5 removes `hashicorp/hcl`, the HCL hooks of `lib/decode` and the `hcl:` struct tags. After phase 5, no package of OpenMiso imports an HCL module. The OpenBao client still requires `hashicorp/hcl` v1 for its SSH agent code, so `go mod why` finds that one path ([ADR-0017](/decisions/adr-0017-the-openbao-api-client-replaces-the-vault-api-client--01a26117e0c7.md)).

## Consequences

- Each test that gives HCL to a test agent changes to CUE. A tool in `tools/` converts the 407 test snippets.
- The golden tests of `agent/config` use one format, CUE. Now each case has an HCL form and a JSON form.

## Results

- Phase 5, step 1: `tools/hcl2cue` converts HCL text to CUE. It also changes the HCL string literals of Go files. It is in the `tools` module, so the main module does not import HCL for it.
- Phase 5, step 2: `acl.NewPolicyFromSource` compiles the rules with CUE against the embedded `#Policy` schema (`acl/policy.cue`). The `hcl:` tags of `acl/policy.go` are gone. The converter changed the rules of the tests. The built-in rules are CUE text, and each name from outside the rules goes in with `%q`.
- Phase 5, step 3: `internal/cueconfig.DecodeMap` reads CUE or JSON text into a map. `miso config write` and `miso config delete` use it, and `decode_shim.go` is gone. The converter changed the config entries of the Go tests and the 155 config entries of the Envoy cases. A check decoded each Envoy case entry from its HCL text and from its CUE text and found the same config entry.
- Phase 5, step 4: the agent reads `.cue` and `.json` files. `FileSource.Parse` uses `internal/cueconfig.DecodeMap`. A `.hcl` file is an error, so an old file does not go away without a message. The defaults and the dev configuration in `default.go` are CUE. The `-hcl` and `-config-format` flags are gone, and the file extension gives the format. `TestAgent` takes CUE in its `CUE` field. `runtime_test.go` has one CUE form for each case, and `full-config.cue` replaces `full-config.hcl` and `full-config.json`. The converter changed the text of the test agents and the 206 agent files of the Envoy cases.
- Phase 5, step 5: the main module does not import `github.com/hashicorp/hcl`. `decode.HookWeakDecodeFromSlice` is gone from `lib/decode` and from its 8 users: it changed the list of one map that HCL made for a block. CUE and JSON do not make that list. The 52 `hcl:` struct tags are gone. `agent/testagent_test.go` is gone: it only made a data race in the HCL parser. The `hcl` module stays in `go.sum` as an indirect module, because the OpenBao API client imports it. The `tools` module imports it for the converter.
- In HCL, a block for a list key gave a list of one item. In CUE, a struct is a struct, so a list key needs a list: `services: [{name: "web"}]`. The converter changes a struct for a list key to a list (`-listkeys`).
- The agent no longer decodes its configuration through `DecodeMap`. CUE decodes directly into the Go struct ([ADR-0035](/decisions/adr-0035-cue-decodes-directly-into-the-agent-configuration--01a29988bf70.md)).
- The schema accepts no other keys. Before, the HCL decoder ignored an unknown key, so a misspelled key gave a rule with no effect. Now it is an error.
