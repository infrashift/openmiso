# Envoy integration tests

## Overview

These tests make sure that OpenMiso gives a correct configuration to a real
Envoy. Each `case-*` directory is one test case. A case starts a `miso`
agent, Envoy proxies and test services in containers. Then
[Bats](https://github.com/bats-core/bats-core) tests in `verify.bats` examine
the result.

The default container engine is Podman. Set `CONTAINER_ENGINE=docker` to use
Docker.

## Run the tests

Run the commands from the root of the repository.

```console
zmake test-envoy-integ
```

This command builds `bin/miso` and runs a short list of cases with the newest
supported Envoy. `scripts/test-envoy-integ.sh` holds the list.

To run other cases or another Envoy version, give the case directories and the
version:

```console
zmake test-envoy-integ ENVOY_CASES="case-basic case-lua" ENVOY_VERSION=1.37.11
```

The [Envoy version matrix](../../../../.okfw/architecture/envoy-version-matrix--01a2686e64bf.md)
in the wiki lists the supported versions.

## Settings

- `ENVOY_VERSION`: the Envoy version of the proxies.
- `XDS_TARGET`: `server` or `client`. With `server`, one `miso` server
  serves the xDS data. With `client`, a client agent serves the xDS data and
  a separate server holds the catalog. The default is `server`.
- `CONTAINER_ENGINE`: the container program. The default is `podman`.
- `IMAGE_REGISTRY`: the registry of the public images. The default is
  `docker.io`.
- `DEBUG=1`: show each command that `run-tests.sh` runs.

## How the tests work

1. `main_test.go` finds each `case-*` directory and runs `run-tests.sh` for
   each case.
2. `suite_setup` in `run-tests.sh` builds these images:
   - `miso:local` from `bin/miso` (`Containerfile-miso`)
   - `miso-dev-envoy:<version>`, an Envoy image with `miso`
     (`Containerfile-miso-envoy`)
   - `bats-verify` (`Containerfile-bats`)
   - `test-sds-server` (`test-sds-server/Containerfile`)
3. For each case, `run-tests.sh` copies the `*.hcl` files of the case into
   the agent configuration. Then it runs `setup.sh`, starts the services in
   `REQUIRED_SERVICES` and runs `verify.bats`.
4. A case with `vars.sh` sets variables for the case. A case with
   `capture.sh` collects data after the test and before the containers stop.
5. A case can have a `primary`, `secondary`, `alpha` or `ap1` directory for
   each datacenter, peer or partition.

## Find a failure

- `run-tests.sh` writes the container logs of a failed case to
  `workdir/logs/<case>/<envoy version>/`.
- To keep the containers after a failure, add `sleep 9999` to the test in
  `verify.bats`. Then examine the containers with `podman ps` and
  `podman logs`.
