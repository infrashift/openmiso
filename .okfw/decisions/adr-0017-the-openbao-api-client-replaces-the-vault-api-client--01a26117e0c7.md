---
x-okfw-id: "01a26117-e0c7-7053-bc2f-322a558916cd"
title: "ADR-0017: The OpenBao API client replaces the Vault API client"
type: "ADR"
tags:
  - "adr"
  - "openbao"
  - "dependencies"
x-okfw-created: "2026-12-10T11:54:44-06:00"
x-okfw-timestamp: "2026-12-10T11:54:44-06:00"
description: "The Vault CA provider uses the OpenBao client and the OpenBao test server."
---

# ADR-0017: The OpenBao API client replaces the Vault API client

**Status:** Accepted
**Date:** 2026-12-10

## Context

- The Vault CA provider (`agent/connect/ca/provider_vault*.go`) imports `github.com/hashicorp/vault/api` v1.8.3. That module still uses MPL-2.0. The client works with OpenBao servers.
- OpenBao publishes its client as `github.com/openbao/openbao/api/v2` (v2.7.1 on 2026-12-10). The path without `/v2` holds only old Vault tags. Do not use it.
- The OpenBao client reads the `BAO_*` environment variables.
- The CA provider also imports:
  - `github.com/hashicorp/vault/api/auth/gcp` for the GCP auth method.
  - `github.com/hashicorp/vault-plugin-auth-alicloud/tools` for the AliCloud auth method.
  - `github.com/hashicorp/vault/sdk` (`jsonutil` and `consts`), for the Azure auth method and for tests.
- OpenBao publishes `api/auth/kubernetes/v2` and `api/auth/approle/v2`. It publishes no GCP module and no AWS module under `api/auth`.
- The CA provider tests run the `vault` binary (Vault 1.12.2 in `tools.lock`).
- OpenRonin (`../nomad`) imports the same Vault client and has the same plan.

## Decision

- Phase 4b changes each import of `github.com/hashicorp/vault/api` to `github.com/openbao/openbao/api/v2`.
- Phase 4b removes the imports of `github.com/hashicorp/vault/sdk`. The code uses `encoding/json` and its own constants.
- For each CA provider auth method that has no OpenBao module (GCP, AliCloud, Azure, AWS), Phase 4b does one of two things. Record the choice in this ADR:
  - Write the login request in OpenMiso, from the public auth method documents ([ADR-0001](/decisions/adr-0001-hard-fork-and-clean-room-policy--01a260d9041f.md)).
  - Remove the auth method, if OpenBao has no server plugin for it.
- The tests run the OpenBao `bao` binary, pinned in `tools.lock`, in place of Vault 1.12.2.
- The provider name `vault` in the CA configuration stays. The documents say that the provider works with OpenBao.

## Choices for each auth method (Phase 4b)

The first-party plugin repository `openbao/openbao-plugins` has the auth plugins `aws`, `azure` and `gcp`. It has no AliCloud auth plugin. Its only AliCloud plugin is a KMS plugin for auto-unseal.

| Auth method | Choice | How |
|---|---|---|
| GCP | Written in OpenMiso | `provider_vault_auth_gcp.go` sends `role` and `jwt` to `auth/<mount>/login`. The `iam` type signs `{"aud":"vault/<role>","sub":<account>,"exp":...}` with the IAM Credentials API. The `gce` type reads the identity token of the metadata server with the audience `http://vault/<role>`. The source is the public documents of the GCP auth plugin. |
| AWS | Shared library | `consul-awsauth` (MPL-2.0) makes the signed STS request of the IAM type with the AWS SDK v2. `miso login` uses the same library since Phase 4. AWS SDK v1 and `go-secure-stdlib/awsutil` are gone. |
| Azure | Kept | `encoding/json` replaces `jsonutil` of the Vault SDK. |
| AliCloud | Removed | OpenBao has no AliCloud auth plugin. The type `alicloud` now gives the error `auth method "alicloud" is not supported`. The AliCloud SDK and `vault-plugin-auth-alicloud` are gone. |

The other auth methods send the configured parameters to the login API. They need no module, so they stay.

## Results (Phase 4b)

- The client is `github.com/openbao/openbao/api/v2` v2.7.1. No `go.mod` file names a module of `hashicorp/vault`.
- The tests run OpenBao 2.7.3 (`BAO_VERSION` in `tools.lock`). `MISO_TEST_BAO_BINARY` can give another binary.
- OpenBao has namespaces in each release. The namespace test of the CA provider ran only with Vault Enterprise before. It now runs each time.
- Each OpenBao release has the auto-tidy setting `tidy_expired_issuers`. The test no longer reads the server version.
- The OpenBao client package `api` imports `hashicorp/hcl` v1 in `ssh_agent.go`. So `go mod why github.com/hashicorp/hcl` finds a path after Phase 5 too. The check of Phase 5 is: no package of OpenMiso imports `hashicorp/hcl`.

## Consequences

- OpenMiso has no dependency on a HashiCorp Vault module after Phase 4b.
- An operator with the `alicloud` auth method must change to another auth method before the upgrade.
- OpenRonin needs the same change. Add it to the OpenRonin roadmap.
