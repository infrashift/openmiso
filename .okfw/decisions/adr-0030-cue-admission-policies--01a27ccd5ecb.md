---
x-okfw-id: "01a27ccd-5ecb-7a5c-af32-f863989e54e6"
title: "ADR-0030: CUE admission policies"
type: "ADR"
tags:
  - "adr"
  - "acl"
  - "cue"
  - "kv"
  - "phase-7"
x-okfw-created: "2026-12-15T21:02:43-06:00"
x-okfw-timestamp: "2026-12-15T21:02:43-06:00"
description: "A key rule can have a constraint in a small part of CUE that each KV write must agree with."
sources:
  - resource: "https://developer.hashicorp.com/consul/docs/secure/acl/sentinel"
    id: "sentinel"
---

# ADR-0030: CUE admission policies

**Status:** Accepted
**Date:** 2026-12-15

## Context

- CUE admission policies are item 7 of Phase 7 in the [Roadmap](/roadmap--01a260d9041a.md). They replace Sentinel, which has no open-source license.
- The public documents tell that Sentinel examines each write to the KV store. A key rule has the policy, and the policy can use the key, the value and the flags [^sentinel].
- The documents do not tell what occurs after an error or a long check.
- The ACL rules are CUE text already ([ADR-0007](/decisions/adr-0007-cue-replaces-hcl--01a260d9043e.md)).

## Measurements

Nothing can stop CUE when it examines a value. These constraints are short, but they use much time on the leader:

| Constraint | Time |
|---|---|
| Three loops on a list of 200 numbers | 40 seconds |
| 14 pairs of alternatives with structs | 2.5 minutes |
| 8 groups of alternatives with bounds | 2 seconds |
| A JSON list of 16 KiB with 32 alternatives for each item, and no item agrees | 58 seconds |

A person with `acl:write` in only one namespace could stop the leader with one of these.

## Decision

- A `key` rule or a `key_prefix` rule with `write` can have the field `admission`. It has the CUE text in `constraint`.
- **A constraint uses a small part of CUE:** the fields `key`, `value` and `flags`, `if` conditions, comparisons, regular expressions, and alternatives of literals. It has no loop, import, function, arithmetic, struct or list.
- **Limits:** 4096 bytes of text, 32 levels, 128 alternatives, and 1000 instructions for all the regular expressions. The largest constraints take less than 1 second for a value of 512 KiB. A usual constraint takes less than 1 millisecond.
- **The server checks the constraint when it stores the ACL policy.** It refuses a name that is not correct, and a constraint that no write can agree with.
- **`enforcement`** is `mandatory` (the default) or `advisory`. An advisory policy permits the write and writes a warning to the log of the leader. Use it to examine a new constraint.
- **The leader does the check** before Raft, for `set`, `cas`, `lock` and `unlock`, also in a transaction. A delete has no value, so there is no check.
- **An error refuses the write.** A value that is not UTF-8 is an error, because CUE changes such a value before it examines it.
- **The response and the log give only the name of the field.** The value can be a secret.
- **Two policies of a token with the same key rule** apply together. The order of the policies has no effect. A more specific key rule replaces a less specific rule, as it does for the access level.

## Example

```cue
key_prefix: "app/": {
	policy: "write"
	admission: constraint: """
		if key =~ "/port$" {value: =~"^[0-9]+$"}
		if key =~ "/env$" {value: "dev" | "test" | "prod"}
		"""
}
```

## Consequences

- A management token has no key rule, so no admission policy applies to it.
- A constraint cannot examine the fields of a JSON value or the time of day. Add this only if there is a need. It must not use the CUE evaluator for the value.
- A server of an older version refuses the field `admission`. Update each server before you use it.
- The `sentinel` package of Consul had no function, so this change deletes it.

## Tests

- `internal/admission`: `TestConstraint_Check`, `TestCompile_Refuses`, `TestConstraint_Time` and `FuzzCompile`.
- `acl`: `TestAdmission_KeyWrite` and `TestAdmission_MergeKeepsRules`.
- `agent/consul`: `TestKVS_Admission` and `TestKVS_Admission_PolicySet`.

[^sentinel]: The Sentinel page of the public documents.
