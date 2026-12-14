---
x-okfw-id: "01a260d9-041a-7b91-a474-856968574b32"
title: "Roadmap"
type: "Roadmap"
tags:
  - "roadmap"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "The phases of the OpenMiso fork and the clean-room features after phase 6."
---

# Roadmap

## Work loop

Do the work of each phase in a loop: change, lint, verify. Repeat the loop until `zmake verify` passes. Start the next phase only when the current phase passes. Update this wiki in the same change: the registers, the decisions and the [LOC and findings baseline](/metrics/loc-and-findings-baseline--01a260d9049a.md).

## Phases

| Phase | Work | State |
|---|---|---|
| 0 | Branch `openmiso`, wiki, toolchain, quality gates, the new changelog and the removal of the old `docs/` (the gates need them) | Done |
| 1 | Low-risk removals: the website, non-Linux code, the update check, the HCP link, the Docker and release scripts | Done |
| 2 | Feature removals: the web UI, the v2 resource API, compatibility code, the CE and Enterprise split | Done |
| 2b | CVE fixes. See [CVE register](/security/cve-register--01a260d90481.md) | Done |
| 2c | Bug fixes. See [Bug register](/bugs/bug-register--01a260d90487.md) | Done |
| 3 | Rename to OpenMiso. Set the version to v0.1.0. Add the `dist` task: `tar.gz` archives for Linux only ([ADR-0016](/decisions/adr-0016-release-only-tar-gz-archives-for-linux--01a2610349ea.md)). See [ADR-0004](/decisions/adr-0004-rename-to-openmiso--01a260d9042f.md) and [ADR-0012](/decisions/adr-0012-first-release-is-v0-1-0--01a260d90459.md) | Done |
| 4 | Go 1.27 and dependency upgrades, current Envoy releases | Done |
| 4b | The OpenBao API client (`github.com/openbao/openbao/api/v2`) replaces the Vault API client. The tests run the OpenBao server. See [ADR-0017](/decisions/adr-0017-the-openbao-api-client-replaces-the-vault-api-client--01a26117e0c7.md) | Done |
| 5 | CUE replaces HCL. See [ADR-0007](/decisions/adr-0007-cue-replaces-hcl--01a260d9043e.md) | Done |
| 5b | The agent reads its settings only from CUE files. See [ADR-0008](/decisions/adr-0008-agent-flags-only-for-start-and-diagnosis--01a260d90444.md) | Done |
| 6 | NASA Power of 10 and strict lint, one package at a time. See [Rule map](/guides/nasa-power-of-10-rule-map-for-go--01a260d90494.md) | Open |
| 6b | `log/slog` replaces go-hclog, one package at a time, in the package order of phase 6. An adapter keeps the hclog API for `raft`, `raft-autopilot` and `raft-wal`. See [ADR-0021](/decisions/adr-0021-log-slog-replaces-go-hclog--01a26310cdf8.md) | Open |
| 7 | Clean-room features. See the next section | Open |

## Work that moved to a later phase

