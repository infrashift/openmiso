---
x-okfw-id: "01a260d9-0476-72ef-901d-6e17c57db8b1"
title: "Agent configuration load path"
type: "Architecture"
tags:
  - "config"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "How Consul 1.16.3 loads and merges the agent configuration, and how OpenMiso loads it after Phase 5b."
---

# Agent configuration load path

Measured on commit `1123b47`.

## Steps

1. `command/agent/agent.go` parses the flags with `config.AddFlags` (`agent/config/flags.go`, about 67 flags).
2. `config.Load` (`agent/config/builder.go`) makes a builder. The builder reads each `-config-file` and each `-config-dir`. It sorts the files of a directory by name.
3. The builder merges the sources in this order. A later source overrides an earlier source:
   1. Head: the defaults (HCL text), the Enterprise defaults and the dev configuration.
   2. Head: the slice flags, and the auto-config or HCP source.
   3. The files.
   4. Tail: the value flags, the `-hcl` fragments and the sources that a user cannot set.
   5. Tail: the version source, the dev values and the overrides.
4. `merge.go` merges two sources: a scalar value overrides, a slice appends, a map merges.
5. `build()` converts the merged `Config` into `RuntimeConfig`. `validate()` checks it.
6. On SIGHUP, `agent.ReloadConfig` runs the same loader again through auto-config.

## Environment variables

The agent reads `CONSUL_HCP_ENABLED` and `CONSUL_INTRO_TOKEN`. The HTTP client variables (`CONSUL_HTTP_*`) are for the other commands.

## After Phase 5b

Phase 5b replaced steps 1 to 4 ([ADR-0008](/decisions/adr-0008-agent-flags-only-for-start-and-diagnosis--01a260d90444.md)):

1. `miso agent` has the flags `-config`, `-dev`, `-tag`, `-log-level`, `-validate-only` and `-version`. No flag sets a value of a file.
2. The builder reads each `-config` path (a file or a directory). It sorts the files of a directory by name.
3. The builder makes three layers. A later layer overrides an earlier layer:
   1. Head: the defaults, the Enterprise defaults, the auto-config source and `LoadOpts.Defaults` (test agents only).
   2. The user sources: the files, the `LoadOpts.CUE` fragments and the dev configuration. `internal/cueconfig` applies the `-tag` values and unifies the sources. A conflict is an error with the two positions. The dev values are CUE defaults.
   3. Tail: the values that a user cannot set, the version source and the overrides.
4. `services` and `checks` are maps with the ID as the key. The builder sorts them by key.
5. The log level comes only from `-log-level`. It is INFO, or DEBUG with `-dev`.
6. CUE decodes each layer directly into `config.Config`. An unknown key or a `null` value is an error ([ADR-0035](/decisions/adr-0035-cue-decodes-directly-into-the-agent-configuration--01a29988bf70.md)).
7. `merge.go` merges the three layers. It does not merge the user files.
