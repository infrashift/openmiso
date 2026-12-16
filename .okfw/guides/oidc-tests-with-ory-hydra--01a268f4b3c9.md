---
x-okfw-id: "01a268f4-b3c9-7b37-83b1-835bda8aec60"
title: "OIDC tests with Ory Hydra"
type: "note"
tags:
  - "testing"
  - "oidc"
  - "acl"
x-okfw-created: "2026-12-12T00:33:17-06:00"
x-okfw-timestamp: "2026-12-12T00:33:17-06:00"
description: "How the OIDC and JWT auth method tests use Ory Hydra in a container, and how to run them."
---

# OIDC tests with Ory Hydra

## Summary

The OIDC and JWT auth method tests can use a real OpenID Connect provider:
an Ory Hydra in a container. The fake provider in `oidcauthtest` stays for
the unit tests. The Hydra tests verify the parts that a fake provider does
not verify. These parts are discovery, the JWKS of a real issuer, and the
token exchange with a real client secret. The tests also verify that Hydra
refuses a code a second time.

## How to run

- `zmake test-oidc` starts Hydra, runs the tests and removes the container.
- `scripts/oidc-test-idp.sh start|stop|env` starts or stops Hydra by hand.
  `env` prints `MISO_TEST_OIDC_ISSUER` and `MISO_TEST_OIDC_ADMIN_URL`.
- Without these variables, the Hydra tests skip. So `zmake verify` does
  not need a container.

## Hydra settings

- The image is in `tools.lock` as `HYDRA_IMAGE`: `oryd/hydra:v26.2.0`, pinned
  by digest.
- Hydra uses the in-memory database and the ports 5744 (public) and 5745
  (admin) on 127.0.0.1.
- The trusted Hydra image of agentic-iam-controlplane has the same version,
  but it has no SQLite. So it cannot use the in-memory database.
- Do not use the Hydra of the agentic-iam-controlplane dev stack. Its token
  hook stops each grant of an auth code, because the hook accepts only the
  JWT bearer grant of the control plane.

## How the tests work

- `oidcauthtest.Hydra` holds the helpers. Each test makes its own OAuth2
  client through the admin API and deletes it at the end.
- The test follows the redirects of the auth URL. It accepts the
  login and the consent challenges through the admin API, so no browser is
  necessary. The consent puts the test claims (for example `groups`) in the
  ID token.

## Tests

- `internal/go-sso/oidcauth`: `TestHydra_OIDCAuthCodeFlow`. It runs the flow
  of the oidc type and sends a code a second time. It also verifies an ID
  token with the jwt type and the discovery keys.
- `agent/consul`: `TestACLEndpoint_Login_jwt_Hydra`. A jwt auth method and a
  role binding rule on the `groups` claim. A member of the group gets the
  role. Other users and tokens for other clients get no token.
  `TestACLEndpoint_OIDC_Hydra` does the login of the oidc type with the two
  server endpoints and PKCE ([ADR-0029](/decisions/adr-0029-oidc-auth-method--01a27ca61007.md)).