- Phase 5 removes the `hcl:` struct tags. The HCL decoder of the ACL policy rules still reads the tags in `acl/policy.go`.
- Phase 5 removes the `HookTranslateKeys` key aliases of the config entries. The CUE schema of the config entries accepts one name for each field.
- Done in Phase 3: the code has no Consul version check. The Envoy extension constraint `MisoVersion` checks the OpenMiso version. The checks in `command/connect/envoy/envoy.go` compare Envoy versions only, and Phase 2 removed the check in `sdk/testutil/server.go`.
- Done in Phase 4: Phase 4 closes the two Upgrade rows of the CVE register. go-msgpack v2 replaces the codec of consul-net-rpc for CVE-2026-87106 ([ADR-0022](/decisions/adr-0022-go-msgpack-v2-replaces-the-codec-of-consul-net-rpc--01a2655dc6e1.md)). memberlist 0.7.0 closes CVE-2026-14362. `VULN_STRICT=1 zmake vuln` passes.
- Done in Phase 4: Phase 4 upgrades the code generators of [ADR-0005](/decisions/adr-0005-build-system-and-quality-gates--01a260d90434.md) with the protobuf and gRPC modules.
- Phase 6 upgrades `hashicorp/go-bexpr` from 0.1.2. Version 0.1.17 removes `CreateEvaluatorForType` and the field configurations, and the filter expressions can give different results. Do it with tests for each filter field.
- Done in Phase 4: `NYTimes/gziphandler` 1.1.1. The Kubernetes modules require this version. It ignores a flush before the first write, so `/v1/agent/monitor` sent no headers and `miso monitor` got no log lines. The two stream endpoints now do not use the gzip handler. Phase 6 can replace the module.
- Done in Phase 4: the standard `text/tabwriter` replaces `olekukonko/tablewriter`. No caller used the cell colors, so the table has no colors.
- Phase 4 replaces the archived `mitchellh` modules. Done: `hashicorp/cli` 1.1.7 (MPL-2.0) replaces `mitchellh/cli`. `lib/testinf` replaces `go-testing-interface`: its type `T` is the standard `testing.TB`, and the helpers import it with the name `testing`. `go-viper/mapstructure/v2` 2.5.0 (MIT) replaces `mapstructure`. `gohugoio/hashstructure` 1.1.0 (MIT) replaces `hashstructure` and `hashstructure/v2`. `copystructure`, `reflectwalk` and `pointerstructure` stay: they are MIT, they are stable and they have no known CVEs. Phase 6 can replace `copystructure` with generated deep-copy functions. The Vault SDK still requires `go-testing-interface` until Phase 4b.
- Done in Phase 4: the AWS SDK v2 replaces v1 in the AWS CA provider, in `miso login` and in the AWS Lambda extension. `consul-awsauth` of 2026-10-23 (MPL-2.0) fixes the AWS auth URL in the [bug register](/bugs/bug-register--01a260d90487.md). Only the AWS auth of the Vault CA provider uses the AWS SDK v1. Phase 4b removes it.
- Done in Phase 4: the standard `log/syslog` package replaces go-syslog ([ADR-0021](/decisions/adr-0021-log-slog-replaces-go-hclog--01a26310cdf8.md)).
- Done in Phase 4: OpenMiso supports Envoy 1.37 to 1.40. Two tests give the generated configuration to a real Envoy. See [Envoy version matrix](/architecture/envoy-version-matrix--01a2686e64bf.md).
- Done in Phase 4: the Envoy integration tests run with Podman (`zmake test-envoy-integ`). The cold-start crash of the API gateway Envoy in the [bug register](/bugs/bug-register--01a260d90487.md) does not occur with Envoy 1.37 or 1.40.
- Phase 7 writes the automated upgrades of autopilot again. Phase 2 keeps the `autopilot.upgrade_version_tag` setting, because the CE seam reads it.

## Phase 5: steps

Phase 5 changes the format of each configuration from HCL to CUE. It keeps the merge rules of the agent: a later source still overrides an earlier source. Phase 5b removes the merge, because CUE unifies the sources. It also removes the agent flags ([ADR-0008](/decisions/adr-0008-agent-flags-only-for-start-and-diagnosis--01a260d90444.md)). Each step ends with `zmake verify` and the test groups.

1. `tools/hcl2cue`: a converter from HCL to CUE in the `tools` module. It also changes the HCL text in the Go tests.
2. ACL policy rules: the `#Policy` schema, a CUE parser in `acl`, and the rules of the server and the tests.
3. Config entries: `miso config write` and the other commands read CUE files.
4. Agent configuration: the CUE files, the CUE defaults, the test agents and `full-config.cue`. Remove `-hcl` and `-config-format`. Done. The `ratelimit` test of `test/integration/consul-container` still gives `-hcl`, and Phase 5b changes it.
5. Remove the HCL import, the HCL hooks of `lib/decode` and the `hcl:` struct tags. Done. The OpenBao API client keeps `hcl` as an indirect module.

## Phase 5b: steps

