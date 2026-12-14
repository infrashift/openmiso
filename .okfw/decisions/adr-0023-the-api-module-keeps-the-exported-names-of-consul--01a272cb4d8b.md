---
x-okfw-id: "01a272cb-4d8b-7b15-aa49-4612bb4c0381"
title: "ADR-0023: The api module keeps the exported names of Consul"
type: "ADR"
tags:
  - "adr"
  - "api"
x-okfw-created: "2026-12-13T22:24:16-06:00"
x-okfw-timestamp: "2026-12-13T22:24:16-06:00"
description: "A user of the Consul client changes only the import path."
---

# ADR-0023: The api module keeps the exported names of Consul

**Status:** Accepted
**Date:** 2026-12-13

## Context

- Phase 6 step 6 cleans the `api` module, the Go client of the HTTP API. revive and staticcheck find exported names that do not obey the Go style, for example `HttpBasicAuth`, `Config.HttpClient`, `Config.HttpAuth` and `NewHttpClient`. They also find error texts that start with a capital letter, such as the text of `ErrLockHeld`.
- semscope finds exported sentinel errors (rule 6) and exported function types of `api/watch` (rule 9).
- Code that uses the Consul client can move to OpenMiso with a change of the import path only, if the names stay. OpenRonin uses the Consul client today.
- A rename gives no new function. Each user of the client must change the code.

## Decision

- The `api` module keeps each exported name, each exported type and the text of each exported error of Consul 1.16.3.
- An exported name that a linter rejects gets a narrow `//nolint` comment or a semscope `allow` comment. The reason is "the public API keeps the Consul name" or a reason that says the same.
- The cleanup changes unexported names, function bodies, comments and tests as in the other packages.
- An error that a function makes with `fmt.Errorf` uses `%w`. Then `errors.Is` finds the wrapped error. The text of the error stays the same.
- STE does not permit some public names as words, for example `Acquire`. The doc comment of such a name puts the name in backticks. revive then needs a `//nolint:revive` directive as the last line of the doc comment. A directive at the end of a doc comment line does not work.

## Consequences

- Code that uses the Consul client works with the OpenMiso client after a change of the import path.
- The `api` module has more `nolint` and `allow` comments than the other packages.
- A later ADR can rename the exported names in a major release. The rename then needs a changelog entry under `Changed`.

## The logger API (2026-12-14)

[ADR-0021](/decisions/adr-0021-log-slog-replaces-go-hclog--01a26310cdf8.md) also gives a rule for the `api` module: the module takes a `*slog.Logger`. The two ADRs do not agree about the logger API. The project owner decided that ADR-0021 applies to the logger API. The other exported names stay as this ADR says.

- `DefaultConfigWithLogger` and `watch.Plan.Logger` take a `*slog.Logger`.
- `watch.Plan.RunWithClientAndLogger` takes a `*slog.Logger`. It replaces `RunWithClientAndHclog` and the old `RunWithClientAndLogger`, which took a `*log.Logger`.
- Code that gives an hclog logger or a `*log.Logger` to the client must change. `CHANGELOG.md` has the change under `Changed`.
