---
x-okfw-id: "01a28bb9-db5b-7b3d-a193-5eff390984a4"
title: "Release procedure"
type: "Guide"
tags:
  - "release"
  - "guide"
x-okfw-created: "2026-12-18T18:35:43-06:00"
x-okfw-timestamp: "2026-12-18T18:35:43-06:00"
description: "The steps to make an OpenMiso release: changelog, gates, SemVer and CalVer tags, reproducible archives and the GitHub release."
---

# Release procedure

This guide gives the steps to make an OpenMiso release. The rules are in [ADR-0012](/decisions/adr-0012-first-release-is-v0-1-0--01a260d90459.md) (the version numbers) and [ADR-0016](/decisions/adr-0016-release-only-tar-gz-archives-for-linux--01a2610349ea.md) (the archives). The first release, v0.1.0 (`0.1.0+202612.1`), used these steps on 2026-12-19.

## Before you start

- The `openmiso` branch is clean, and the last CI run of the branch passed.
- `version/VERSION` holds the SemVer number of the release, with no `-dev` suffix.
- Use the date in UTC for all the steps. `zmake calver` prints the CalVer number for this month.

## Steps

1. In `CHANGELOG.md`, change the items under `## [Unreleased]` into a release section `## [SEMVER+CALVER] - YYYY-MM-DD`. Put a new empty `## [Unreleased]` section above it. Add the link definition of the release. Change the `[Unreleased]` link so that it compares the new SemVer tag with `HEAD`.
2. Update this wiki: the [roadmap](/roadmap--01a260d9041a.md) and the daily note.
3. Run `zmake verify`. Repeat the change and the gates until all the gates pass.
4. Commit the change with the message `Release vSEMVER (CALVER)`.
5. Put two annotated tags on the release commit: `git tag -a vSEMVER` and `git tag -a CALVER`. To sign the tags, use `-s`. The SSH signing key must be in the SSH agent, because the key has a passphrase. The tags of v0.1.0 have no signature. The clone can hold a Consul tag with the same name, for example `v0.2.0`, from the `origin` remote. Make sure that the `openmiso` remote does not have the tag. Then replace the local tag with `-f`.
6. Run `zmake dist`. The build reads the CalVer tag on `HEAD`. Do the step two times and compare the `SHA256SUMS` files. The two files must be the same (the archives are reproducible).
7. Extract the `linux/amd64` binary and run `miso version`. It must show `SEMVER+CALVER` and the commit of the release, with no `-dirty` suffix.
8. Push the branch and the two tags to the `openmiso` remote only: `git push openmiso openmiso vSEMVER CALVER`. Never push to `origin`, because it is the HashiCorp repository.
9. Wait until the CI run of the release commit passes.
10. Make the GitHub release from the SemVer tag. Attach the two archives and the `SHA256SUMS` file from `pkg/dist`. The release notes are the section of the release in `CHANGELOG.md`.

## After the release

- If `version/VERSION` must change for the next release, change it in a new commit after the release commit.
- A fix after a release goes under `## [Unreleased]`. Do not change the section of a release that has a tag.