Phase 5b removes the merge of the user sources and the agent flags ([ADR-0008](/decisions/adr-0008-agent-flags-only-for-start-and-diagnosis--01a260d90444.md)). Each step ends with `zmake verify` and the test groups.

1. Unify the user sources with CUE: the files, the CUE fragments and the dev configuration. A conflict is an error with the two positions. The built-in defaults and the internal overrides stay layers under and over the user sources. Done. The values of the dev configuration are CUE defaults (`*x | y`), so a file can change them.
2. `services` and `checks` become maps, with the ID as the key. The `service` and `check` keys go away. Done. `hcl2cue -mapkeys` changed the texts of the tests and the 126 `.cue` files of the Envoy cases.
3. The `--tag key=val` flag sets a CUE `@tag`. A tag that no file declares is an error. `--validate-only` prints the unified configuration. Done. `internal/cueconfig` applies the tags itself, because `cue/load` reads packages from the disk and not texts.
4. Remove the other agent flags, `flags.go` and `flagset.go`. `log_level` becomes a flag only. Change the tests, the SDK test server and the Envoy cases to CUE files. Done. `flags.go` keeps `-config`, `-dev`, `-tag` and `-log-level`, and `flagset.go` keeps two flag types. The Envoy harness writes the start settings of each agent to a CUE file. Open: `test/integration/consul-container` and `test/load` still start the upstream `consul` image or binary with the old flags. Port them, as Phase 4 ported the Envoy cases, or remove them.
5. Secrets come only from `*_file` fields. The agent reads no environment variable for its settings. Done. Auto-config gets its secrets from the servers, so they go in `Config.Secrets`, which no file can set. A file overrides an auto-config secret, as before. Open: the `token` of a CA provider in `connect.ca_config` stays inline, because the API also sets the CA configuration.
6. A reload unifies the same files and tags. Auto-config gives one more unified source. Remove `miso validate`. Done. A reload already used the same load options, and a new test shows that two loads give the same result. `agent/config/conflict.go` compares the auto-config values with the user sources, without recursion.

## Phase 6: steps

Phase 6 makes one package at a time fully clean. A clean package is in `.lint-clean`, and the gates scan all of it: semscope, golangci-lint and lexiscope. The full scan of an inherited package omits rule 05, the assertion density ([ADR-0006](/decisions/adr-0006-assertions-only-for-program-invariants--01a260d90439.md)). Each step ends with `zmake verify` and the test groups.

