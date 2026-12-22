# OpenMiso

[![License: MPL 2.0](https://img.shields.io/badge/License-MPL_2.0-brightgreen.svg)](LICENSE)

OpenMiso is a service discovery and service mesh system for Linux. The
command is `miso`.

OpenMiso is a hard fork of HashiCorp Consul 1.16.3 (commit `1123b47`). This
is the last Consul release under the Mozilla Public License 2.0. OpenMiso
does not merge changes back from Consul, and it does not use code from a
later Consul release or from Consul Enterprise. HashiCorp does not support
or endorse OpenMiso.

> [!WARNING]
> **OpenMiso is an experimental project.**
>
> Do not use OpenMiso on an important system. Each release can change the
> API, the configuration and the data formats. A release can be incompatible
> with the release before it. There is no support and no guarantee. Use
> OpenMiso only to test and to learn. You accept all the risk.

## Features

- **Service discovery**: services register with an agent. Other services
  find them through DNS (`web.service.miso`) or through the HTTP API.
- **Health checks**: the agents run health checks. Discovery does not send
  traffic to a service that fails its checks.
- **Key/value store**: an HTTP API keeps configuration data and metadata.
- **Service mesh**: Envoy proxies give mutual TLS between services. The
  intentions set which service can connect to which service.
- **Datacenters**: one cluster can have many datacenters, and clusters can
  connect through cluster peering.

## Differences from Consul 1.16.3

- The names are new: the `miso` command, the `MISO_*` environment
  variables, the `X-Miso-*` HTTP headers, the `miso.` metric prefix and the
  `.miso` DNS domain. The ports are the same.
- OpenMiso cannot read Consul data and cannot join a Consul cluster.
- OpenMiso runs only on Linux. It has no web UI and no HCP link.
- The fork fixes the known Consul CVEs and many Consul bugs.

[`CHANGELOG.md`](CHANGELOG.md) lists each change.

## Install

Each release has one `tar.gz` archive for `linux/amd64` and one for
`linux/arm64`, and a `SHA256SUMS` file. Make sure that the checksum is
correct, then extract the `miso` binary:

```sh
sha256sum -c --ignore-missing miso_0.3.0+202612.4_SHA256SUMS
tar -xzf miso_0.3.0+202612.4_linux_amd64.tar.gz miso
./miso version
```

To start one agent for a test, use the dev mode. Do not use the dev mode for
a live cluster, because it keeps no data on disk:

```sh
./miso agent -dev
./miso members
```

For an agent in a live cluster, put the configuration in `/etc/miso.d` and
the data in `/opt/miso`.

## Build

The build needs the pinned tools in `.tools/`. Install them one time:

```sh
make tools-install
make dev        # builds bin/miso
make verify     # runs the quality gates and the quick tests
make dist       # builds the release archives in pkg/dist
```

`make help` lists all tasks. `zmake` reads the same tasks from the
`ZMakefile`.

## Project records

The wiki in [`.okfw/`](.okfw/index.md) keeps the decisions (ADRs), the
roadmap, the CVE register, the bug register and the metrics.

## License

OpenMiso uses the Mozilla Public License 2.0. See [`LICENSE`](LICENSE) and
[`NOTICE.md`](NOTICE.md). The source files keep the HashiCorp copyright
lines.
