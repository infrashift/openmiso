---
x-okfw-id: "01a28602-23f0-7365-a459-815eef7e0ba3"
title: "ADR-0033: Remove the dormant autopilot settings"
type: "ADR"
tags:
  - "adr"
  - "autopilot"
  - "security"
  - "phase-8"
x-okfw-created: "2026-12-17T15:56:56-06:00"
x-okfw-timestamp: "2026-12-17T15:56:56-06:00"
description: "Remove the redundancy zone and automated upgrade settings of autopilot; keep the core part."
---

# ADR-0033: Remove the dormant autopilot settings

**Status:** Accepted
**Date:** 2026-12-17

## Context

- Autopilot of OpenMiso has two parts. The core part promotes a stable new server, removes a dead server and gives the health of each server. The read replicas of [ADR-0027](/decisions/adr-0027-read-replicas--01a27c5ee2c4.md) use the core part.
- Consul Enterprise adds redundancy zones and automated upgrades. Consul 1.16.3 keeps their settings in the CE code, but no CE code uses them.
- These settings are `autopilot.redundancy_zone_tag`, `autopilot.upgrade_version_tag` and `autopilot.disable_upgrade_migration`. The agent accepts them and writes a warning. The API, the state store and `miso operator autopilot set-config` accept them and keep them, but they do nothing.
- The autopilot state also has fields for these features: `RedundancyZones`, `Upgrade`, and `RedundancyZone` and `UpgradeVersion` of each server. They are always empty.
- An operator can think that a setting has an effect when it does not. Each unused field is also more surface in the API, the state store and the tests.
- The roadmap kept the automated upgrades on hold (Phase 7, item 4). On 2026-12-17 the project owner decided to remove the settings.

## Decision

- **Keep the core part of autopilot.** `cleanup_dead_servers`, `last_contact_threshold`, `max_trailing_logs`, `min_quorum`, `server_stabilization_time`, the read replicas and the promoter of ADR-0027 do not change.
- **Remove the three settings** from the agent configuration, the runtime configuration and `structs.AutopilotConfig`.
- **Remove the fields from the API**: `RedundancyZoneTag`, `UpgradeVersionTag` and `DisableUpgradeMigration` of `api.AutopilotConfiguration`. Also remove `RedundancyZones`, `Upgrade`, the zone and upgrade types, and the two fields of `api.AutopilotServer`.
- **Remove the flags** `-redundancy-zone-tag`, `-upgrade-version-tag` and `-disable-upgrade-migration` of `miso operator autopilot set-config`. `get-config` and `state` do not show the removed fields.
- **An old configuration fails.** The agent refuses a configuration file with a removed key, and the error gives the key. Today the agent only writes a warning.
- **An old request fails.** The endpoint `PUT /v1/operator/autopilot/configuration` refuses a body with an unknown field, and the error gives the field. `decodeBody` already refuses unknown fields, so a test shows this, and the endpoint code does not change.
- **Old data stays readable.** A raft entry or a snapshot can hold the removed fields. The decoder ignores them, and a test shows this.
- Close Phase 7, item 4 of the roadmap: OpenMiso does not do redundancy zones or automated upgrades.

## Consequences

- An operator with a removed setting gets a clear error at the start, and then deletes the setting. The `CHANGELOG.md` has a `Removed` line for each setting and flag.
- A Go program that uses a removed field of the `api` module does not compile. So old programs that use the `api` module can stop at the build. OpenMiso is before v1, so the version rules permit it.
- An operator who needs a server in each zone puts the servers into the zones at the install. Autopilot does not do it.
- OpenRonin removes its own settings of the same type in its own ADR. The two changes do not depend on each other.

## Plan

1. Agent configuration: `config.go`, `builder.go`, `builder_ce.go`, `runtime.go`, `agent.go`, `full-config.cue` and the tests. A test shows that each removed key gives an error.
2. State and endpoint: `structs.AutopilotConfig` and `operator_endpoint.go`. A test shows that the configuration endpoint refuses a removed field. A test restores a snapshot and applies a raft entry that hold the removed fields.
3. API and command: `api/operator_autopilot.go`, the `set`, `get` and `state` commands, and their tests.
4. The `CHANGELOG.md` lines, the roadmap, the metrics (`zmake loc`) and the results of this ADR. Run `zmake verify` and the `agent`, `consul` and `command` test groups.

## Verification

- `grep` finds no `RedundancyZone`, `UpgradeVersion` or `UpgradeMigration` in the Go code, except in the decoder test of old data.
- An agent with `autopilot: upgrade_version_tag: "x"` does not start, and the error gives the key.
- `miso operator autopilot set-config -upgrade-version-tag x` fails with an unknown flag.
- A `PUT` of the configuration with `"UpgradeVersionTag": "x"` gets the status 400.
- `TestAutopilot_*` and the read replica tests pass.

## Results

- Done on 2026-12-17 in Phase 8. The three settings, their flags, the API fields and the zone and upgrade types of the autopilot state are gone.
- `TestLoad_RemovedAutopilotKeys` shows that each removed key gives `invalid config key`.
- `TestOperator_AutopilotSetConfigurationRemovedFields` shows that the endpoint refuses each removed field with the status 400.
- `TestFSM_AutopilotEntryWithRemovedFields` and `TestFSM_AutopilotSnapshotWithRemovedFields` show that an old raft entry and an old snapshot record still load.
- The `enterprise` case of the `state` command test is now the `read-replica` case. It has no zones and no upgrade.
- The load test scripts in `test/load` still write the removed settings. These scripts start a Consul binary with a JSON configuration, so they do not work with OpenMiso before this change.