1. `acl`. Done. The package has no package variables, no unchecked type assertion and no function longer than 60 lines. `Enforce`, `PolicyRules.Check`, `loadRules`, `KeyWritePrefix` and the policy merger are now small functions. The merger uses two generic helpers. The comments are in STE. The ACL errors start with a lowercase letter. `PolicyRules.Validate` is now `Check`, `ACLResourceNotExistError` is now `ResourceNotExistError` and `resolver.DANGER_NO_AUTH` is now `resolver.DangerNoAuth`. The static authorizers (`AllowAll`, `DenyAll`, `ManageAll`) are values, not package variables. Two equal values compare as equal, so the ACL cache still reuses them.
2. `agent/consul/state`, then `agent/consul/fsm`. Done.
   - The state package has 21,616 lines of code and 37,026 lines of tests. Phase 6 cleans it in batches of files, as OpenRonin does.
   - `.lint-clean` lists each clean file.
   - Batch 1: 21 small files. `asType` checks the type of a memdb value. `addTableSchemas` asserts that each table name is unique.
   - The tests skip G101 of gosec. whac checks the fake tokens of the tests.
   - Batch 2: 12 files. The topic map of the config entry events is a function. The subscribe endpoint no longer reads the deprecated top-level fields of a request (ADR-0002).
   - Batch 3: 8 files. The unused config entry kind index and its interface are gone. CoordinateBatchUpdate writes each coordinate with a helper.
   - Batch 4: 17 files. 13 of them had no findings. The tests may use math/rand (gosec G404) for test data.
   - Batch 5: 4 files. TombstoneGC no longer embeds its mutex. A federation state type error names the value that the store holds.
   - Batch 6: indexer.go and txn.go. The txn functions are small, and a failed node or check CAS now gives its error (bug register). A time before 1970 gives the index value 0.
   - Batch 7: 3 test files. testSetKey has no enterprise argument, and the test helpers check each restore error.
   - Batch 8: catalog_schema.go and config_entry_intention.go. The intention type error names the stored value. lint-docs accepts the terms destination, precedence and deregistration.
   - Batch 9: session.go. deleteSessionTxn calls four small functions. The CheckIDIndex errors name the CheckID field.
   - Batch 10: memdb.go, state_store.go and prepared_query.go. watchLimit and the event topics are constants, the UUID check has no package regexp, and the sentinel errors start with a lowercase letter.
   - Batch 11: connect_ca.go and usage.go. CALeafSetIndex commits its transaction, and ConfigEntryUsage examines the lookup error before it reads the entry.
   - Batch 12: kvs.go. The lock function uses a switch on the session of the current entry.
   - Batch 13: catalog_events.go and store_integration_test.go. A healthChanges type holds the marked nodes, services and gateway links, and ServiceHealthEventsFromChanges calls one function for each kind of event. A nodeChecks type replaces the serviceChecksFunc function type.
   - Legacy intentions: removed before batch 14, as ADR-0002 permits. The `connect-intentions` table, its snapshot records, the transaction operation, the leader routines that moved the intentions and the `ft_si` serf tag are gone.
   - Batch 14: intention.go and intention_ce.go. Shared functions read, write and delete a service-intentions entry. intentionTopologyTxn had 135 lines; a topologyQuery type and 5 smaller functions replace it. The ID-based change functions read the entry in the write transaction.
   - Batch 15: peering.go and peering_ce.go. A peerExports type replaces the 252-line exportedServicesForPeerTxn. Smaller functions replace the secrets write, PeeringWrite, PeeringTrustBundleWrite and peersForServiceTxn. A write with a new name and the ID of another peering stopped the server; it now gives an error. The peering service finds the name conflict with the shared constant PeeringNameInUseText.
   - Batch 16: config_entry.go and config_entry_ce.go. A graphCheck type replaces the 363-line validateProposedConfigEntryInServiceGraph, and a chainReader type replaces the 266-line readDiscoveryChainConfigEntriesTxn. One generic getter replaces six typed getters. ServiceDiscoveryChain takes a pointer to its compile request and does not change it. The chain name list now uses only the overrides of chain kinds.
   - Batch 17: acl.go. Two generic functions, resolveLinks and currentLinks, replace six link functions. An aclLookupBy value replaces the lookup function types. Smaller functions replace the token write and the token list. The batch deletes of binding rules and auth methods check each error. resolveACLLinks and fixupACLLinks had no caller and are gone.
   - Batch 18a: catalog.go, the mesh topology. Only the removed web UI read the topology, so the batch removes `Internal.ServiceTopology`, the `mesh-topology` table and the code that wrote it. This removes 2,961 lines.
   - Batch 18b: catalog.go, the gateway-services code. Smaller functions replace the long gateway functions. setGatewayServiceKind replaces checkGatewayAndUpdate and sets the kind of each gateway link of a service. The cleanup of a gateway link checks the error of each write.
   - Batch 18c: catalog.go, the node code. Smaller functions replace the registration, the node write and the node delete. Two functions replace the virtual IP range variables.
   - Batch 18d: catalog.go, the service write and the virtual IP code. Smaller functions replace the service write, the virtual IP assignment and the manual virtual IP assignment.
   - Batch 18e: catalog.go, the service read code. Smaller functions replace the node service lookup and the service list by node metadata. ServiceAddressNodes gives the index of the services. ErrNodeIDOrNameRequired replaces a text match in the dataplane service.
   - Batch 18f: catalog.go, the service delete and the virtual IP free. Smaller functions replace deleteServiceTxn and freeServiceVirtualIP.
   - Batch 18g: catalog.go, the check code. Smaller functions replace the check write and the check delete. One function collects the checks of an iterator.
   - Batch 18h: catalog.go, the health reads and the dumps. A service dump of a peer gives the index of the peer. A node dump does not change the stored node. catalog.go and catalog_ce.go are in `.lint-clean`.
   - Batch 19a: the state test files `session_test.go` and `prepared_query_test.go` are in `.lint-clean`. Next: `kvs_test.go`, `intention_test.go`, `catalog_events_test.go`, `peering_test.go`, `config_entry_test.go`, `acl_test.go`, `catalog_test.go`.
   - Batch 19b: the state test files `kvs_test.go`, `intention_test.go`, `catalog_events_test.go`, `peering_test.go`, `config_entry_test.go` and `acl_test.go` are in `.lint-clean`. The tests use `asType`, `errors.As` and `require` in place of unchecked type assertions and `panic`. The events tests return an error for a payload of a different type. Next: `catalog_test.go`.
   - Batch 19c: `catalog_test.go` is in `.lint-clean`. The test helper generateUUID uses `lib/assert` in place of `panic`, and the unused max index helpers are gone. All files of `agent/consul/state` are now in `.lint-clean`. This completes the state step. Next: `agent/consul/fsm`.
   - Batch 20: the 9 files of `agent/consul/fsm` are in `.lint-clean`. Functions that return a map literal replace the `init()` functions and the command, restorer and persister package variables. A map literal cannot have the same key two times, so the registration panics are gone. `lib/assert` replaces the `panic` calls. They stop the FSM for a Raft log entry that does not decode or an unknown message type that it cannot ignore. Each assert logs the cause first. `Restore` and the stream handler registration are now small functions with a topic table. Two generic helpers write the snapshot records, so the persist functions check each type assertion and each write. `CommandsSummaries` and `SnapshotSummaries` are now functions. A `TODO(ADR-0013)` in `Persist` marks where Phase 7 writes the tenancy records. This completes step 2. Next: `agent/connect/ca`.
