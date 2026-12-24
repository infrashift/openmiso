# Changelog

> [!IMPORTANT]
> **OpenMiso is a hard fork of HashiCorp Consul 1.16.3.**
>
> Consul 1.16.3 (commit `1123b47`, 31 October 2023) is the last Consul
> release under the open-source Mozilla Public License 2.0 (MPL-2.0).
> OpenMiso starts from that release. OpenMiso does not merge changes from
> HashiCorp, and OpenMiso is also licensed under MPL-2.0.
>
> OpenMiso makes large changes that are not compatible with Consul. So the
> version numbers start again at 0.1.0. OpenMiso 0.1.0 is not a newer
> version of Consul 1.16.3.
>
> OpenMiso is not a HashiCorp product. HashiCorp does not support it.
> "Consul" and "HashiCorp" are trademarks of HashiCorp, Inc.

This file records each change to OpenMiso that a user can see. The format
obeys [Keep a Changelog 1.1.0](https://keepachangelog.com/en/1.1.0/).

Each release has two version numbers:

- **SemVer** ([SemVer 2.0.0](https://semver.org/spec/v2.0.0.html)), for
  example `0.1.0`. The Go modules and the git tag `v0.1.0` use it. Before
  1.0.0, a minor release can break the API.
- **CalVer**, in the form `YYYYMM.N`, for example `202612.1`. `YYYYMM` is the
  year and the month of the release, in UTC. `N` starts at 1 in each month and
  increases by 1 for each release in that month. The git tag `202612.1` uses
  it. `zmake calver` prints the next number.

A release heading shows the two numbers as one SemVer string with build
metadata, for example `0.1.0+202612.1`. `miso version` shows the same string.

The changes in Consul 1.16.3 and in older Consul releases are in
[CHANGELOG-HASHICORP-CONSUL-1.16.3.md](CHANGELOG-HASHICORP-CONSUL-1.16.3.md).
HashiCorp wrote that file. OpenMiso keeps it as an archive and does not
change it.

## [Unreleased]

## [0.4.5+202612.10] - 2026-12-24

### Security

- An auth method makes tokens only in its partition (ADR-0025). Before, a login
  with an auth method in another partition put the token in the `default`
  partition, with the roles of `default`. This occurred when `default` had an
  auth method with the same name. So an operator with `acl:write` in one
  partition could get access to `default`. A cluster that has only the `default`
  partition does not have this fault.

### Fixed

- `GET /v1/acl/tokens?authmethod=<name>` gives the tokens in a namespace other
  than `default` when the auth method is in `default` (ADR-0024). Before, the
  list was empty, also with `authmethod-ns=default`. Without `authmethod-ns`, the
  list now has the tokens of the auth methods with that name in each namespace.

## [0.4.4+202612.9] - 2026-12-23

### Fixed

- A request in a namespace that does not exist gets a 400 response, not a 500
  response (ADR-0024). The error text `namespace not found` does not change.
  `GET /v1/namespace/<name>` still gives 404.

## [0.4.3+202612.8] - 2026-12-23

### Fixed

- The Consul discovery of Prometheus (`consul_sd_configs`) finds the services
  of OpenMiso (ADR-0039). The HTTP API now sends three response headers also
  with their Consul names: `X-Consul-Index`, `X-Consul-KnownLeader` and
  `X-Consul-LastContact`. Before, Prometheus found no target and showed no
  error. Give the ACL token in the `authorization` block of Prometheus. The
  `token` field does not operate, because OpenMiso does not accept
  `X-Consul-Token`.

## [0.4.2+202612.7] - 2026-12-23

### Fixed

- `miso connect envoy` starts Envoy with `--drain-strategy immediate`
  (ADR-0038). So a new intention takes effect immediately on an open HTTP
  connection. With Envoy 1.40, a caller without access could keep its access
  for up to 10 minutes. The command does not add the option when you give
  `--drain-strategy` or a hot restart option. If you start Envoy with the
  output of `miso connect envoy -bootstrap`, add the option yourself.

## [0.4.1+202612.6] - 2026-12-22

### Fixed

- An agent can deregister a service of its node in a namespace other than
  `default` with its node identity (ADR-0024). Before, the top-level node
  rules did not give node write access outside `default`. So a service
  stayed in the catalog after the token of the service was gone.

## [0.4.0+202612.5] - 2026-12-22

### Added

- A token can write an `ingress-gateway` or a `terminating-gateway` entry
  without `mesh:write` (ADR-0037). A `terminating-gateway` entry then needs
  `service:write` on the gateway and on each linked service. An
  `ingress-gateway` entry needs `service:write` on the gateway and
  `service:read` on each service of its listeners. A wildcard service still
  needs `mesh:write`. The rights work in each namespace.

### Changed

- A `mesh` or an `operator` rule with `read` or `deny` no longer stops a write
  of a gateway entry with the service rights above (ADR-0037).

## [0.3.0+202612.4] - 2026-12-22

### Added

- The API module can send a token with each registration:
  `ServiceRegisterOpts.Token` and `Agent.CheckRegisterOpts`. The agent keeps
  the token with the service or the check, and uses it for the sync to the
  catalog. OpenRonin uses this to register each service with its own
  workload identity token.
- `POST /v1/acl/refresh` and `ACL().Refresh` give a login token a new
  expiration time: now plus the `MaxTokenTTL` of its auth method. The request
  has the token and a new bearer token of the same identity. The auth method
  checks the bearer token again, and the binding rules must give the same
  grants as the token has. The token keeps its secret. So a client does not
  need a new token, and a short `MaxTokenTTL` is possible (ADR-0036).

### Fixed

- A token can have no value for a mapped claim. A binding rule of a `jwt` or
  `oidc` auth method now sees an empty value for such a claim. Before, the
  selector `value.x == ""` did not match such a token. The selector
  `value.x != ""` matched it.

## [0.2.0+202612.3] - 2026-12-21

This release refuses some agent configuration files that v0.1.1 accepts.
Before you replace the binary on a host, run the new binary with
`miso agent -config PATH -validate-only`. It shows each key to correct.

### Changed

- The keys of the agent configuration are strict. A key in the
  wrong case (`Name` for `name`) or an API name (`DockerContainerID` for
  `docker_container_id`, `ScriptArgs` for `args`) is an error. The error gives
  the file, the line and, when it can, the correct key. This also applies to
  the files of `miso services register` and `miso services deregister`
  (ADR-0035).
- A `null` value for a key of the agent configuration is an
  error. Remove the key to use the default. A Go program that writes a nil
  list as JSON gives `null`: use the `omitempty` option. `sdk/testutil` now
  does this for `segments`. A number such as `1.5` for an
  integer key is also an error. Before, the agent used `1` (ADR-0035).
- An error in the agent configuration gives the position in the file, and the
  agent reports all the unknown keys at the same time (ADR-0035).

### Removed

- The key `non_voting_server` of the agent configuration. Use
  `read_replica`. The keys `acl_enforce_version_8` and `audit.sink[].name`,
  which had no effect, are now errors (ADR-0035).

### Fixed

- A `-tag` value for a field that another field refers to no longer stops the
  agent with the error `reference not found`.

## [0.1.1+202612.2] - 2026-12-19

### Added

- The `dns` agent token. The DNS server reads the catalog with this token.
  When the agent has no `dns` token, the DNS server uses the `default` token,
  as before. So DNS can work with `default_policy = "deny"`, and the
  anonymous token, which each HTTP request without a token uses, needs no
  rules. Give the token the `builtin/dns` templated policy. Set it with the
  configuration key `acl.tokens.dns_file`, with `PUT /v1/agent/token/dns`,
  with `api.Agent.UpdateDNSToken` or with `miso acl set-agent-token dns`
  (ADR-0034).

## [0.1.0+202612.1] - 2026-12-19

### Added

- `miso acl auth-method create` and `update` set the namespace rules of an
  auth method with the flags `-namespace-rule-selector` and
  `-namespace-rule-bind-namespace`. Give the two flags one time for each rule,
  in the same order. In `update`, the flags replace all the rules.
- The Go API client can ignore the `MISO_*` environment variables. Use
  `api.NewConfig`, or set `DisableEnvironment` in `api.Config`. A program that
  has its own configuration then gets no token from its environment.
- Templated ACL policies. A token, a role or a binding rule can use a built-in
  policy template: `builtin/service`, `builtin/node`, `builtin/dns` or
  `builtin/nomad-server`. The field is `TemplatedPolicies`. A binding rule uses
  `BindType: "templated-policy"` and `BindVars`. The endpoints are
  `GET /v1/acl/templated-policies`, `GET /v1/acl/templated-policy/name/:name`
  and `POST /v1/acl/templated-policy/preview/:name`. The CLI has `miso acl
  templated-policy` and the flags `-templated-policy`, `-var` and `-bind-vars`.
  Upgrade all servers before you use the field (ADR-0032).
- The config entry `file-system-certificate`. It gives an API gateway the paths
  of a certificate and its private key, so the key is not in the state store.
  Envoy uses a new certificate without a restart after a move of the new files
  to the paths. A write into the old files has no effect. The files must exist
  before the gateway gets the config entry (ADR-0031).
- Metrics for the leaf certificates of an agent: `leaf-certs.cert_expiry`,
  `leaf-certs.cert_renewal_failure`,
  `leaf-certs.consecutive_rate_limit_errors`, `leaf-certs.renewal_success`,
  `leaf-certs.renewal_failed` and `leaf-certs.renewal_failed.rate_limited`.
- CUE admission policies for the KV store. A `key` or `key_prefix` rule with
  `write` can have an `admission` field with a constraint in CUE. The leader
  refuses a write that does not agree with the constraint. With `enforcement:
  "advisory"`, it only writes a warning to the log (ADR-0030).
- The ACL auth method type `oidc`. A user logs in with a browser and an OpenID
  Connect provider, and gets an ACL token that expires. `miso login
  -type=oidc` does the login. The endpoints are `POST /v1/acl/oidc/auth-url`
  and `POST /v1/acl/oidc/callback`. The login uses PKCE by default. The Go API
  has the new field `OIDCAuthMethodConfig.OIDCClientUsePKCE` (ADR-0029).
- `miso snapshot agent` takes a snapshot of the servers on a schedule, verifies
  it and stores it in a local directory. It keeps the newest snapshots and
  deletes the older ones. Two or more agents use a lock, so that only one of
  them takes snapshots. With the interval `0`, the command takes one snapshot
  and stops (ADR-0028).
- Read replicas. A server with `read_replica: true` gets the data of the
  cluster and answers reads, but it does not vote. Autopilot never makes it a
  voter. If a voter restarts as a read replica, autopilot removes its vote
  when the other healthy voters are a majority. `miso operator autopilot state` and
  the endpoint `/v1/operator/autopilot/state` show the read replicas. An agent
  does not start with `read_replica: true` if it is a client, is in dev mode,
  or has `bootstrap: true` or `bootstrap_expect: 1` (ADR-0027).
- The audit log of the HTTP API. The `audit` block of the configuration writes
  two JSON events for each request to a file, `/dev/stdout` or another
  device. An event has the accessor ID of the token, but no secret, no query
  string and no body. The metric `miso.audit.write_failed` counts the events
  that the agent could not write (ADR-0026).
- The Go API has `Operator.RaftLeaderTransferToID`. It moves the Raft leadership to the server with a given ID.
- `miso agent -version` prints the version and stops.
- `miso agent --tag key=value` sets each field with a `@tag(key)` attribute in the configuration files. The attribute can give a type: `@tag(port,type=int)`. A tag that no file declares is an error.
- `miso agent --validate-only` unifies the configuration, prints it as CUE and stops. The agent does not start.
- `retry_join` can find servers from DNS SRV records with the `srv`
  provider of go-discover 1.5.0.
- `zmake dist` builds the release archives `miso_<version>_linux_amd64.tar.gz`
  and `miso_<version>_linux_arm64.tar.gz` and their `SHA256SUMS` file in
  `pkg/dist`. Each archive holds the binary, `LICENSE` and `CHANGELOG.md`.
- The proxy config setting `xds_fetch_timeout_ms` sets how long Envoy waits
  for the first endpoints of an EDS cluster. The Envoy default is 15 seconds.
  Use a larger value for a proxy with many upstreams.
- `zmake test-oidc` runs the OIDC and JWT auth method tests against a real
  Ory Hydra in a container. `scripts/oidc-test-idp.sh` starts the same Hydra
  for a manual test.
- Each server sets the serf tag `ft_ns=1`. The tag tells the leader that the
  server can read namespaces (ADR-0024).
- Each server sets the serf tag `ft_ap=1`. The tag tells the leader that the
  server can read partitions. The metric `miso.fsm.partition` gives the time
  of a partition write in the FSM (ADR-0025).
- An ACL token has the field `AuthMethodNamespace`: the namespace of the auth
  method that made the token. It is empty for the namespace `default`
  (ADR-0024).
- The ACL rules accept `namespace` and `namespace_prefix` blocks. A block
  holds the rules for the resources in the namespaces that it matches
  (ADR-0024).
- The ACL rules accept `partition` and `partition_prefix` blocks. A block
  holds the rules for the resources in the partitions that it matches, with
  its own `namespace` blocks. The rules of a token apply only in the
  partition of the token (ADR-0025).
- The endpoints `/v1/partition` and `/v1/partitions` and the command
  `miso partition` manage the admin partitions. The HTTP API accepts the
  query parameter `partition` and the header `X-Miso-Partition`. Only the
  primary datacenter has partitions (ADR-0025).
- A partition delete removes the data of the partition, then its
  namespaces, and then the partition. The leader does the deletes in
  batches (ADR-0025).
- Each server runs a LAN gossip pool for each partition on the serf LAN
  port. The pool of a partition uses the memberlist label
  `partition:<name>`. `DisableGossip` stops the pool of a partition. The
  members, join, force-leave and keyring operations accept a partition
  (ADR-0025).
- The agent setting `partition` puts a client agent into a partition. The
  client joins the gossip pool of the partition on the servers, and its
  node, services and checks go into the catalog of the partition. A server
  refuses the setting (ADR-0025).
- A request for a partition that does not exist gets a 400 response, not a
  500 response.
- A DNS query accepts the label `<partition>.ap`. A query without the
  label uses the partition of the agent. The canonical DNS names of a
  service and a node outside the default partition have the `.ap` label
  (ADR-0025).
- An upstream accepts `destination_partition`. A service resolver accepts a
  partition in a redirect and in a failover target (ADR-0025).
- An `exported-services` config entry can be in each partition, and a consumer
  can be a partition. A token of the consumer partition can read the exported
  service when its own rules give `service:read` and `node:read` for the same
  names. An export gives no write access (ADR-0025).
- An auth method in the namespace `default` accepts `NamespaceRules`. The
  first rule that matches the identity of a login gives the namespace of the
  new token (ADR-0024).
- The HTTP API has the endpoints `PUT /v1/namespace`, `GET`, `PUT` and
  `DELETE /v1/namespace/<name>`, and `GET /v1/namespaces`. The CLI has the
  commands `miso namespace create`, `update`, `read`, `list`, `delete` and
  `write`. `write` reads a CUE or JSON file. `update` replaces the metadata
  and the ACL defaults, or adds to them with `-merge-meta` and `-merge-acls`
  (ADR-0024).

### Changed

- A request can select a namespace with the `Namespace` field of the body, the `ns` query parameter or the `X-Miso-Namespace` header. Else the server uses the namespace of the token, or `default`. A namespace that does not exist gets the error `namespace not found`. The agent endpoints accept a namespace, but not the wildcard. A service or a check definition in a configuration file accepts `namespace` (ADR-0024).
- The ACL login accepts the `authmethod-ns` query parameter. The CLI flag `-namespace` and the environment variable `MISO_NAMESPACE` select the namespace of a command (ADR-0024).
- The policies `global-management` and `global-read-only` give their access in each namespace (ADR-0024).
- A delete of a namespace marks it. The leader then deletes the services, checks, sessions, KV entries, config entries and ACL data of the namespace, and then the namespace. Until then, a read of the namespace shows `DeletedAt`, and a write into it gets `namespace is being deleted` (ADR-0024).
- A secondary datacenter copies the namespaces from the primary datacenter. The ACL replication and the config entry replication now copy the data of each namespace. The replication token needs `operator:read` to copy the namespaces (ADR-0024).
- DNS names of services accept a namespace: `web.service.team-a.ns.miso`, `web.service.team-a.ns.dc1.dc.miso` and `web.service.team-a.dc1.miso`. The `.connect`, `.ingress` and `.virtual` names accept the same labels. A name without a namespace uses `default` (ADR-0024).
- The RPC rate limit counts `Namespace.Apply` as a write. Before, it counted it as a read (ADR-0024).
- Security: a subscriber to the health events of a service gets only the events of its namespace. Before, a subscriber to `default/web` also got the events of `team-a/web` (ADR-0024).
- Security: the CA checks `service:write` for a certificate request in the namespace of its SPIFFE ID. Before, a token for `default/web` could get a certificate for `team-a/web` (ADR-0024).
- Security: the Envoy RBAC rules, the intention match and the authorize endpoint use the namespaces of the intention. Before, an intention from `team-a/web` also allowed `default/web` (ADR-0024).
- An Envoy proxy in a namespace gets its config: the xDS server reads the `namespace` of the node metadata (ADR-0024).
- Security: the CA checks a certificate request in the partition of its SPIFFE ID. The SPIFFE ID of an agent and a mesh gateway has its partition. Before, a token in `default` could get a certificate for a service in another partition (ADR-0025).
- Security: an intention keeps the partition of its source and its destination. Before, a service in a partition got the intentions of the service with the same name in `default` (ADR-0025).
- Security: a source in `default` stays there when its `service-intentions` entry is in another namespace or partition. Before, a later write of the entry moved the source to the namespace of the entry (ADR-0024, ADR-0025).
- The upstreams of a transparent proxy are in its partition, or another partition exports them to it (ADR-0025).
- Security: the ACL checks of a node use its partition. Before, a token of the default partition could register, change and delete the nodes of another partition, and read their coordinates (ADR-0025).
- Security: a register request needs write access to the service and the node that it replaces, in each namespace and partition. Before, the server did this check only in `default` (ADR-0024, ADR-0025).
- Security: `/v1/agent/services` and `/v1/agent/members` use the rules of the token for the namespace and the partition of each result. The responses of the local agent show the namespace and the partition of a service and a check (ADR-0024, ADR-0025).
- Security: a request for the partition or the namespace `default` uses `default`. Before, with a token of another partition or namespace, the server used the partition or the namespace of the token. So a delete could remove the wrong data (ADR-0024, ADR-0025).
- A DNS query without the `.ap` label uses the partition of the agent, also when the DNS token is in another partition (ADR-0025).
- A service that a peer exports keeps its namespace in the cluster that imports it. That cluster does not need a namespace with that name, and a delete of a local namespace keeps the imported services (ADR-0024, ADR-0025).
- Each partition has its own cluster peerings. The peering endpoints and `miso peering` accept each partition that exists, and a partition delete also deletes its peerings (ADR-0025).
- An Envoy proxy in a partition gets its config: the xDS server reads the `partition` of the node metadata (ADR-0025).
- An upstream has `destination_namespace`. Without it, the upstream is in the namespace of the local service (ADR-0024).
- A `service-resolver` redirect and failover, a `service-splitter` split and a `service-router` route can name another namespace (ADR-0024).
- The `proxy-defaults`, `mesh` and `jwt-provider` config entries are only in the `default` namespace, and they apply to the services of each namespace (ADR-0024).
- A terminating gateway wildcard with a namespace links the services of that namespace (ADR-0024).
- A match by source now finds an intention with the source `*/*`, each service in each namespace. A match by destination already found it (ADR-0024).
- A request with a partition that does not exist gets the error `partition not found`. Before, the server ignored the `Partition` field of a request body (ADR-0025).
- `api`: `DefaultConfigWithLogger` and `watch.Plan.Logger` take a `*slog.Logger`. Before, they took a go-hclog logger.
- `connect`: `Config.Logger` and the functions that make a `Service` take a `*slog.Logger`. Before, they took a go-hclog logger. In `connect/proxy`, the functions that make a listener or a config watcher also take a `*slog.Logger`, and `NewUpstreamListener` takes a pointer to its `UpstreamConfig`.
- `api/watch`: `Plan.RunWithClientAndLogger` takes a `*slog.Logger`. It replaces `RunWithClientAndHclog` and the old `RunWithClientAndLogger`, which took a `*log.Logger`. A plan with no logger writes to `slog.Default`.
- The agent writes its log through a `log/slog` handler. The text format and the JSON format of a log line do not change. `/v1/agent/monitor` and `miso monitor` use the same handler.
- The error of a wrong `-log-level` value starts with "invalid log level". Before, it started with "Invalid log level".
- `miso peering list` and `miso peering read` write the Meta values sorted by key. `miso peering read` writes each server address on its own line.
- `miso tls ca create` and `miso tls cert create` do not make parent directories, and they write a certificate file with the mode 0644.
- `miso keyring` and `miso troubleshoot upstreams` write their lists in sorted order. Before, the order changed from one run to the next.
- The ID errors of the `miso acl` commands start with a lowercase letter, for example "no such policy ID with prefix" and "malformed -service-identity argument".
- The errors of `DiscoveryChain.Get` for an empty name and of `Txn.Txn` for an unexpected response start with a lowercase letter.
- `Operator.LicenseReset` and `Operator.LicensePut` of the Go API have the standard `Deprecated:` marker. Consul 1.10 removed their endpoint.
- More errors of the Go API start with a lowercase letter. They are input errors of `ACL`, `Namespaces`, `Partitions`, `Health.State`, the `KV` writes and the agent TTL and health methods.
- `Agent.Monitor` and `Agent.MonitorJSON` of the Go API close the log channel when the stream stops. A read from the closed channel gives the empty string, so a caller that stops at the empty string sees no change.
- The errors of `ConfigEntries.Get`, `List`, `Delete` and `DeleteCAS` in the Go API start with a lowercase letter. They are the errors for an empty kind or an empty name.
- The errors of `watch.Parse` in the Go API start with a lowercase letter, for example "unsupported watch type". The error about parameters that have no use lists them in sorted order.
- The log message of a watch plan that gives index 0 to `Handler` says that the handler gets index 0. Before, it said that the plan skipped the handler, but the plan called it.
- `Session.RenewPeriodic` of the Go API returns the error of the session destroy when `doneCh` closes. Before, it always returned nil.
- The errors of `Lock`, `Semaphore` and `Session` in the Go API wrap their cause with `%w`. `errors.Is` and `errors.As` find the cause. The error texts do not change.
- The node and service errors of the catalog start with a lowercase letter. Examples are the errors about a used node name, service metadata, a lookup without a node ID or name, and a service delete.

- The ACL errors of the state store start with a lowercase letter, for example `no such policy with ID: <id>` and `a role with name "web" already exists`.
- The jwt-provider errors of a service-intentions write start with a lowercase letter, for example `referenced JWT provider does not exist. Provider name: okta`.
- The peering write errors start with a lowercase letter, for example `missing peering ID` and `a peering already exists with the name`.
- The state store errors that tell of an absent registration, ID or name start with a lowercase letter.
- The error for a session behavior that is not valid starts with a lowercase letter.
- The FSM errors for an operation that is not valid start with a lowercase letter, for example `invalid KVS operation 'x'` and `invalid CA operation 'x'`. A snapshot restore that finds an unknown record type gives `unrecognized msg type <n>`.
- The TLS errors for a cert/key pair or a CA file start with a lowercase letter, for example `failed to load cert/key pair` and `error loading from CAPath: no CAs found`. A TLS configuration with a cipher suite that OpenMiso does not support is an error when the configuration loads. Before, the agent ignored the cipher suites of that configuration.
- The state store errors for a session check, a UUID length and a UUID with too many hyphens start with a lowercase letter.
- The ACL errors start with a lowercase letter, for example `invalid key policy`, `invalid policy: invalid Name`, `requested policy does not exist`, `cannot resolve root ACL` and `failed to parse ACL rules`. The error for a session, event or query rule now names the rule (Phase 6).
- A value that auto-config gives and a configuration file sets to a different value is an error, which names each key. Before, the file won. For example, the servers send their `tls.internal_rpc.verify_outgoing`, so a client that sets `tls.defaults.verify_outgoing: true` needs servers with the same value (ADR-0008).
- The agent reads each secret from a file. Give the path in `encrypt_file`, `acl.tokens.<name>_file`, `auto_config.intro_token_file`, `telemetry.circonus_api_token_file`, or `token_file` of a service or a check. A key without `_file`, for example `acl.tokens.agent`, is an error that names the `_file` key. The agent removes the white space at the two ends of the file. An empty file, or a file larger than 64 KiB, is an error (ADR-0008).
- `miso agent -config <path>` replaces `-config-file` and `-config-dir`. The path is a file or a directory. You can give it more than one time.
- The log level comes only from `miso agent -log-level`. The default is INFO, or DEBUG with `-dev`. A `log_level` key in a configuration file is an error.
- In the agent configuration, `services` and `checks` are maps. The key is the ID: `services: web: {port: 80}`. An item without a `name` gets the key as its name. This change removes the `service` and `check` keys. So each file can add services and checks, and the files unify with no conflict.
- `miso agent` unifies the configuration files, the CUE fragments and the dev configuration. Two sources that give different values to one key are an error with the two positions. Before, the later source overrode the earlier one. The values of the dev configuration are CUE defaults, so a file can change them.
- ACL policy rules are CUE or JSON. HCL rules are an error. For example,
  `service "web" { policy = "read" }` becomes `service: web: policy: "read"`.
  The `#Policy` schema accepts no other keys, so an unknown key is an error. Two different
  values for one rule are a conflict error. The built-in policies and the
  policies for service and node identities use CUE.
- The agent reads its configuration files in CUE or JSON. A `.cue` file is
  CUE, and a `.json` file is JSON. A file with the extension `.hcl` is an
  error, also in a directory that `-config` names. The agent skips other
  files in a directory with a warning. The built-in defaults are CUE.
- The agent configuration needs a list for `services`, `checks`, `watches`,
  `segments`, `config_entries.bootstrap` and the other list keys. Write
  `services: [{name: "web"}]`. A struct is an error. Before, an HCL block for
  a list key gave a list of one item.
- `miso services register` reads CUE or JSON service definitions.
- A list of one map in a config entry, a service definition or the `Config`
  map of a proxy stays a list. Before, the decoder changed it to the map,
  because HCL made such a list for a block.
- `miso config write` and `miso config delete -filename` read config entries
  in CUE or JSON. HCL is an error. Some config entries have a free-form map,
  for example the `Config` of a proxy. In such a map, a CUE struct stays a map
  and a whole number stays an integer. Before, an HCL block gave a list of one
  map, and a JSON number gave a float.
- The vault CA provider uses the OpenBao API client
  (`github.com/openbao/openbao/api/v2`). The provider name stays `vault`. It
  works with OpenBao servers. The tests run OpenBao 2.7.3.
- The `gcp` auth method of the vault CA provider makes its own login request.
  The `iam` type now needs `service_account_email`.
- The `aws` auth method of the vault CA provider uses the AWS SDK v2. An
  incorrect `max_retries` value is now an error.
- OpenMiso supports Envoy 1.37, 1.38, 1.39 and 1.40. The default is 1.40.2.
  Consul 1.16.3 supported Envoy 1.23 to 1.26. `miso connect envoy` and the
  xDS server reject an Envoy before 1.37.0.
- `/v1/agent/self` reports the gRPC TLS port only when the agent has a
  certificate for gRPC. Before, a server without a gRPC certificate reported
  port 8503, and `miso connect envoy` gave Envoy a bootstrap that it could
  not use.
- `zmake test-envoy-integ` runs the Envoy integration tests in Podman
  containers. Set `CONTAINER_ENGINE=docker` to use Docker.
- `miso connect envoy` stops with an error when the gRPC connection to the
  agent uses TLS and there is no CA. Before, it wrote an empty `trusted_ca`,
  and Envoy did not start. Set `-grpc-ca-file` or `-grpc-ca-path`.
- OpenMiso uses memberlist 0.7.0, serf 0.11.0, raft 1.8.0, raft-wal 0.5.0,
  raft-boltdb 2.4.2, raft-autopilot 0.3.0, go-memdb 1.3.5 and yamux 0.1.2.
  The metrics of these libraries and of OpenMiso go through
  `hashicorp/go-metrics` in place of `armon/go-metrics`.
- OpenMiso uses grpc 1.86.0, go-control-plane 0.15.0 with the Envoy API
  module 1.40, x/net 0.65.0 and the current genproto modules. The escape
  hatches can decode each type of the Envoy API module 1.40, the contrib
  module 1.36 and the rate limit module. These modules do not have the
  trace service types, the squash filter or the generic proxy filter.
- OpenMiso uses prometheus client_golang 1.25.0, miekg/dns 1.1.74,
  fsnotify 1.10.1, gopsutil 3.24.5, go-version 1.9.0, bbolt 1.5.1, go-jose
  2.6.0 and x/oauth2 0.38.0. Other small modules also have new versions. The
  code uses the standard `slices` and `maps` packages in place of
  `golang.org/x/exp`.
- An Envoy extension with a bad version constraint gives the error
  `malformed constraint`, in lower case, from go-version 1.9.0.
- `go-viper/mapstructure/v2` 2.5.0 replaces `mitchellh/mapstructure` in
  OpenMiso and in the `api` module. The decode errors have new text, for
  example `'bind_port' cannot parse value as 'int'`.
- `gohugoio/hashstructure` 1.1.0 replaces the two `mitchellh/hashstructure`
  modules. The values of `ContentHash`, `CustomizationHash` and the cache
  keys change. The prefix of a cluster name with overrides also changes.
- OpenMiso uses the Kubernetes client modules 0.37.4, go-discover 1.5.0,
  `dario.cat/mergo` 1.0.2 and go-oidc 3.22.0. go-discover uses the AWS SDK
  v2 for cloud auto-join.
- The JWT auth method checks a `JWKSURL` when you write the method. The
  check gets the key set and decodes it. A key set with no keys is an
  error.
- `/v1/agent/monitor` and `/v1/agent/metrics/stream` send a response that
  is not compressed.
- The AWS CA provider, `miso login` with `-aws-auto-bearer-token` and the
  AWS Lambda extension use the AWS SDK for Go v2. They get the credentials
  and the region from the same standard sources as before.
- `miso troubleshoot upstreams` writes its table with the standard
  `text/tabwriter`. Two spaces separate the columns. OpenMiso does not use
  `olekukonko/tablewriter`.
- OpenMiso uses hil and consul-net-rpc of 2026. The `api` module uses
  go-hclog 1.6.3, go-rootcerts 1.1.0 and go-uuid 1.0.4. The `sdk` module
  uses go-version 1.9.0, testify 1.12.1 and x/sys 0.51.0.
- The internal gRPC client retries a failed connection to a server for the
  methods that have a retry policy, for example `Subscribe`. Such a call can wait for about 12 seconds before it fails, if its
  deadline permits it. Before, the call failed at once. grpc 1.86 applies
  the retry policy also when no connection is ready.
- A wrong `syslog_facility` name stops the agent start at once with an
  error. Before, the agent tried for 60 seconds.
- OpenMiso uses the TLS and X.509 defaults of Go 1.27. The default cipher
  suites do not include RSA key exchange or 3DES.
- Messages, errors and help text use the name OpenMiso in place of Consul.
  An error for a feature that only Consul Enterprise has now says that
  OpenMiso does not support the feature yet.
- The default DNS domain is `miso.`, so the DNS names end with `.miso`, for
  example `web.service.miso` and `node1.node.dc1.miso`. The server names in
  TLS certificates are `server.<datacenter>.miso`.
- The Connect trust domain is `<cluster-id>.miso`, so the SPIFFE IDs start
  with `spiffe://<cluster-id>.miso/`. The common names of the Connect CA
  certificates end with `.miso`.
- The servers register in the catalog as the service `miso`, so the DNS
  name of the servers is `miso.service.miso`. The serf role tag of a server
  is `miso`.
- The reserved prefix of node and service metadata keys is `miso-`. The
  agent writes `miso-version`, `miso-network-segment` and
  `miso-wan-federation`. The tagged address of a virtual IP is
  `miso-virtual`.
- The stats section of `/v1/agent/self` and of `miso info` is `miso`.
- The name of the built-in Connect CA provider is `miso`, for example
  `connect { ca_provider = "miso" }`. The name of its root certificate is
  "OpenMiso CA Primary Cert".
- The source type of an intention is `miso` in place of `consul`.
- The Envoy dynamic metadata namespace of the client certificate fields
  and the default ext-authz metadata context namespace are `miso`.
- The version is 0.1.0 (ADR-0012). `miso version` prints
  `OpenMiso v0.1.0`. A release build adds the CalVer number as build
  metadata, for example `0.1.0+202612.1`.
- The Envoy extension field `ConsulVersion` is `MisoVersion`. Its version
  constraint checks the OpenMiso version, for example `>= 0.1.0`.
- The syslog tag is `miso`, and the default log file name is `miso.log`.
  `miso debug` writes the log to `miso.log` in the capture.
- The `connect redirect-traffic` flags `-consul-dns-ip` and
  `-consul-dns-port` are `-miso-dns-ip` and `-miso-dns-port`.
- The AWS PCA provider tags the CA with `miso_datacenter` in place of
  `consul_datacenter`. The logger of the `api` client is `miso-api`, and the
  scheme of the internal gRPC targets is `miso://`.
- The protobuf packages are `openmiso.*` in place of `hashicorp.consul.*`,
  so the gRPC method paths change, for example
  `/openmiso.dataplane.DataplaneService/GetSupportedDataplaneFeatures`. The
  peering type URLs use the new names.
- The Envoy stats tags start with `miso.` in place of `consul.`, for example
  `miso.destination.service` and `miso.upstream.datacenter`.
- The `tls ca create` and `tls cert create` commands use the domain `miso`
  by default. They write `miso-agent-ca.pem` and file names such as
  `dc1-server-miso-0.pem`.
- The default `telemetry.metrics_prefix` is `miso`, so the metric names
  start with `miso.` (Prometheus: `miso_`). The Circonus app name is `miso`.
- The environment variables start with `MISO_` in place of `CONSUL_`, for
  example `MISO_HTTP_ADDR`, `MISO_HTTP_TOKEN` and `MISO_GRPC_ADDR`. The
  iptables chains of the transparent proxy are `MISO_PROXY_*` and
  `MISO_DNS_REDIRECT`.
- The HTTP headers start with `X-Miso-` in place of `X-Consul-`, for example
  `X-Miso-Token` and `X-Miso-Index`. The gRPC metadata key of the token is
  `x-miso-token`, and the AWS IAM login headers are `X-Miso-IAM-*`.
- The command is `miso`. The build writes `bin/miso`, and the help text of
  each command uses the new name. The `sdk/testutil` test server runs `miso`
  from `PATH`.
- The Go module path is `github.com/infrashift/openmiso`. The API client is
  `github.com/infrashift/openmiso/api` and the test kit is
  `github.com/infrashift/openmiso/sdk`. The `envoyextensions`, `troubleshoot`
  and `proto-public` packages are now in the main module.
- The `sdk/testutil` test server writes the `tls` block and the
  `initial_management` and `agent_recovery` token names.
- The error for a recursor address that is not valid starts in lower case:
  `invalid recursor address`.

### Removed

- The agent no longer accepts the autopilot settings `redundancy_zone_tag`, `upgrade_version_tag` and `disable_upgrade_migration`. Only Consul Enterprise used them. Now a configuration with one of them gives the error `invalid config key` (ADR-0033).
- `miso operator autopilot set-config` no longer has the flags `-redundancy-zone-tag`, `-upgrade-version-tag` and `-disable-upgrade-migration`. `get-config` no longer shows these settings.
- The autopilot API no longer has the fields `RedundancyZoneTag`, `UpgradeVersionTag` and `DisableUpgradeMigration`. A `PUT` of `/v1/operator/autopilot/configuration` with one of them gets the status 400. The autopilot state no longer has `RedundancyZones`, `Upgrade`, or the `RedundancyZone` and `UpgradeVersion` of each server. These fields were always empty.
- The server no longer has the `Internal.ServiceTopology` RPC endpoint or the `mesh-topology` table of the state store. Only the removed web UI used them.

- The legacy intention table and the code that moved its intentions to service-intentions config entries. The server keeps intentions only in service-intentions config entries. A snapshot with legacy intentions does not restore, and servers no longer send the `ft_si` serf tag (ADR-0002).
- The `Intention` operation of a transaction. The server sees a request with this operation as an empty operation and rejects it.

- The subscribe gRPC endpoint no longer reads the deprecated top-level `Key`, `Partition`, `Namespace` and `PeerName` fields of a request. Give them in `NamedSubject` (ADR-0002).
- The `miso validate` command. Use `miso agent -config <path> -validate-only`.
- The agent does not read the `MISO_INTRO_TOKEN` environment variable. Use `auto_config.intro_token_file`.
- `miso agent` has no flags for settings, for example `-data-dir`, `-server`, `-bind`, `-datacenter`, `-node` or `-retry-join`. Put the value in a configuration file, or use a `@tag` and `-tag key=value` (ADR-0008).
- The `-hcl` and `-config-format` flags of `miso agent` and the
  `-config-format` flag of `miso validate`. The file extension gives the
  format.
- The `alicloud` auth method of the vault CA provider. OpenBao has no
  AliCloud auth plugin.
- The agent no longer sends the deprecated copies of metrics that had a
  second `consul` element, for example `consul.consul.cache.bypass` and
  `consul.consul.state.nodes`. Use the metric without the second element,
  for example `miso.cache.bypass`.
- The deprecated agent settings (ADR-0002). These include the top-level ACL
  settings such as `acl_datacenter`, `acl_master_token` and `acl_token`. They
  also include the top-level TLS settings such as `ca_file`, `verify_incoming`
  and `verify_server_hostname`, and `start_join`, `start_join_wan`,
  `raft_boltdb`, `acl.tokens.master` and `acl.tokens.agent_master`. Use the
  `acl`, `tls`, `retry_join` and `raft_logstore` blocks.
- The `-join` and `-join-wan` flags. Use `-retry-join` and `-retry-join-wan`.
- The old token names of the `/v1/agent/token/` endpoint: `acl_token`,
  `acl_agent_token`, `acl_agent_master_token`, `agent_master` and
  `acl_replication_token`. The agent does not read `agent_master` from a
  persisted token file.
- The deprecated token functions of the `api` package, for example
  `UpdateACLToken` and `UpdateAgentMasterACLToken`.
- The minimum version checks between servers. All servers of a cluster run
  the same OpenMiso release.
- The `-since` flag of `consul debug`. It ran the HashiCorp `hcdiag` tool.
  The `hcdiag` module and the `hcl/v2` module are gone.
- The experimental v2 resource API (ADR-0015). The `pbresource` gRPC service,
  the v2 catalog and mesh types, the resource controllers and the Raft
  resource storage are gone. The `experiments` setting is gone.
- The web UI (ADR-0009). The agent does not serve `/ui/` or `/robots.txt`.
  The `/v1/internal/ui/` endpoints and the UI metrics proxy are gone. The
  settings `ui_config`, `ui`, `ui_dir` and `ui_content_path` are gone. The
  flags `-ui`, `-ui-dir` and `-ui-content-path` are gone.
- Support for Windows, macOS, FreeBSD, NetBSD, OpenBSD and Solaris. OpenMiso
  builds and runs on Linux only (ADR-0003). The Windows service support is
  gone.
- The update check. The agent no longer sends a request to HashiCorp to look
  for a new version. The settings `disable_update_check` and
  `disable_anonymous_signature` are gone (ADR-0014).
- The HashiCorp Cloud Platform (HCP) link (ADR-0014). The `cloud` settings
  and the `CONSUL_HCP_ENABLED` and `HCP_RESOURCE_ID` environment variables are
  gone. The HCP configuration bootstrap, the HCP management token, the `hcp`
  provider of `retry_join` and the SCADA listener are gone too.
- The website, `contributing/`, `grafana/`, `bench/`, the `Dockerfile` and the
  Docker and release scripts in `build-support/`.
- The HashiCorp CI workflows, the release configuration and the `.changelog/`
  entries. One workflow runs `scripts/run.sh ci`.
- `GNUmakefile`. Use `zmake` or `make` with the new `Makefile` and
  `ZMakefile`. `zmake help` lists the targets.
- The old developer documents in `docs/`. The OKF wiki in `.okfw/` holds the
  decisions. New documents go in `docs/` and follow ASD-STE100.
- The archived changelog of Consul is now
  `CHANGELOG-HASHICORP-CONSUL-1.16.3.md`.

### Fixed

- The subject of a new CA from `miso tls ca create` names `OpenMiso` as its
  `O` field, and has no street address. Before, the subject named HashiCorp.
- A health check definition with a duration that is not a text or a number
  gives an error. Before, the decoder ignored it and lost the other value.
- The Go API escapes the ID or the name in the paths of intentions, prepared
  queries and discovery chains. The server reads the escaped path. So a `/` in
  a name does not select another endpoint.
- `miso tls cert create -cli` keeps the `-additional-dnsname` values.
  `miso peering generate-token` removes the spaces around each address of
  `-server-external-addresses`.
- An ingress gateway removes a listener that an operator removes from its
  config entry, and removes its TLS settings after a delete of the entry.
- An API gateway stops to serve its listeners and routes after an operator
  deletes its `api-gateway` and `bound-api-gateway` config entries. Before,
  it kept the deleted configuration until the proxy state restarted.
- A configuration reload of the agent does not race with the goroutines that
  read the configuration.
- A catalog deregister request without node write gives a permission error
  also for a service ID or a check ID that does not exist. Before, the error
  `Unknown service ID` told the token which IDs exist.
- A connect proxy and a terminating gateway remove the trust bundles of a peer
  when the last peering of the service goes away. Before, they kept the CA of
  the deleted peer until the proxy state restarted.
- `Lock.Unlock` and `Semaphore.Release` of the Go API destroy the session that
  the lock or the semaphore made. So `miso lock` does not leave its session
  until the TTL ends. Before, a goroutine destroyed the session later, and a
  program that exited at once stopped the goroutine first.
- `Agent.NodeName` of the Go API is safe when two goroutines call it at the
  same time. Before, the cached name was a data race.
- `Agent.Monitor` of the Go API and `miso monitor` accept a log line of up to
  16 MiB. Before, a line longer than 64 KiB stopped the stream without an
  error.
- The help of `miso acl token update` does not show the deprecated
  `-merge-policies` flag, and the help of `miso acl role read` does not show a
  ROLE argument.
- The server refuses a namespace rule of an auth method without a
  `BindNamespace`, or with a `Selector` that does not compile. Before, the
  server accepted the rule, and the rule did not match a login.
- A `jwt` auth method with a `JWKSURL` or `JWTValidationPubKeys` now obeys `JWTSupportedAlgs`. Before, it ignored the list and accepted each algorithm that the key can verify. If a login now fails with `is not in JWTSupportedAlgs`, add the algorithm of the tokens to the list.
- `JWTSupportedAlgs` of the `jwt` and `oidc` auth methods accepts `EdDSA`. The workload identity tokens of OpenRonin use this algorithm.
- A login works when a namespace rule of the auth method puts the token in another namespace. Before, the login failed with `no such auth method with Name`.
- A health query for a service in a namespace other than `default` now gives the instances to a token with the policy `global-management` or `global-read-only`. Before, the result was empty, and the proxy of a service that such a token registered had no endpoints. The top-level `node` rules of a token in `default` now give read access to the nodes in each namespace. The token also needs read access to the service.
- An update of a login token keeps the namespace of its auth method. Before, a delete of an auth method in another namespace than `default` did not delete a token that had an update.
- `/v1/agent/metrics` and `/v1/agent/metrics/stream` do not show a gauge that has no value now. Before, one such gauge gave the response 500. For example, this occurred on a server that was not the leader.
- The metric `agent.tls.cert.expiry` of an agent without a TLS certificate is now `NaN` in Prometheus. Before, it was 0, as for a certificate that expired.
- The HTTP API accepts the key `private_key` in the config entry `inline-certificate`. Before, it accepted only `PrivateKey`.
- A refresh of a leaf certificate now stops with the agent. Before, its goroutine could continue for up to 10 minutes after the stop.
- When `telemetry.retry_failed_connection` retries the metrics sinks, the agent stop now stops the retries. Before, the retry loop tried again with no wait. It used the CPU and wrote two log lines for each try until the process stopped.
- The error line for a peering that the server cannot mark as terminated gives the error with the key `error`. Before, the line showed the raw `%w` text.
- The debug line for a management token that the server cannot read gives the error with the key `error`. Before, the line showed the raw `%w` text.
- The error line for an RPC with an unknown negotiated protocol gives each value with its correct key. Before, a stray string moved each value to the wrong key.
- The error line of `miso connect proxy` for a unix domain socket config gives its values with keys. Before, the line showed the raw `%+v` text.
- A Connect service or `miso connect proxy` logs the error that stops a watch of the roots, the leaf certificate or the proxy configuration. Before, the watch goroutine dropped the error.
- The access log warnings of the xDS listeners write the error with the key `error`. Before, the error had the key `EXTRA_VALUE_AT_END`.
- The log file continues after a rotation that cannot remove an old log file. Before, the agent wrote no more lines to the log file until a restart.
- At the start of the agent, the log lines that the agent keeps in a buffer go out before the later lines. Before, a later line could go out first.
- `miso exec -datacenter` shows an error when the agent configuration has no datacenter or node name. Before, it stopped with a panic.
- `miso lock` signals its child process through the process handle. Before, a kill after the child stopped could signal a different process with the same ID.
- `miso services export` stores each consumer peer or partition one time. Before, a value that the user gave two times gave two consumers. The read error names the correct partition.
- `miso services register` says that the arguments conflict with `-name`, and `miso services deregister -id` shows the ID in its error.
- `miso config delete -h` shows the flags of the command. The warning of `AllowEnablingPermissiveMutualTLS` names the `miso config list` command.
- `miso agent` logs the second signal and the error of the shutdown.
- Some help texts of `miso catalog`, `miso tls`, `miso login`, `miso lock` and `miso peering` have corrected words.
- `miso kv put -base64` with data that does not decode writes nothing and exits with 1. Before, it wrote a part of the data over the key, said "Success!" and exited with 0.
- `miso debug -output dir/` with a final slash writes `dir.tar.gz`. Before, the command deleted the archive after it wrote it, and still said that it saved the archive.
- `miso debug` stops when `-capture=pprof` is the last target and the agent has no pprof. Before, the command wrote the same warning for all time.
- `miso debug` says "interval must be longer than 5s" for an interval that is too short. Before, the error gave the minimum duration.
- `miso operator raft transfer-leader -id` sends the ID to the server. Before, the command ignored the flag, and the server selected the new leader.
- `miso operator raft list-peers` shows 0 commits when a follower has a higher index than the leader. Before, it showed about 1.8e19 commits.
- `miso operator autopilot state` shows its own help. Before, it showed the help of `get-config`.
- `miso snapshot save -append-filename` and `miso snapshot inspect -kvdetails` show an error for a bad client, a negative `-kvdepth` or a bad KV entry. Before, they stopped with a panic.
- `miso intention create -file -` reads the intention from stdin, as the help says.
- `miso kv put -release` shows the error when the release fails. Before, it showed the key.
- Some usage texts and error texts of `miso kv`, `miso operator`, `miso debug` and `miso snapshot` have corrected words.
- `miso connect envoy` applies the Prometheus TLS flags only to the Prometheus listener, as the flag help says. Before, the `/stats` listener and the ready listener also got TLS and a copy of the secrets, and Envoy did not start.
- `miso connect envoy -register -gateway` with `-sidecar-for` keeps the locality of the sidecar proxy in the gateway registration.
- `miso connect proxy -pprof-addr` sets a timeout for the request headers.
- `miso connect ca get-config` exits with 1 when it cannot format the configuration.
- Some usage texts of `miso connect envoy`, `expose`, `redirect-traffic` and `ca set-config` have corrected words and spaces.
- `miso acl token update` keeps the service identities and the node identities of the token when the command has no identity flags. Before, each such update deleted them.
- `miso acl token update -merge-roles -role-id` links the role by its ID. Before, it put the ID in the name of the link.
- `miso acl binding-rule update` keeps the bind type of the rule when the command has no `-bind-type` flag. Before, each such update changed a `role` rule to `service`, and so changed what the rule grants.
- `miso acl role update` adds a node identity for a node that the role has in a different datacenter. Before, it dropped the new identity. With `-no-merge`, it also accepts an ID prefix.
- `miso acl auth-method create` and `update -no-merge` accept `-config` for a `kubernetes` auth method. Before, the command always asked for the `-kubernetes-host` flag.
- `miso acl set-agent-token config_file_service_registration` without a token says that the command needs the TOKEN argument.
- The `Error resolving policy ID` and `Error resolving role ID` errors of the `miso acl` commands show the ID that the user gave. Some usage texts and help examples of the `miso acl` commands have corrected words.
- `Event.IDToIndex` of the Go API returns 0 for an ID that is not a UUID. Before, it caused a panic. The event watch calls it with IDs from the server.
- `Snapshot.Restore` of the Go API closes the response body. Before, each restore kept its connection open.
- `Connect.IntentionGet` and `Connect.IntentionGetExact` of the Go API return a `StatusError` for an unexpected status. So `IsRetryableError` and `errors.As` find a 500 error from them.
- `Agent.Monitor` and `Agent.MonitorJSON` of the Go API stop the request and the goroutine when the stop channel closes. Before, the goroutine read the endless log stream, or it blocked on a full channel.
- `Agent.NodeName` of the Go API returns an error when the agent response has no node name. Before, it caused a panic.
- The error of `ACL.PolicyDelete` in the Go API contains the text of the server. Before, the function closed the response body before it read the error.
- The errors of `ACL.RulesTranslate` and `ACL.RulesTranslateToken` name Consul 1.4. Before, they named "OpenMiso 1.4", a version that does not exist.
- A value of `MISO_HTTP_SSL_VERIFY` that does not parse, for example `ture`, keeps the check of the server certificate. Before, such a value turned the check off.
- The Go API reads each query metadata header independently. Before, a response with no `X-Miso-LastContact` header gave no cache data: `CacheHit` was false and `CacheAge` was 0. The Connect leaf endpoint of the agent sends such responses.
- `Client.SetHeaders(nil)` of the Go API does not make the next request or `AddHeader` panic.
- A watch plan of the Go API (`api/watch`) does not panic when the plan stops before its first query. The agent and `miso watch` run watch plans.
- The backoff of a watch plan stops at 180 s. Before, after about 42,900 failures in a row, the backoff time overflowed and the watch tried again with no wait.
- `Plan.RunWithClientAndLogger` of the Go API uses the standard logger when the logger is nil. Before, it panicked at the first watch error.
- `Session.RenewPeriodic` of the Go API keeps the old TTL when a renewal returns a TTL that is empty, not valid or 0. Before, the next check returned `ErrSessionExpired` at once. The renewal stopped, but the session was still valid.
- `Semaphore.Acquire` of the Go API returns the error "failed to make contender entry" when the server does not make the entry. Before, the error text ended in `<nil>`.
- The DNS name check rejects a backslash. Before, the agent did not warn about a node, service or tag name with a backslash. The DNS server also put such a node in its NS records. The DNS library reads a backslash as an escape, so the NS record named a different host.
- A DNS node lookup on a client agent tries another server after a server closes the connection, as other reads do. Before, the lookup failed with SERVFAIL.
- The Prometheus endpoint shows the DNS metrics `dns.stale_queries`, `dns.ptr_query` and `dns.domain_query` with their help text after the agent starts. Before, they showed only after their first use, and without help text.
- The agent no longer panics when it builds the Envoy config for a peered upstream whose instances have no peering service meta. A peer cluster sends this data.
- An API gateway removes a listener from Envoy after an operator removes the listener from the gateway. Before, Envoy kept the old listener and its routes until the gateway restarted.
- An API gateway watches its bound gateway config entry one time. Before, each change to the gateway config entry added one more watch, and no code stopped them.
- An API gateway stops the discovery chain watches of a route after the route goes off the gateway. Before, the watches stayed until an update of another route.
- A mesh gateway skips a peer server address that does not parse. Before, the log said that it skipped the address, but Envoy got an empty hostname with port 0.
- A connect proxy in transparent mode keeps its config when an operator deletes the `service-defaults` entry of a destination. Before, the empty response caused a panic, and the proxy got no more config updates.
- A transparent proxy keeps the passthrough addresses of each target of an upstream. Before, an update of one target, for example a failover target, removed the passthrough addresses of the other targets of the upstream.
- A JWT provider with a remote JWKS and a `CacheDuration` now gives that duration to Envoy. Before, Envoy got the nanoseconds of the duration as seconds and kept the keys for too long.
- An API gateway listener with more than one inline certificate now shows the parse error when a certificate has bad hosts. Before, the error showed an empty host list.
- The Vault CA provider does not stop the server when it cannot make a token watcher after a new login. Its log line for a failed new login now has the auth method and the error.
- A service dump of a peer gave the raft index of the local catalog. A query that waited on the services of a peer did not see a change of the peer.
- A node dump wrote the server version into the metadata of the stored node. Now the dump writes the version into a copy of the metadata.
- A catalog query for the instances with a service address gave the raft index 0. A query that waited on the address returned only at its time limit. Now the query gives the index of the services.

- Two or more terminating gateways can name one service. Before, a write or a delete of a destination for that service changed the link of only one gateway. The other gateways then used the wrong kind for the service, and their proxies did not get the destination. Now each gateway link gets the new kind.

- The peer export check of a config entry write counts only service-router, service-splitter and service-resolver entries as discovery chains. Before, a write or a delete of an other kind changed the services of the check. Then the check could miss a chain that is not safe for peers.
- A peering write with a new name and the ID of another peering gives an error. Before, the server stopped. A peering write without a peering also gives an error.
- When the server cannot read the intentions for the service topology, the error gives the cause.
- The error for a service-intentions config entry from `config_entries.bootstrap` when Connect is off starts with a lowercase letter.
- A new server no longer refuses a service-intentions config entry while the leader starts. Before, the write failed until the leader had moved the legacy intentions.

- A node CAS or a check CAS in a transaction (`/v1/txn`) now gives the error of a failed write. Before, a failed node CAS reported success, and a failed check CAS gave no result and no error.
- When the state store holds a federation state or a service-intentions config entry of the wrong type, the error names the stored type.
- `sdk/testutil.TestServer` stops its `miso agent` process at the cleanup of
  the test and when the test binary stops. Before, the agent could continue
  after a failed test. A second call to `Stop` returns the result of the first.
- A `jwt-provider` config entry with a remote JWKS, `DiscoveryType = "STATIC"`
  and a host name in the URI is now an error. Before, Envoy rejected the
  cluster update of the proxy.
- A `jwt-provider` config entry with a local JWKS that is not a JSON Web Key
  Set is now an error. Before, Envoy rejected the listener update of the
  proxy.
- The AWS IAM auth method gives a correct request URL when the STS
  endpoint ends in `/`. Before, the URL had `//`.
- The AWS CA provider does not stop the server with a panic when the PCA
  answers that a request is in progress. It waits and tries again.
- `miso operator usage instances` prints the datacenters in name order.
  Before, the order changed from run to run.
- The test server of the `sdk` module waits for the HTTP API of the agent
  for `ReadyTimeout`, 10 seconds by default. It returns at the first answer.
  Before, it waited 2 seconds in all cases. It gave an error when the agent
  started more slowly.
- The shutdown of a server with WAN federation through mesh gateways always
  ends. Before, it could wait forever: the connection pool waited for its
  reaper while it kept the lock that the reaper needs.
- A gRPC error from the xDS stream or from the ACL login keeps a `%` sign in
  its message.
- The `rpc.server.call` metric records the time of an RPC call that takes
  less than 1 microsecond. Before, it recorded 0.
- Two RPC calls can need a new connection to the same server at the same
  time. Then the second call waits for the dial of the first call. Now it
  returns the dial error, for example a TLS error. Before, it returned only
  "lead thread didn't get connection".
- The RPC connection pool keeps one connection for each datacenter. Before,
  two federated servers with the same node name and LAN address shared one
  connection. An RPC could then go to the wrong datacenter.
- The protocol errors of a config entry write name the ingress gateway and
  listener port, or the service router or splitter, that causes the conflict.
  They also say how to fix it.
- Client agents send the `version` gauge, as servers do.
- A dev agent gives compact JSON in HTTP responses, the same as other agents.
  Use the `pretty` query parameter to get indented JSON.
- The xDS capacity controller no longer stops autopilot. Before, an error in
  the count of the proxies could make the autopilot update of the server count
  wait for up to one minute.
- The health watches of dataplane proxies for another datacenter use the
  event stream when `use_streaming_backend` is on. Before, they always used
  long-poll queries.
- A manual virtual IP update with the same addresses no longer increases the
  Raft indexes of the record and the table. Before, each such update caused a
  new answer to each query that waits on those indexes.
- A transparent proxy starts one health watch for each imported peered
  service, and stops it when the service goes away. Before, each update of the
  imported services started one more watch for each service, and no watch
  stopped.
- The data watches of a proxy stop when the proxy state stops after a panic.
  Before, they continued until the agent stopped.
- The API gateway controller no longer has a data race on the watch set of a
  route with more than one service. The race could stop the server with a
  concurrent map access error.
- A failed CA setup stops its CA provider. Before, each retry of the setup
  with the Vault provider left one more token renewal goroutine.
- A server can join again with a new node name. A late serf event for the old
  name no longer removes the server from the Raft address lookup. Before, the
  event could remove the live leader.
- A fetch error of a proxy service in the catalog config source no longer
  blocks the xDS streams of the server. Before, the end of the stream of that
  proxy blocked each later stream. The source now fetches the service again
  after 5 seconds.
- The receive goroutine of a delta xDS stream stops when the stream handler
  stops. Before, it could stay blocked forever, and each such stream leaked a
  goroutine.
- An alias check of a service on a node that does not exist no longer
  panics.
- `acl policy delete -name` and `acl policy update -name` give an error for a
  policy that does not exist. Before, the command panicked.
- An API gateway or an ingress gateway uses the mesh gateway mode of a peered
  target from the proxy-defaults and service-defaults. In local mode, it sends
  the traffic to its own local mesh gateways. Before, it used the default mode
  and could get no endpoints.
- A terminating gateway trusts the CA roots of a peer for a linked service
  that it exports to that peer. Before, it trusted only the local CA roots,
  and clients in the peered cluster could not connect.
- An API gateway route to a service with a service router uses the default
  subset of the service resolver. Before, the route sent traffic to all
  instances of the service.
- Envoy extensions apply to the public listener of a proxy in permissive
  mTLS mode. Before, the extension failed on the filter chain for traffic
  without mTLS, and Envoy got the listener without the extension. The
  extensions now skip that chain, which has the name `permissive-mtls`.
- An HTTP route that does not compile no longer stops the other routes of
  its API gateway listener. The gateway leaves out the bad route and logs a
  warning. A bad listener also no longer stops the other listeners.
- The delta xDS server sends an endpoint resource again after its cluster
  changes, also when Envoy has not yet ACKed the last endpoint update. Before,
  the proxy could keep a cluster with no endpoints.
- When one upstream stops, the proxy keeps the peer endpoint and trust bundle
  watches that another upstream still uses. Before, the proxy lost the
  endpoints or the trust bundle of the other upstream.
- A proxy in remote mesh gateway mode uses DNS discovery for a remote mesh
  gateway that has a host name as its WAN address. Before, the host name went
  into EDS, and Envoy rejected the endpoints.
- The xDS server rejects a port number that is not in the range 1 to 65535.
  This applies to the `grpc_tls_port` service meta value, a remote JWKS URI
  and an exposed check address. Before, the value wrapped in the 32-bit Envoy
  port field.
- A route that matches a path prefix and rewrites it to a value that ends
  with `/` no longer sends a double `/`. For the prefix `/v1` and the rewrite
  `/`, the path `/v1/a` becomes `/a`, and `/v1` becomes `/`.
- An API gateway `URLRewrite` with an empty `Path` removes the matched
  prefix. Before, it had no effect.
- A remote JWKS cluster without `jwks_cluster` uses `STRICT_DNS`. Before, it
  used `STATIC` with a host name, and Envoy rejected the clusters.
- A remote JWKS cluster prefers IPv4 with `STRICT_DNS` and uses both address
  families with `LOGICAL_DNS`. Before, it used the Envoy default, which
  prefers IPv6.
- With `enable_agent_tls_for_checks`, a check without `tls_server_name`
  verifies the certificate against the host of the check. Before, it used
  the `server_name` or the node name of the agent. Set `tls_server_name` on
  the check to keep the old name.
- A PTR query with no record gets NXDOMAIN from an agent without recursors.
  Before, it got SERVFAIL.
- `debug` captures pprof from an agent with ACLs when `enable_debug` is
  false. The agent then checks the token for `operator:read`, as before.
- A service registration rejects an `Address` or a tagged address that looks
  like an IP address but is not valid, such as `10.0.0.256`. Host names do not
  change.
- A catalog registration with no service name and no service ID gets the
  error `must provide service name`.
- `/v1/txn` rejects a KV operation without a key with 400. Only `get-tree`
  and `delete-tree` accept an empty key, as `/v1/kv` does with `recurse`.
- The WAN flood join joins a server again when its WAN pool status is
  `leaving`, `left` or `failed`. Before, a server that joined again stayed
  failed.
- The WAN flood join puts an IPv6 server address in brackets.
- Peered L7 intentions match an XFCC element that has more fields after its
  URI field, such as DNS. Before, a peered request through a gateway got 403.
- The inbound listener of a gRPC service applies the XFCC rules of HTTP.
  Before, it removed the header, and peered L7 intentions denied each gRPC
  request.
- The peering stream used a new heartbeat context for each heartbeat. A timer
  now resets the heartbeat timeout.
- An ingress gateway with a failover discovery chain and a connection limit
  gets its clusters. Before, the cluster code panicked, and the gateway got no
  clusters.
- A proxy or gateway config value with a wrong type gives a warning, and the
  proxy uses the default value. This also applies to the listeners of an
  ingress or API gateway. Before, the proxy got no clusters, or Envoy
  rejected the clusters because their connect timeout was 0.

### Security

- The HTTP API closes a connection when the client does not send all the request headers in 10 seconds. For HTTPS, the limit is `limits.https_handshake_timeout`. Before, there was no limit, so a slow client could hold its connections.
- A request without its body does not stop a server. Before, a `POST` to
  `/v1/query` with the body `null` stopped the server that a client agent
  used, and the request did not need a token. A server now gives an error
  for each panic in an RPC handler, and it continues.
- The HTTP API refuses `null` as a body or as a list item when an endpoint
  needs an object there.
- `miso tls ca create` and `miso tls cert create` make each file with `O_EXCL`. They do not replace a file that appears after the check, and they do not write through a symlink. The key file has the mode 0600.
- `miso debug` writes its files with the mode 0600 and makes its directories with the mode 0700. Before, other users could read the configuration, the logs and the profiles in the debug output. The command also makes the output directory in one step, so it does not use a directory that already exists.
- `snapshot.Read`, which `miso snapshot inspect` and the restore of a server use, removes its temp file when the snapshot is not correct. Before, the temp file kept a part of the snapshot data, with secrets.
- The public listener of a connect proxy does not go out without its
  authorization filter and its TLS context. Before, a failure of one of
  these steps sent the listener without them. Now the listener update fails.
- The built-in CA provider does not put the CA private key in the error text when the key does not parse. Before, the error of a cross-sign or of a new root CA had the key, and the error can go to the logs.
- CVE-2026-14362: a gossip push/pull message with a false node count does
  not stop the agent. memberlist 0.7.0 has the fix.
- CVE-2026-87106: the RPC server does not allocate the length that a
  message gives before the data arrives. The go-msgpack v2 codec replaces
  the codec of consul-net-rpc. The servers of a cluster must all run this
  version, because the encoding changed. A time that the HTTP API gets from a
  server is now in UTC.
- The HTTP API sets `Content-Type: text/plain; charset=utf-8` and
  `X-Content-Type-Options: nosniff` on each response that does not set a
  type. An error message that repeats the input cannot become HTML
  (CVE-2024-10086).
- The HTTP API limits the size of each request body. The limit is the
  largest of 512 KiB, `limits.kv_max_value_size` and
  `limits.txn_max_req_len`. A larger body gets HTTP 413. The snapshot
  restore endpoint has no limit (CVE-2025-11374, CVE-2025-11375,
  CVE-2026-19113, CVE-2026-105626).
- `PUT /v1/kv/` checks the size of the value also when the request has no
  `Content-Length` (CVE-2025-11374).
- The transaction endpoint checks the ACL token for each session operation.
  The check uses the node of the stored session (CVE-2026-19016).
- The transaction endpoint accepts exactly one operation type in each
  operation. It rejects the internal intention operation, which stopped
  each server when the intention was empty (CVE-2026-135265).
- The transaction endpoint rejects writes to nodes, services and checks
  that a cluster peer owns, also for a management token (CVE-2026-135251).
- `Catalog.Deregister` rejects a request with a peer name. Only cluster
  peering removes peer-imported data (CVE-2026-87107).
- A registration with the node ID of a node that has a different name needs
  `node:write` on both names. Before, a token with write access to one node
  could remove a different node (CVE-2026-87090). A node rename now needs a
  token that can write both the old and the new name.
- A registration or a transaction that changes a stored check needs write
  access to the current owner of the check. A transaction check write uses
  the name of the stored service, not the name in the request
  (CVE-2026-115804).
- `GET /v1/agent/connect/ca/leaf/` checks that the token has
  `service:write` before the agent cache returns a certificate and its
  private key (CVE-2026-105765).
- `GET /v1/agent/connect/ca/roots` keeps one cache entry for the local
  datacenter, for each token. A request for a different datacenter goes to
  the server (CVE-2026-19015).
- `POST /v1/agent/connect/authorize` uses the agent cache only for a target
  service that the agent has in its local state (CVE-2026-19014).
- Both endpoints obey `http_config.use_cache = false` (CVE-2026-19014,
  CVE-2026-19015).
- The Envoy RBAC rules from intentions escape the trust domain, partition,
  namespace and service name. A name with a character such as `.` now
  matches only itself (CVE-2026-88021).
- The Vault CA provider reads an auth method file (`token_path`, `path`,
  `role_id_file_path`, `secret_id_file_path`) only from a directory in the
  new agent setting `connect.ca_auth_file_dirs`. The default is the
  Kubernetes service account directory. Set the setting if the JWT or
  AppRole files are in a different directory (CVE-2026-2808).
- The external gRPC ports close a TCP connection when its client IP address
  has more than `limits.grpc_max_conns_per_client` connections (default 200,
  0 means no limit). A client must complete the TLS and HTTP/2 handshakes in
  `limits.grpc_handshake_timeout` (default 5s). Before, the handshake limit
  was 120s (CVE-2026-15972).
- Mesh proxies normalize the path of each inbound HTTP request before the
  L7 intentions check it. They remove `.` and `..` segments, merge repeated
  slashes, and send a redirect for a path with an escaped slash. The new mesh
  config entry block `http.incoming.request_normalization` can change each
  setting (CVE-2024-10005).
- L7 intention header permissions get `contains` and `ignore_case`. Envoy
  joins the values of a repeated header with `,`. A deny rule with
  `contains` and `ignore_case` also matches `Admin` and `admin,x`
  (CVE-2024-10006).
- The inbound HTTP listener of a mesh proxy and of a terminating gateway no
  longer sends the `x-forwarded-client-cert` elements of the client to the
  service. The service gets one element, for the connection of the client.
  With peered L7 intentions, the service gets no XFCC header.
- The API gateway filter chains of inline certificates use the TLS versions
  and cipher suites of their listener. Before, they used the defaults.
- A stream query returns a stored ACL error at once, and a stored error at
  its timeout. Before, a token that lost its permission got the cached value
  with no error.
- A proxy config with an Envoy escape hatch (`envoy_*_json`,
  `envoy_bootstrap_json_tpl`) or an Envoy extension needs `mesh:write`. This
  applies to service registrations, catalog and transaction writes, and
  `service-defaults`. The key match ignores the letter case, `_` and `-`.

[Unreleased]: https://github.com/infrashift/openmiso/compare/v0.4.5...HEAD
[0.4.5+202612.10]: https://github.com/infrashift/openmiso/compare/v0.4.4...v0.4.5
[0.4.4+202612.9]: https://github.com/infrashift/openmiso/compare/v0.4.3...v0.4.4
[0.4.3+202612.8]: https://github.com/infrashift/openmiso/compare/v0.4.2...v0.4.3
[0.4.2+202612.7]: https://github.com/infrashift/openmiso/compare/v0.4.1...v0.4.2
[0.4.1+202612.6]: https://github.com/infrashift/openmiso/compare/v0.4.0...v0.4.1
[0.4.0+202612.5]: https://github.com/infrashift/openmiso/compare/v0.3.0...v0.4.0
[0.3.0+202612.4]: https://github.com/infrashift/openmiso/compare/v0.2.0...v0.3.0
[0.2.0+202612.3]: https://github.com/infrashift/openmiso/compare/v0.1.1...v0.2.0
[0.1.1+202612.2]: https://github.com/infrashift/openmiso/compare/v0.1.0...v0.1.1
[0.1.0+202612.1]: https://github.com/infrashift/openmiso/compare/1123b47...v0.1.0
