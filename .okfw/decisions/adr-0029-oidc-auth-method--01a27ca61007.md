---
x-okfw-id: "01a27ca6-1007-7da6-827d-b75da671afc4"
title: "ADR-0029: OIDC auth method"
type: "ADR"
tags:
  - "adr"
  - "acl"
  - "oidc"
  - "phase-7"
x-okfw-created: "2026-12-15T20:19:47-06:00"
x-okfw-timestamp: "2026-12-15T20:19:47-06:00"
description: "A user logs in with a browser and an OIDC provider and gets an ACL token that expires."
sources:
  - resource: "https://developer.hashicorp.com/consul/docs/secure/acl/auth-method/oidc"
    id: "oidc"
  - resource: "https://developer.hashicorp.com/consul/api-docs/acl"
    id: "api"
  - resource: "https://developer.hashicorp.com/consul/commands/login"
    id: "login"
  - resource: "https://developer.hashicorp.com/consul/api-docs/acl/auth-methods"
    id: "methods"
---

# ADR-0029: OIDC auth method

**Status:** Accepted
**Date:** 2026-12-15

## Context

- The OIDC auth method is item 6 of Phase 7 in the [Roadmap](/roadmap--01a260d9041a.md). [ADR-0013](/decisions/adr-0013-enterprise-features-in-the-ce-seams--01a260d9045f.md) gives the rules: the feature comes from public documents only.
- Consul 1.16.3 already has the library for the browser flow (`internal/go-sso/oidcauth`) and the functions in the `api` module. But no auth method type, no endpoint and no command used them.
- The public documents give the configuration keys, the two endpoints and the login command [^oidc] [^api] [^login] [^methods].
- The documents do not give the response codes, the life of a login that is not complete, or the limits.

## Decision

### Behavior from the public documents

- The auth method type `oidc` has the keys `OIDCDiscoveryURL`, `OIDCDiscoveryCACert`, `OIDCClientID`, `OIDCClientSecret`, `OIDCScopes`, `OIDCACRValues` and `AllowedRedirectURIs`. It also has `JWTSupportedAlgs`, `BoundAudiences`, `ClaimMappings`, `ListClaimMappings` and `VerboseOIDCLogging`.
- `MaxTokenTTL` is necessary, so the token of a person always expires.
- `POST /v1/acl/oidc/auth-url` starts a login and gives the URL of the provider. `POST /v1/acl/oidc/callback` completes it and gives a token. The two requests need no token.
- The binding rules use `value.<name>` and `list.<name>`, as they do for the type `jwt`.
- `miso login -type=oidc` opens the browser. It gets the answer on `localhost:8550` and writes the token to the sink file. `-oidc-callback-listen-addr` changes the address.
- `OIDCClientUsePKCE` is `true` by default. The key is newer than Consul 1.16. The code comes from RFC 7636 and the public document.

### OpenMiso decisions

- **The leader keeps the start of a login** in its memory for 10 minutes. A state operates only one time.
- **Limits:** the leader keeps at most 10000 logins for each auth method. The client nonce has at most 256 bytes, and the metadata has at most 4096 bytes. The request has no token, so these limits protect the memory.
- **The userinfo must have the subject of the ID token.** If not, the server refuses the login. OpenID Connect Core 5.3.2 tells this, and the library did not do it.
- **The client nonce must agree,** also when only one of the two requests has it. `miso login` always sends one.
- **Response codes:** 400 if a field is not there, and 403 for a login that fails. The response does not have the text of the provider. The log of the leader has it.
- **The type `jwt` has no browser login,** and the type `oidc` refuses `/v1/acl/login`.
- **The callback page of `miso login`** ignores a request with another state. The page has no text from the request.
- **Without a desktop,** `miso login` does not start a browser. The user opens the URL by hand.

### Not in this step

- `OIDCClientAssertion`, `EnableServiceDCR`, `OIDCLogoutURL` and `OIDCPostLogoutRedirectURIs` are newer than Consul 1.16. Item 8 of Phase 7 can add them.

## Consequences

- If the leader changes, or if an operator changes an auth method, a login that is not complete fails. The user starts it again.
- `miso logout` deletes the ACL token. It does not end the session at the provider.
- A token with `acl:read` can read the client secret in the auth method. This is the same for the secrets of the other types.
- `VerboseOIDCLogging` writes the ID tokens to the log. Use it only to find a problem.

## Example

```json
{
  "Name": "sso",
  "Type": "oidc",
  "MaxTokenTTL": "8h",
  "Config": {
    "OIDCDiscoveryURL": "https://idp.example.com/",
    "OIDCClientID": "miso",
    "OIDCClientSecret": "...",
    "AllowedRedirectURIs": ["http://localhost:8550/oidc/callback"],
    "ListClaimMappings": {"groups": "groups"}
  }
}
```

## Tests

- `TestOIDC_PKCE`, `TestOIDC_PKCE_OtherVerifier`, `TestOIDC_UserInfoSubject` and `TestOIDC_StateLimit` check the library.
- `TestACLEndpoint_OIDC` and `TestACLEndpoint_OIDC_Methods` check the server.
- `TestACLEndpoint_OIDC_Hydra` does the login with a real Ory Hydra ([OIDC tests with Ory Hydra](/guides/oidc-tests-with-ory-hydra--01a268f4b3c9.md)).
- `TestACLOIDC_HTTP` checks the response codes, and `TestLoginCommand_oidc` checks the command.

[^oidc]: The OIDC auth method page of the public documents.
[^api]: The ACL API page.
[^login]: The page of the login command.
[^methods]: The auth method API page.