3. `tlsutil`, then `agent/connect/ca`. Done.
   - Batch 21a: the 4 files of `tlsutil` are in `.lint-clean`. Switch functions replace the TLS version and cipher suite maps. `loadProtocolConfig` looks up the cipher suites, so a cipher suite that is not supported is an error at load time. Before, `commonTLSConfig` ignored the error. `NewConfigurator`, `Update`, `GenerateCA` and `GenerateCert` take a pointer. `Update` keeps a copy of the configuration. `LoadCAs` and `GenerateCA` are now small functions. A failed TLS handshake returns the handshake error, and joins the close error only if there is one. The handshakes use `HandshakeContext`. Next: `agent/connect/ca`.
   - Batch 21b: 16 small files of `agent/connect/ca` are in `.lint-clean`: the provider interfaces, `common.go`, the Consul CA config and the Vault auth methods. The generated `mock_Provider.go` stays out. A struct with the endpoints replaces the Azure metadata package variables, so the test gives its own server. The login data generators check each parameter type and return an error. The JWT, Kubernetes, Azure and GCP auth methods share the `role` and `jwt` parameter constants. The checks of the Vault auth files get more invariants. lexiscope accepts the CA terms "signing", "validation" and "election". Next: the Consul provider and `testing.go`.
   - Batch 21c: `provider_consul.go`, its test and `testing.go` are in `.lint-clean`. Shared functions make the serial number, the leaf template and the PEM certificate, so `Sign`, `SignIntermediate`, `CrossSignCA` and `generateCA` are short. `Configure` moves the state with an old ID in its own function. A private mutex replaces the embedded `sync.RWMutex`. The provider checks the type of the serial number. The error of a private key that does not parse no longer has the key (bug register, priority 2). `KeyTestCases` is a function, and `CASigningKeyTypes` is now `SigningKeyTypes`. `CertificateTimeDriftBuffer` stays a package variable, because the leader tests in `agent/consul` set it.
   - Batch 21d: the AWS and Vault providers and their tests are in `.lint-clean`. All of `agent/connect/ca` is clean now, except the generated `mock_Provider.go`. New functions split the long functions of the two providers: `ensureCA`, `createPCA`, `Configure`, `renewToken`, `GenerateCAChain`, `setupIntermediatePKIPath` and `setDefaultIntermediateIssuer`. `pollLoop` has a loop condition (the time limit). `getCA` and `getCAChain` share `readRaw`. This batch fixes two `renewToken` bugs (bug register): a login failure log line without the error, and a nil watcher after a failed `NewLifetimeWatcher`. The goroutine leak test now looks for `startTokenRenewal` and stops its provider, so `-count=2` passes. Next: step 4, `agent/xds`.
