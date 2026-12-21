---
x-okfw-id: "01a29988-bf70-75e4-932f-81142aedacf4"
title: "ADR-0035: CUE decodes directly into the agent configuration"
type: "ADR"
tags:
  - "adr"
  - "cue"
  - "config"
x-okfw-created: "2026-12-21T10:56:45-06:00"
x-okfw-timestamp: "2026-12-21T10:56:45-06:00"
description: "CUE fills the agent Config struct directly, with strict key names and no map or mapstructure step."
---

# ADR-0035: CUE decodes directly into the agent configuration

**Status:** Accepted
**Date:** 2026-12-21

## Context

- [ADR-0007](/decisions/adr-0007-cue-replaces-hcl--01a260d9043e.md) made CUE the only configuration language. But the agent did not decode CUE directly. It made a Go map from the CUE value, and then `mapstructure` made a `Config` from the map.
- The map step came from the HCL decoder. It accepted a key in any case (`Name` for `name`). It also accepted the aliases `serviceid`, `scriptargs`, `dockercontainerid`, `tlsskipverify`, `deregistercriticalserviceafter` and `non_voting_server`.
- `mapstructure` also changed the number `1.5` to `1` for an integer key, with no message.
- The agent decoded each user file two times. The first time, it decoded the file alone, so that an error had a file name. The second time, it decoded the unified files.
- OpenRonin decodes CUE to JSON and then to a Go struct, and no layer changes the names (OpenRonin ADR-0009 and ADR-0021). The user wants the two forks to work in the same way.

## Decision

- **CUE decodes the unified value directly into `config.Config`.** `cueconfig.Decode` uses the `Value.Decode` method of CUE. There is no map and no JSON text between them. This is one step less than in OpenRonin.
- **The `json` tag of a field is its key.** The `mapstructure` tags and the `alias` tags of `agent/config` are gone. The keys keep their names, for example `data_dir`.
- **The keys are strict.** The CUE decoder ignores an unknown key and the case of a key. So `cueconfig` first compares each key with the fields of the struct. An error gives the file, the line and the key. When only the case or the underscores differ, the error also gives the correct key. For a secret, it gives the `_file` key. The struct gives these names, so the builder has no list of the secret keys.
- **A `null` value for a key is an error**, as in OpenRonin. Remove the key to use the default. A free-form map can contain `null`.
- **The agent unifies the user files one time.** CUE gives the position of each value, so the agent does not decode each file alone.
- **`acl_enforce_version_8`, `audit.sink[].name` and `non_voting_server` are unknown keys.** Before, the first two gave a warning and had no effect.
- `RuntimeConfig` and the builder stay. The builder calculates the addresses, the ports and the TLS settings, and it validates them.

### What does not change

- **`merge.go` stays.** ADR-0008 said that Phase 5b removes it. It is necessary for the layers that are not user files: the defaults, the auto-config values and the values that a user cannot set. The auto-config values and the version values are Go structs and not CUE. No user file goes through the merge to override another user file. This ADR corrects ADR-0008.
- The config entries, the namespace and partition files and the snapshot agent keep `cueconfig.DecodeMap` or `cueconfig.UnifyMap`. The config entries accept two forms of each name (`Kind` and `kind`), and the HTTP API uses the same decoder. A strict decoder for them is a separate decision.
- The ACL policy rules already decode from CUE with no map ([ADR-0007](/decisions/adr-0007-cue-replaces-hcl--01a260d9043e.md)).

## Alternatives

- **Decode through JSON, as OpenRonin does.** Then each whole number in a free-form map becomes a `float64`. The direct decoder gives an `int64`, and the code that reads these maps already accepts it.
- **Remove `RuntimeConfig`.** Most of the builder calculates and validates values. That code is necessary with each decoder.

## Consequences

- An agent file with a key in the wrong case, an alias or a `null` value does not load. The operator must correct the key that the error names. This also applies to the files of `miso services register` and `miso services deregister`.
- A Go program that writes an agent file as JSON must not write a nil list or a nil pointer. JSON shows it as `null`. The `segments` field of `sdk/testutil` did this, so each test that starts an agent with the SDK failed. The field now has the `omitempty` option, and `TestParse_TestServerConfig` checks the file of the SDK. OpenRonin and OpenMiso Template use this SDK. An SDK from before this change does not start this agent.
- A number such as `1.5` for an integer key is an error.
- A warning for a key comes one time, and not one time for each file.
- The Go interface `config.Source` changes: `Parse` returns a `Config` and an error. The `config.Metadata` type is gone.
- This change is for the consistency of the two forks and for better errors. It is not for speed: the agent reads its configuration only at start and at a reload.

## Results

- `BenchmarkParseFull`: a parse of `full-config.cue` takes about 4.3 ms and not 8.6 ms, with 27,989 allocations and not 54,453. These are the best of three runs on a computer with other work.
- A load of a small configuration takes about the same time, because most of the work is the CUE text of the defaults. It has 11,481 allocations and not 18,726.
- The change adds about 95 lines of handwritten Go. The map step and the second decode of each file are gone. But the key check is longer than the code that it replaces.
- Each agent file of the Envoy cases loads with the strict keys.
- The tests: `TestDecode` and `TestDecode_Errors` in `internal/cueconfig`, and `TestLoad_FullConfig` and `TestLoad_IntegrationWithFlags` in `agent/config`.
- The work also found a bug: a `-tag` value for a field that another field refers to gave the error `reference not found`. OpenRonin already corrected its copy of the code. `TestUnify_TagReference` covers it ([bug register](/bugs/bug-register--01a260d90487.md)).

### Test on the openhashistack lab, 2026-12-21

A test on three virtual machines (Rocky Linux 10) used one server and two clients. The machines are in the lab `openhashistack` of the `libvirt-qemu-kvm` project. The configuration came from the `miso.cue.j2` template of the `infrashift.openhashistack` Ansible collection. The cluster started with v0.1.1. Then the build of commit `561da16884` replaced it with the same files and the same data.

- The two versions accept the configuration of the collection with no change.
- The full configuration of each agent (`DebugConfig` of `/v1/agent/self`) changes only in the build date, the revision and the version metadata.
- The KV data, the namespace, the config entries, the intentions, the ACL tokens, the CA root and the DNS answers stay.
- A reload with a bad key gives an error with the position. The agent continues with the configuration that it had.
- v0.1.1 starts with the keys `Log_File`, `segments: null` and `non_voting_server`. The new build refuses the three keys in one error.
- v0.1.1 stops with a `-tag` value for a field that another field refers to. The new build starts.

The test did not use the OpenBao CA provider in a running agent, because the lab had no OpenBao. It only validated those keys. No data went through the sidecar proxies. The Envoy cases of `test/integration` did not run.
