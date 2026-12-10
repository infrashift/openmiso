#!/usr/bin/env bash
# Print the version that a build puts in the binary.
# Usage: scripts/version.sh [CALVER]
# The version comes from version/VERSION, for example "1.16.3" or
# "0.1.0-dev". The optional CalVer number (YYYYMM.N) becomes the SemVer build
# metadata, for example "0.1.0+202612.1" (ADR-0012).
# SPDX-License-Identifier: MPL-2.0
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
version="$(tr -d '[:space:]' < "$root/version/VERSION")"
metadata="${1:-}"

if [[ -n "$metadata" ]]; then
  echo "${version}+${metadata}"
else
  echo "${version}"
fi