4. `agent/xds`, then `agent/proxycfg`.
   - Batch 22a: 31 small files of `agent/xds` and its sub packages are in `.lint-clean`. The seven files that the fork added (`fetch_timeout.go`, `port.go`, `prefix_rewrite.go`, `rbac_header.go`, `remote_gateway_hostnames.go`, `request_normalization.go`, `xfcc.go`) get 19 more invariants for rule 05. Functions replace the stats package variables of the xDS server. The IPv6 check reads the proc file at each call, so it has no package variables. New functions split `GetRuntimeConfigurations` and `mapDiscoChainTargets`, and make `ToOutlierDetection` and `getLogFormat` shorter. `createResponse` moves to the tests, because only the tests use it. `z_xds_packages.go` stays out, because a script makes it. Next: `jwt_authn.go`, `listeners_apigateway.go` and `listeners_ingress.go`.
   - Batch 22b: `jwt_authn.go`, `listeners_apigateway.go`, `listeners_ingress.go` and their tests are in `.lint-clean`. Shared helpers (`makeGatewayTCPListener`, `makeGatewaySharedListener`, `setSNIFilterChains`, `makeDefaultFilterChain`) replace the two copies of the gateway listener code. New functions split the inline certificate and SDS filter chains and `makeJWTAuthFilter`. The unused `routeNameForAPIGatewayUpstream` is gone. The batch fixes two bugs: the remote JWKS cache duration and the certificate host parse error text.
   - Batch 22c: `endpoints.go` and its test are in `.lint-clean`. New functions split the endpoints of the connect proxy (chains, peers, prepared queries, destinations) and of the mesh gateway (remote gateways, WAN servers, peering servers). Other new functions split the endpoints of the discovery chains and the exported chains. A subset filter with a bad result type returns an error, not a panic. The batch also fixes the format verb in a mesh gateway log line.
   - Batch 22d: `routes.go` and its test are in `.lint-clean`. New functions split the routes of the connect proxy, the terminating gateway, the ingress gateway, the API gateway and the discovery chain. They also split the route match and the hash policies. One helper replaces the three copies of the header changes. `newRouteConfiguration` sets `ValidateClusters` in one place. The batch fixes the split weight balance. It also copies the ingress hosts, so that the appends do not change the snapshot.
   - Batch 22e: `delta.go` is in `.lint-clean`. A `deltaStream` struct keeps the state of one incremental xDS stream. Small methods replace the 313-line `processDelta`: wait for an event, handle a request or a snapshot, run the state machine and send the updates. New functions also split `Recv`, `SendIfNew` and `createDeltaResponse`. The update order and the error of a full server are functions, not package variables. The behavior does not change.
   - Batch 22f: `rbac.go` is in `.lint-clean`. `lib/assert` replaces the seven panics of the invariant checks, with the same messages. New functions split the intermediate RBAC form, the RBAC rules and `convertPermission`. One helper replaces the two copies of the JWT provider lookup. The RBAC output does not change: the golden files stay the same.
   - Batch 22g: `clusters.go` and the new `clusters_regress_test.go` are in `.lint-clean`. New functions split the long cluster functions: connect proxy, passthrough, mesh gateway, gateway service, peer, prepared query and discovery chain. One helper makes the mTLS socket of the upstream clusters. The batch fixes three bugs. An ingress gateway with failover and limits panicked. A proxy config value with a wrong type stopped all the clusters. The parse functions did not set the defaults after an error. The Envoy output of the golden files does not change.
   - Batch 22h: the first part of `listeners.go`. New functions split the 582-line `listenersFromSnapshotConnectProxy`: the chain, destination, peered, prepared query and exposed path listeners, and the transparent outbound listener. The code makes the outbound listener only in transparent mode, so a nil listener cannot occur. `listeners.go` stays out of `.lint-clean` until the other parts are clean. The golden files stay the same.
   - Batch 22i: the second part of `listeners.go`. New functions split the inbound listener, the gateway bind addresses, the check path parser and the exposed check listener. The batch fixes two bugs. The public listener went out without its RBAC filter and TLS context when one of them failed (security, fails closed now). A gateway config value with a wrong type stopped the listeners of an ingress or API gateway. The golden files stay the same.
   - Batch 22j: the third part of `listeners.go`. New functions split the terminating gateway listener and its filter chain. They make the service, destination and fallback chains, the TLS socket and the L7 filters. One helper gives the local RBAC data. The golden files stay the same.
   - Batch 22k: the fourth part of `listeners.go`. New functions split the mesh gateway listener and its peered service chain. They make the remote, WAN federation, peering and catch-all chains. One helper makes a TCP proxy chain. The golden files stay the same.
   - Batch 22l: the last part of `listeners.go`. New functions split `makeHTTPFilter` and `injectHTTPFilterOnFilterChains`. Two switch functions replace the TLS package variables. The listener option structs go by pointer. `listeners.go` is in `.lint-clean`. The golden files stay the same.
   - Batch 22m: `xds.go` and 17 test files of `agent/xds` go into `.lint-clean`. The batch fixes their lint and STE findings. A test case changed a copy of each upstream, so it tested nothing new. The bug register has a row. Only `delta_test.go` of `agent/xds` stays out.
   - Batch 22n: `delta_test.go` is in `.lint-clean`. The test reads the stream gauge, the endpoints and the extension resources with checked type assertions. All files of `agent/xds` are now in `.lint-clean`, except the generated `z_xds_packages.go` and its test. The next work is `agent/proxycfg`.
   - Batch 23a: the 34 files of `agent/proxycfg-glue` are in `.lint-clean`. A `healthQuery` type splits the long `Notify` of the health query that blocks. The ACL checks do not shadow `err`, and the code checks each type assertion. The unused CE helper `buildSubjects` is gone. Next: `agent/proxycfg-sources`.
   - Batch 23b: the 7 files of `agent/proxycfg-sources` are in `.lint-clean`. The generated mocks stay out. A `syncer` type splits the long `startSync` of the catalog source. The unused constant `resyncFrequency` is gone. Next: the small files of `agent/proxycfg`.
   - Batch 23c: `agent/proxycfg/internal/watch` and the 18 small files of `agent/proxycfg` are in `.lint-clean`. Four methods split the long `handleUpdate` of the ingress gateway. `NewUpstreamIDFromTargetID` asserts that a target ID has at least four parts. A narrow `.golangci.yml` rule removes `funlen` and `goconst` from the test fixtures `agent/proxycfg/testing*.go`, as the `_test.go` rule does. Next: the large files of `agent/proxycfg`.
   - Batch 23d: `state.go`, `manager.go` and `manager_test.go` of `agent/proxycfg` are in `.lint-clean`. A `runLoop` type splits the long `unsafeRun` of the proxy state. The drain loop of `deliverLatest` has a bound. `NewManager` and the state constructors take pointers to their large config structs. Next: `upstreams.go` and `connect_proxy.go`.
   - Batch 23e: `upstreams.go` of `agent/proxycfg` is in `.lint-clean`. Small handlers split `handleUpdateUpstreams` and `resetWatchesFromChain`. The fix keeps the passthrough addresses of each target of an upstream (bug register, priority 4). The chain watch code now returns the errors that it ignored. Next: `connect_proxy.go`.
   - Batch 23f: `connect_proxy.go` of `agent/proxycfg` is in `.lint-clean`. Watch helpers split `initialize`, and one handler for each watch splits the 349 lines of `handleUpdate`. The fix stops a panic after the delete of the `service-defaults` of a destination (bug register, priority 3). Next: the gateways (`api_gateway.go`, `mesh_gateway.go`, `terminating_gateway.go`).
   - Batch 23g: `terminating_gateway.go` of `agent/proxycfg` is in `.lint-clean`. One helper starts each watch of a linked service, and generic helpers remove the old services. They replace the 352 lines of `handleUpdate`. An open register row asks if a terminating gateway keeps the trust bundles of a deleted peer. Next: `mesh_gateway.go`.
   - Batch 23h: `mesh_gateway.go` of `agent/proxycfg` is in `.lint-clean`. One handler for each watch splits the 606 lines of `handleUpdate`. The fixes make `peerHostnamesAndIPs` skip an address that does not parse, and sort a copy of the shared address slice (bug register, priority 4). Next: `api_gateway.go`.
   - Batch 23i: `api_gateway.go` of `agent/proxycfg` is in `.lint-clean`. The fixes remove a deleted listener from Envoy and watch the bound gateway one time. They also stop the watches of a detached route (bug register, priorities 3 to 5). Next: `snapshot.go`.
   - Batch 23j: `snapshot.go` of `agent/proxycfg` is in `.lint-clean`. The fix stops a panic when a peer sends an instance with no peering service meta (bug register, priority 3). Next: the test fixtures and `state_test.go`.
   - Batch 23k: the test fixtures (`testing*.go`) and `state_test.go` of `agent/proxycfg` are in `.lint-clean`. Small functions split the two long variant switches of `testing_upstreams.go` and the SDS part of `TestConfigSnapshotIngressGatewayWithChain`. The fixture names have no underscores, and `testConfigSnapshotFixture` has no `serverSNIFn` argument. The watch checks of `state_test.go` now compare the token that the state sends (bug register, priority 6). The doc comment of `TestDataSource.Notify` has a `nolint:revive` directive, because revive needs the bare name and the STE gate rejects it. Next: `agent/dns`.
