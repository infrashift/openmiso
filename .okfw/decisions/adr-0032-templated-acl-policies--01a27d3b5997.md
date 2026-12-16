---
x-okfw-id: "01a27d3b-5997-73dd-b439-7350b7b4a914"
title: "ADR-0032: Templated ACL policies"
type: "ADR"
tags:
  - "adr"
  - "acl"
  - "security"
  - "phase-7"
x-okfw-created: "2026-12-15T23:02:51-06:00"
x-okfw-timestamp: "2026-12-15T23:02:51-06:00"
description: "A token, a role or a binding rule can use a built-in policy template, and a variable cannot add a rule."
sources:
  - resource: "https://developer.hashicorp.com/consul/api-docs/acl/templated-policies"
    id: "templates"
  - resource: "https://developer.hashicorp.com/consul/api-docs/acl/binding-rules"
    id: "rules"
---

# ADR-0032: Templated ACL policies

**Status:** Accepted
**Date:** 2026-12-15

## Context

- Templated ACL policies are feature 8c of Phase 7 in the [Roadmap](/roadmap--01a260d9041a.md).
- A service identity and a node identity are two fixed policies. An operator writes all other policies by hand, also for common tasks such as DNS.
- The public documents give the templates, the endpoints and the fields. The template list has `builtin/service`, `builtin/node`, `builtin/dns`, `builtin/nomad-server` and `builtin/workload-identity` [^templates].
- A binding rule can give a templated policy. `BindVars` has the variables, and a value can use an attribute of the identity [^rules].
- The documents do not tell what a server does with an unknown template or with an incorrect variable.

## Decision

1. The templates are constants in `agent/structs/acl_templated_policy.go`. The rules are CUE text. The names are the same as in the public documents.
2. There is no `builtin/workload-identity`. It gives access to the catalog v2, and OpenMiso does not have that catalog.
3. The only placeholder is `{{.Name}}`. The program puts the name into the text and does not use a template engine. A name can have only lowercase letters, digits, `-` and `_`. So a name cannot add a rule.
4. A write of a token or a role checks the template name and the variables. An error stops the write.
5. A write also fails when the namespace or the partition does not permit a rule of the template. For example, `builtin/node` and `builtin/dns` are only for the namespace `default`. Without this check, each use of the token fails.
6. When an agent resolves a token, it skips a template that it does not know. It writes a warning to the log. The token gets less access, not more.
7. A binding rule cannot use an attribute of the identity in the name of the template. If it could, a user could select `builtin/nomad-server` and get `acl: "write"`.
8. The hash of a token and of a role includes the templated policies. The replication to other datacenters compares these hashes.
9. A templated policy has no `Datacenters` field, because the public documents do not have it. Use a service identity to limit the access to some datacenters.
10. The agent gives the templates without an RPC. The three endpoints need `acl: "read"`.

In the CLI, a `-var` flag belongs to the templated policy flag before it. So one command can give more than one templated policy.

## Consequences

- The response for a template has CUE rules, not HCL rules. The JSON schema is also different text. The field names are the same.
- The rules of a template can change with a new release. Then each token with the template gets the new rules after the upgrade. The changelog must show such a change.
- An older server does not know the field `TemplatedPolicies`. Upgrade all servers before you use it.
- The `servicename` filter of the token list finds only service identities.

## Verification

- Each template makes rules that parse, and a test checks the access of `builtin/service`.
- A test on an agent creates a role and a token with templates and checks five authorizations.
- A test of the commands makes a binding rule and does a login. The token gets the name from the identity.
