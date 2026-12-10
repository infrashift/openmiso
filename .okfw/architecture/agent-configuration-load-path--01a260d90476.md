---
x-okfw-id: "01a260d9-0476-72ef-901d-6e17c57db8b1"
title: "Agent configuration load path"
type: "Architecture"
tags:
  - "config"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "How Consul 1.16.3 loads and merges the agent configuration, and what phase 5b removes."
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

## Phase 5b

Phase 5b replaces steps 1 to 4. The agent unifies the CUE sources one time. See [ADR-0008](/decisions/adr-0008-agent-flags-only-for-start-and-diagnosis--01a260d90444.md).
