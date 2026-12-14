---
x-okfw-id: "01a26310-cdf8-738e-ae3c-2f103fd7968b"
title: "ADR-0021: log/slog replaces go-hclog"
type: "ADR"
tags:
  - "adr"
  - "logging"
  - "dependencies"
x-okfw-created: "2026-12-10T21:06:15-06:00"
x-okfw-timestamp: "2026-12-10T21:06:15-06:00"
description: "The standard log/slog and log/syslog packages replace go-hclog and go-syslog, one package at a time in Phase 6b."
---

# ADR-0021: log/slog replaces go-hclog

**Status:** Accepted
**Date:** 2026-12-10

## Context

Consul 1.16.3 logs with two HashiCorp modules:

- `github.com/hashicorp/go-hclog` is a structured logger. It came before `log/slog`, which Go 1.21 added. At the start of Phase 3, 151 files that are not tests and 71 test files import it. The code has 651 references to the package and about 1,100 calls of a log method.
- `github.com/hashicorp/go-syslog` sends the log to syslog. Only `logging/logger.go` and `logging/syslog.go` use it. It exists because the standard `log/syslog` package does not build on all platforms.

The agent uses these hclog features:

- Named loggers (`Named`, 139 calls), which give names such as `agent.server.raft`.
- A level that changes at run time (`SetLevel`). A reload uses it.
- `InterceptLogger` with sinks. The `/v1/agent/monitor` endpoint and the `monitor` command use it to send the log to a client.
- `StandardLogger`, which makes a `*log.Logger` for serf, memberlist, yamux and go-discover.

Three direct dependencies take an `hclog.Logger` in their API: `raft`, `raft-autopilot` and `raft-wal`.

The `api` module shows hclog in its API: `DefaultConfigWithLogger` and `watch.Plan.RunWithClientAndHclog`.

The root module states `go 1.20` until Phase 4. `log/slog` needs Go 1.21 or later.

OpenMiso builds only for Linux ([ADR-0003](/decisions/adr-0003-linux-only--01a260d90429.md)), so the standard `log/syslog` package works.

## Decision

- `log/slog` of the standard library replaces go-hclog. The standard `log/syslog` package replaces go-syslog.
- Phase 4 replaces go-syslog, because the change is small and needs no new language version.
- Phase 6b moves the code to `log/slog`, after Phase 4 sets `go 1.27`. Phase 6b changes one package at a time, in the package order of Phase 6. When Phase 6 and Phase 6b both change a package, do the two changes together.
- The `logging` package gets one slog handler for the agent. The handler:
  - writes the text format and the JSON format (`log_json`)
  - keeps the level in a `slog.LevelVar`, so that a reload can change it
  - sends each record to the monitor sinks, each with its own level. This replaces `InterceptLogger`.
  - keeps the logger name, as the `Named` loggers did
- Adapters connect the edges:
  - An `hclog.Logger` that writes to a slog handler, for `raft`, `raft-autopilot` and `raft-wal`. Only the adapter package imports go-hclog.
  - `slog.NewLogLogger` gives the `*log.Logger` for serf, memberlist, yamux and go-discover.
- The `api` module takes a `*slog.Logger`. `RunWithClientAndHclog` becomes `RunWithClientAndLogger`. Before v1.0.0 a minor release can break the API ([ADR-0012](/decisions/adr-0012-first-release-is-v0-1-0--01a260d90459.md)).
- Phase 6b ends when these are true:
  - No package other than the adapter imports go-hclog.
  - `go mod why -m github.com/hashicorp/go-syslog` finds no path.
  - Tests check the monitor stream at each level, and a reload that changes the level.

## Consequences

- Phase 6b changes about 150 files and about 1,100 log calls. The ratchet checks each changed line, and each changed comment must obey ASD-STE100.
- go-hclog stays an indirect dependency while `raft` and the other modules need it.
- The format of a log line can change. `CHANGELOG.md` must say so.
- Tests that read the hclog line format must change.
- Each change to the `api` module that a user can see gets a line in `CHANGELOG.md`.

## Phase 4 result

- `logging/syslog.go` uses `log/syslog`. go-syslog is not in `go.mod`.
- A wrong `syslog_facility` name stops the agent start at once. Before, the agent tried 12 times, 5 seconds apart, and then stopped.
- A log line that ends after the level, for example `[ERROR]`, does not stop the writer. Before, the writer read past the end of the line.

## Phase 6b result

- Only the package `logging` imports go-hclog. Its `HclogAdapter` gives `raft`, `raft-autopilot`, `raft-wal` and `consul-awsauth` an hclog logger that writes to the slog handler. `logging.ToHclog` makes one for a `*slog.Logger`.
- `logging.NewStdLogger` gives the `*log.Logger` for serf, memberlist, yamux, go-discover and the connection pool. It reads the level from the prefix of each line, as the standard loggers of hclog did.
- `go mod why -m github.com/hashicorp/go-syslog` finds no path. The `sdk` and `api` modules do not require go-hclog.
- `TestMonitor_EachLevel` checks the monitor stream at each level. `TestAgent_ReloadConfigLogLevel` checks a reload that changes the level.
- `log-drop` is a `slog.Handler`. The monitor is a sink of `logging.Handler`, so no package needs `hclog.InterceptLogger`.
- `sdk/testutil` has a test handler of its own, because the sdk module cannot import `logging`. It writes the text format of go-hclog.
- The `go vet` check of the slog calls found log lines with wrong keys, for example a `%w` verb or a stray string. The bug register has each of them.
