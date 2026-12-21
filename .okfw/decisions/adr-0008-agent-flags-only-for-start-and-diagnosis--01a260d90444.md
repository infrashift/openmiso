---
x-okfw-id: "01a260d9-0444-70bd-b583-ea68f1dcd1be"
title: "ADR-0008: Agent flags only for start and diagnosis"
type: "ADR"
tags:
  - "adr"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "Agent flags control only the start of the process. All other settings come from CUE files."
---

# ADR-0008: Agent flags only for start and diagnosis

**Status:** Accepted
**Date:** 2026-12-10


## Context

- The `agent` command of Consul 1.16.3 has about 67 flags (`agent/config/flags.go`). The flags overlap with the configuration file keys.
- `agent/config/builder.go` merges about 12 sources in a fixed order: defaults, the dev source, flags, files, `-hcl` fragments, auto-config, HCP and overrides. See [Agent configuration load path](/architecture/agent-configuration-load-path--01a260d90476.md).
- It is hard for an operator to find if a value comes from `/etc/miso.d/config.cue` or from a flag in a systemd unit file.

## Decision

- The `miso agent` command keeps only these flags:
  - `--config <path>`: a CUE file or a directory. You can give it more than one time.
  - `--validate-only`: print the unified configuration and stop.
  - `--log-level`: the log level.
  - `--dev`: unify the built-in dev configuration.
  - `--version`: print the version and stop.
  - `--tag key=val`: set a CUE `@tag`. A tag that no file declares is an error.
- The log level is a setting of the flag only. The CUE schema has no `log_level` field. So the flag and a file never set the same value. For live diagnosis, use `miso monitor --log-level`.
- All other settings come only from the CUE files. Examples are the bind addresses, the ports, the Raft and join peers, TLS, ACLs and the gossip key.
- The agent unifies the schema, each file, the dev configuration and the tags. A conflict is an error. No source overrides another source.
- `services` and `checks` are maps in the agent configuration. The key is the ID of the service or of the check: `services: web: {port: 80}`. An item without a `name` gets the key as its name. So `services: "s2-v1": {name: "s2"}` gives a second instance of `s2`. An `id` that is not equal to the key is an error. The builder sorts the items by key. So each file can add a service, and the files unify with no special rule. The other list keys (`retry_join`, `retry_join_wan`, `recursors`, `primary_gateways`, `segments`, `serf_lan_allowed_cidrs` and `serf_wan_allowed_cidrs`) stay lists. One file sets each of them, or the files set the same value. The HTTP API does not change. The user chose the maps on 2026-12-12. The key is the ID and not the name, because some test cases run two instances of one service.
- Secrets come only from files: the schema has `*_file` fields. The agent reads no environment variable for its settings.
  - Each of these keys holds the path to a file with the secret:
    - `encrypt_file`
    - `acl.tokens.<name>_file` for each of the 6 tokens
    - `auto_config.intro_token_file`
    - `telemetry.circonus_api_token_file`
    - `token_file` of a service or a check The keys without `_file` are errors, and the error names the `_file` key.
  - The agent reads each file when it loads the configuration, so a reload reads it again. It removes the white space at the two ends. A file that is empty or larger than 64 KiB is an error.
  - The agent does not read `MISO_INTRO_TOKEN`. The agent still gives its own environment to the programs that it starts. It also reads `NOTIFY_SOCKET` (systemd), `SHELL`, `DOCKER_HOST` and the AWS variables. Other programs and the libraries need these values, so they are not settings of the agent.
  - The HTTP API does not change. A client still sends a service token in the request.
- Auto-config gives one more CUE source. A conflict with a local file is an error.
  - The auto-config values stay in the head layer, so they apply when no file sets the key. The builder compares them with the unified user sources. The error names each key with two different values.
  - The servers send their own `tls.internal_rpc.verify_outgoing`. The default of a server is `false`. A client with auto-config must set `verify_outgoing: true`. So the servers of a cluster with auto-config must also set `verify_outgoing: true`. Before ADR-0008, the file of the client won without a message.
  - An auto-config secret and a `_file` key for the same secret are also a conflict.
- A reload (SIGHUP) unifies the same files with the same tags. A reload and a new start give the same result.
- The other commands (for example `miso kv get`) keep the usual order: flag, then `MISO_*` environment variable, then default.

## Consequences

- Phase 5b removes the flag bindings, the source order of the user files in `builder.go` and the `consul validate` command.
- Changed on 2026-12-21: this ADR first said that Phase 5b also removes `merge.go`. The file stays. It merges only the defaults, the auto-config values and the values that a user cannot set ([ADR-0035](/decisions/adr-0035-cue-decodes-directly-into-the-agent-configuration--01a29988bf70.md)).
- Phase 5b comes after phase 5. So no code applies flags on top of CUE.
- Scripts and systemd units that use the removed flags must move the values into a CUE file or into a tag.
