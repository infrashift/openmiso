# decisions

<!-- okfw:generated — maintained by okfw; edits here are overwritten -->

## Concepts

* [ADR-0001: Hard fork and clean-room policy](adr-0001-hard-fork-and-clean-room-policy--01a260d9041f.md) - OpenMiso forks Consul 1.16.3 under MPL-2.0 and never copies BUSL or Enterprise code.
* [ADR-0002: No compatibility with Consul 1.16.3 data](adr-0002-no-compatibility-with-consul-1-16-3-data--01a260d90424.md) - OpenMiso does not read Consul 1.16.3 Raft data or snapshots and does not join a mixed cluster.
* [ADR-0003: Linux only](adr-0003-linux-only--01a260d90429.md) - OpenMiso builds and runs only on Linux.
* [ADR-0004: Rename to OpenMiso](adr-0004-rename-to-openmiso--01a260d9042f.md) - The project name is OpenMiso, the command is miso, and all names that users see change.
* [ADR-0005: Build system and quality gates](adr-0005-build-system-and-quality-gates--01a260d90434.md) - zmake is the default with Make parity, and semscope, lexiscope, golangci-lint, whac and govulncheck gate each change.
* [ADR-0006: Assertions only for program invariants](adr-0006-assertions-only-for-program-invariants--01a260d90439.md) - lib/assert checks conditions that the program controls; input errors return an error.
* [ADR-0007: CUE replaces HCL](adr-0007-cue-replaces-hcl--01a260d9043e.md) - CUE replaces HCL for the agent configuration, ACL policy rules, config entries and service definitions.
* [ADR-0008: Agent flags only for start and diagnosis](adr-0008-agent-flags-only-for-start-and-diagnosis--01a260d90444.md) - Agent flags control only the start of the process. All other settings come from CUE files.
* [ADR-0009: Remove the web UI](adr-0009-remove-the-web-ui--01a260d90449.md) - OpenMiso has no web UI; the HTTP API, the CLI and the DNS interface stay.
* [ADR-0010: Remove the website and the old documents, and write STE documents](adr-0010-remove-the-website-and-the-old-documents-and-write-ste-documents--01a260d9044e.md) - The HashiCorp website and docs go; new documents follow ASD-STE100.
* [ADR-0011: Fix CVEs, then bugs](adr-0011-fix-cves-then-bugs--01a260d90454.md) - Phase 2b fixes the CVEs that apply to Consul 1.16.3, and phase 2c fixes the bugs.
* [ADR-0012: First release is v0.1.0](adr-0012-first-release-is-v0-1-0--01a260d90459.md) - Version numbers start again at v0.1.0, with SemVer and a CalVer build tag.
* [ADR-0013: Enterprise features in the CE seams](adr-0013-enterprise-features-in-the-ce-seams--01a260d9045f.md) - Remove the consulent build tag, keep EnterpriseMeta, and write Enterprise features from public documents.
* [ADR-0014: Remove the HCP link and the update check](adr-0014-remove-the-hcp-link-and-the-update-check--01a260d90465.md) - OpenMiso does not connect to HashiCorp Cloud Platform and does not check for updates.
* [ADR-0015: Remove the experimental v2 resource API](adr-0015-remove-the-experimental-v2-resource-api--01a260d9046a.md) - Phase 2 removes the v2 catalog and the v2 resource API.
* [ADR-0016: Release only tar.gz archives for Linux](adr-0016-release-only-tar-gz-archives-for-linux--01a2610349ea.md) - A release has tar.gz archives for linux/amd64 and linux/arm64 only, with no distribution packages.
* [ADR-0017: The OpenBao API client replaces the Vault API client](adr-0017-the-openbao-api-client-replaces-the-vault-api-client--01a26117e0c7.md) - The Vault CA provider uses the OpenBao client and the OpenBao test server.
* [ADR-0018: Safe request normalization defaults for L7 intentions](adr-0018-safe-request-normalization-defaults-for-l7-intentions--01a261c51132.md) - Mesh proxies normalize the path of each inbound HTTP request by default.
* [ADR-0019: Inbound proxies do not forward the XFCC elements of the client](adr-0019-inbound-proxies-do-not-forward-the-xfcc-elements-of-the-client--01a2620c0437.md) - The local service gets only the XFCC element of the real connection.
* [ADR-0020: Envoy escape hatches and extensions need mesh write](adr-0020-envoy-escape-hatches-and-extensions-need-mesh-write--01a262193822.md) - A proxy config with raw Envoy JSON or an Envoy extension needs mesh:write.
* [ADR-0021: log/slog replaces go-hclog](adr-0021-log-slog-replaces-go-hclog--01a26310cdf8.md) - The standard log/slog and log/syslog packages replace go-hclog and go-syslog, one package at a time in Phase 6b.
* [ADR-0022: go-msgpack v2 replaces the codec of consul-net-rpc](adr-0022-go-msgpack-v2-replaces-the-codec-of-consul-net-rpc--01a2655dc6e1.md) - The go-msgpack v2 codec and the internal msgpackrpc package replace the codec of consul-net-rpc, to fix CVE-2026-87106.
* [ADR-0023: The api module keeps the exported names of Consul](adr-0023-the-api-module-keeps-the-exported-names-of-consul--01a272cb4d8b.md) - A user of the Consul client changes only the import path.
* [ADR-0024: Namespaces in the default partition](adr-0024-namespaces-in-the-default-partition--01a2759af2a1.md) - OpenMiso adds namespaces from the public Consul documents, in the default partition only, in eight steps.
* [ADR-0025: Admin partitions](adr-0025-admin-partitions--01a278b018b1.md) - OpenMiso adds admin partitions from the public Consul documents, in eight steps, with a LAN gossip pool for each partition.
* [ADR-0026: Audit log of the HTTP API](adr-0026-audit-log-of-the-http-api--01a27c456d2e.md) - OpenMiso writes two JSON events without secrets for each HTTP request. The format comes from the public Consul documents.
* [ADR-0027: Read replicas](adr-0027-read-replicas--01a27c5ee2c4.md) - A read replica is a server that gets the data of the cluster but never votes. Autopilot keeps it out of the quorum.
* [ADR-0028: Snapshot agent](adr-0028-snapshot-agent--01a27c874338.md) - The command miso snapshot agent takes verified snapshots on a schedule and keeps them in a local directory.
* [ADR-0029: OIDC auth method](adr-0029-oidc-auth-method--01a27ca61007.md) - A user logs in with a browser and an OIDC provider and gets an ACL token that expires.
* [ADR-0030: CUE admission policies](adr-0030-cue-admission-policies--01a27ccd5ecb.md) - A key rule can have a constraint in a small part of CUE that each KV write must agree with.
* [ADR-0031: File system certificates for API gateways](adr-0031-file-system-certificates-for-api-gateways--01a27d0e6be1.md) - An API gateway reads its certificate and its private key from files, and Envoy gets only the paths.
* [ADR-0032: Templated ACL policies](adr-0032-templated-acl-policies--01a27d3b5997.md) - A token, a role or a binding rule can use a built-in policy template, and a variable cannot add a rule.
* [ADR-0033: Remove the dormant autopilot settings](adr-0033-remove-the-dormant-autopilot-settings--01a2860223f0.md) - Remove the redundancy zone and automated upgrade settings of autopilot; keep the core part.
* [ADR-0034: A separate ACL token for DNS](adr-0034-a-separate-acl-token-for-dns--01a28f05cc2b.md) - The DNS server reads with its own token, so DNS works with default deny.
* [ADR-0035: CUE decodes directly into the agent configuration](adr-0035-cue-decodes-directly-into-the-agent-configuration--01a29988bf70.md) - CUE fills the agent Config struct directly, with strict key names and no map or mapstructure step.
* [ADR-0036: Refresh of a login token](adr-0036-refresh-of-a-login-token--01a29b46afc2.md) - A new bearer token of the same identity refreshes a login token, and the token keeps its secret.
* [ADR-0037: Gateway entries with service rights](adr-0037-gateway-entries-with-service-rights--01a29e996c5b.md) - A gateway entry needs mesh:write, or service:write on the gateway and its linked services.
* [ADR-0038: Envoy drains a changed listener immediately](adr-0038-envoy-drains-a-changed-listener-immediately--01a2a08f6503.md) - miso connect envoy uses --drain-strategy immediate, so a new intention applies to an open HTTP connection.
* [ADR-0039: Consul names for three response headers](adr-0039-consul-names-for-three-response-headers--01a2a49b799c.md) - OpenMiso also sends the index, leader and last contact headers with their Consul names, for Prometheus.

