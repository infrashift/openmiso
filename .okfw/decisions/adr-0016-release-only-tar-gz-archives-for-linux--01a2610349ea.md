---
x-okfw-id: "01a26103-49ea-723c-9116-c6bc3f5a7dd5"
title: "ADR-0016: Release only tar.gz archives for Linux"
type: "ADR"
tags:
  - "adr"
  - "release"
x-okfw-created: "2026-12-10T11:32:15-06:00"
x-okfw-timestamp: "2026-12-10T11:32:15-06:00"
description: "A release has tar.gz archives for linux/amd64 and linux/arm64 only, with no distribution packages."
---

# ADR-0016: Release only tar.gz archives for Linux

# ADR-0016: Release only tar.gz archives for Linux

**Status:** Accepted
**Date:** 2026-12-10

## Context

Consul 1.16.3 released zip archives for Linux, Windows, macOS, FreeBSD and Solaris. It also released rpm and deb packages and Docker images. HashiCorp tools in `.release/` and `build-support/` made them. Phase 0 removed `.release/`. OpenMiso builds for Linux only ([ADR-0003](/decisions/adr-0003-linux-only--01a260d90429.md)).

## Decision

- A release has one `tar.gz` archive for each platform: `linux/amd64` and `linux/arm64`. Each archive holds the `miso` binary, `LICENSE` and `CHANGELOG.md`.
- The archive name is `miso_<version>_linux_<arch>.tar.gz`, for example `miso_0.1.0+202612.1_linux_amd64.tar.gz`.
- A `SHA256SUMS` file lists the checksum of each archive. Its name is `miso_<version>_SHA256SUMS`.
- The archives are reproducible. The time of each file is the time of the release commit, the owner is root, and gzip writes no name and no time. Two builds of the same commit give the same bytes.
- There are no rpm packages, no deb packages, no other distribution packages and no container images.
- There are no releases for Windows or macOS.
- A `dist` task in the `Makefile` and the `ZMakefile` makes the archives. Phase 3 adds it, with the version ([ADR-0012](/decisions/adr-0012-first-release-is-v0-1-0--01a260d90459.md)).

## Consequences

- An operator installs OpenMiso from the archive and writes the systemd unit. The documents give an example unit.
- A distribution can make its own package from the archive.