5. `agent/dns`.
   - Phase 6 cleans the `agent/dns` package and the DNS files of the `agent` package (`dns*.go`). Batch 24a: the `agent/dns` package, `dns_ce.go`, `dns_reverse.go` and their tests are in `.lint-clean`. `HasInvalidNameChar` and a byte check in `IsValidLabel` replace the two package regexps. The fix rejects a backslash in a DNS name (bug register, priority 3). The CE seam `parseSamenessGroupLocality` returns false and not the result of an error function. `dns_reverse.go` has six assertions. Next: `dns.go`, then `dns_test.go`.
6. `api`, then `command`.

## Phase 7: clean-room features (public documents only)

[ADR-0013](/decisions/adr-0013-enterprise-features-in-the-ce-seams--01a260d9045f.md) gives the rules. Each feature gets its own ADR before the work starts.

1. Namespaces, with the default policies and roles of each namespace.
2. Admin partitions.
3. Audit logging of each HTTP request as JSON.
4. Server operations: redundancy zones, read replicas (servers that do not vote) and automated upgrades.
5. The snapshot agent: snapshots on a schedule, a maximum number of snapshots, and local or S3-compatible storage.
6. The OIDC auth method for single sign-on. The tests use the Hydra helpers of [OIDC tests with Ory Hydra](/guides/oidc-tests-with-ory-hydra--01a268f4b3c9.md).
7. CUE admission policies. These replace Sentinel.
8. Selected features of Consul 1.17 and later. Record each feature in this roadmap before the work starts.

## Links to other projects

OpenRonin (the Nomad fork) uses the Consul API, the `X-Consul-Token` header and the `CONSUL_*` environment variables. After phase 3, OpenRonin cannot use OpenMiso without a change. The OpenRonin roadmap must add this change.
