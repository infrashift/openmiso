---
x-okfw-id: "01a28f05-cc2b-7e9a-89c4-5fc93a2944b4"
title: "ADR-0034: A separate ACL token for DNS"
type: "ADR"
tags:
  - "adr"
  - "acl"
  - "dns"
  - "security"
  - "phase-9"
x-okfw-created: "2026-12-19T09:57:31-06:00"
x-okfw-timestamp: "2026-12-19T09:57:40-06:00"
description: "The DNS server reads with its own token, so DNS works with default deny."
sources:
  - resource: "https://developer.hashicorp.com/consul/docs/agent/config/config-files"
    id: "agent-config"
  - resource: "https://developer.hashicorp.com/consul/api-docs/agent"
    id: "agent-api"
---

# ADR-0034: A separate ACL token for DNS

**Status:** Accepted
**Date:** 2026-12-19

## Context

- The DNS server of the agent reads the catalog with the `default` token (`acl.tokens.default_file`). When the agent has no `default` token, the DNS server uses the anonymous token.
- With `default_policy = "deny"`, the anonymous token cannot read nodes, services or prepared queries. So a name such as `bao.service.miso` gives no answer. Finding F24 of the OpenHashiStack plan records this problem.
- This is not a security bug. The agent refuses the read, so no data leaks.
- Before this change, there was one way to make DNS work. Give `node_prefix`, `service_prefix` and `query_prefix` read to the anonymous token or to the `default` token. But the agent also uses these two tokens for each HTTP request that has no token. An HTTP read shows more than a DNS answer: the node metadata, the service metadata, the tags and the output of the health checks. So this solution also gives these data to callers that did not authenticate.
- The `builtin/dns` templated policy ([ADR-0032](/decisions/adr-0032-templated-acl-policies--01a27d3b5997.md)) already has the correct rules for DNS. Only a token slot for DNS did not exist.
- The public documents of later Consul releases describe a `dns` agent token, the endpoint `PUT /v1/agent/token/dns` and the CLI type `dns`. OpenMiso takes only these public names. We did not open upstream code or an upstream fix diff ([ADR-0001](/decisions/adr-0001-hard-fork-and-clean-room-policy--01a260d9041f.md)).

## Decision

- **Add the `dns` agent token.** The configuration key is `acl.tokens.dns_file`. The secret comes only from a file ([ADR-0008](/decisions/adr-0008-agent-flags-only-for-start-and-diagnosis--01a260d90444.md)). The key `acl.tokens.dns` gives the same error as the other secret keys.
- **The DNS server uses the tokens in this order:** the `dns` token, then the `default` token, then the anonymous token. An agent without a `dns` token works the same as before.
- **Only the DNS server uses the `dns` token.** The HTTP API, the agent operations and the anti-entropy sync do not use it. A change of the `dns` token does not start an anti-entropy sync.
- **The API and the CLI can set it:** `PUT /v1/agent/token/dns` with `agent:write`, `api.Agent.UpdateDNSToken` in the Go client, and `miso acl set-agent-token dns`. With `acl.enable_token_persistence`, the agent keeps a token from the API in `acl-tokens.json` under the key `dns`.
- The recommended policy of the `dns` token is `builtin/dns`.

## Consequences

- An operator can keep `default_policy = "deny"` and the anonymous token with no rules, and DNS still works.
- An operator can have DNS rules on the anonymous token. Then the operator can move the rules to a `dns` token and remove them from the anonymous token.
- A person who can send DNS queries to the agent can see the names and the addresses that the `dns` token can read. So keep the DNS port on `127.0.0.1` or on a trusted network.
- The OpenHashiStack Ansible role can create a token with `builtin/dns` and write it to the file of `acl.tokens.dns_file`. Then OpenRonin can use `bao.service.miso` in place of an address.

## Verification

- `TestStore_DNSToken`, `TestStore_DNSTokenNotify` and `TestStore_DNSTokenPersistence` check the token order, the notifications and the token file.
- `TestLoad_FullConfig` and `TestRuntimeConfig_Sanitize` check `acl.tokens.dns_file`. The sanitized configuration hides the token.
- `TestAgent_Token` sets and clears the `dns` token. A request without `agent:write` gets the status 403.
- `TestDNS_DNSToken` uses default deny. Without a `dns` token, `bao.service.miso` gives no answer. With a `builtin/dns` token that `api.Agent.UpdateDNSToken` sets, it gives one answer. An HTTP catalog read without a token still does not show the service.
- `TestAgentTokensCommand` sets the `dns` token with the CLI.

## Results

- Done on 2026-12-19 in Phase 9. Released in v0.1.1.
