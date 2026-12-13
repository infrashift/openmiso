---
x-okfw-id: "01a260d9-0439-775b-90db-46df69a9f9c1"
title: "ADR-0006: Assertions only for program invariants"
type: "ADR"
tags:
  - "adr"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "lib/assert checks conditions that the program controls; input errors return an error."
---

# ADR-0006: Assertions only for program invariants

**Status:** Accepted
**Date:** 2026-12-10


## Context

NASA Power of 10 rule 5 asks for two assertions in each function, on average. Go has no assert statement. A `panic` in a request path can stop a server.

## Decision

- `lib/assert.That(cond, msg)` panics with the message `openmiso: assertion failed: <msg>` when `cond` is false.
- Use it only for a condition that the program controls. Examples are a value that the program sets, a loop limit, a constant and a result of a function of the program.
- Return an error for data from users, files, the network, other tools or the Raft log.
- Do not write an assertion that is always true only to increase the count.
- golangci-lint (`forbidigo`) does not allow `panic` outside `lib/assert`.
- Rule 05 of the NASA Power of 10 rule map asks for 2 assertions in each function on average. It applies only to new code. The user chose this on 2026-12-12, at the start of Phase 6.
  - An inherited clean path is a path that Consul 1.16.3 has at the fork commit `1123b47`. Its full scan omits rule 05. `scripts/lint-code.sh` finds the inherited paths with `git cat-file`.
  - A clean path that is new after the fork gets all the rules, rule 05 included.
  - The reason: most functions of the inherited packages are short methods, for example the methods of `acl.Authorizer`. Two assertions in each of them are assertions that are always true. This decision does not allow them.
  - Phase 6 still adds an assertion to an inherited function when the function has a real invariant.

## Consequences

- semscope counts the `assert.That` calls for rule 5.
- The `tools` module has its own copy in `tools/internal/assert`.
