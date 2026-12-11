#!/usr/bin/env bash
# Make the release archives from the Linux binaries (ADR-0016).
#
# Usage: scripts/dist.sh BINARY VERSION ARCH...
#
# Each pkg/linux_ARCH/BINARY must exist before you start the script. For each
# ARCH, the script writes pkg/dist/BINARY_VERSION_linux_ARCH.tar.gz. The
# archive holds the binary, LICENSE and CHANGELOG.md. The script also writes
# pkg/dist/BINARY_VERSION_SHA256SUMS with the SHA-256 sum of each archive.
#
# The archives are reproducible. The time of each file is the time of the
# HEAD commit, the owner is root, and gzip writes no name and no time.
# SPDX-License-Identifier: MPL-2.0
set -euo pipefail

if [[ $# -lt 3 ]]; then
  echo "usage: $0 BINARY VERSION ARCH..." >&2
  exit 2
fi

binary="$1"
version="$2"
shift 2

root="$(git rev-parse --show-toplevel)"
epoch="$(git -C "$root" log -1 --format=%ct)"
out="$root/pkg/dist"
mkdir -p "$out"
# Delete only the old archives and sum files. Keep all other files.
find "$out" -maxdepth 1 -type f \( -name '*.tar.gz' -o -name '*_SHA256SUMS' \) -delete

for arch in "$@"; do
  bindir="$root/pkg/linux_${arch}"
  if [[ ! -x "$bindir/$binary" ]]; then
    echo "dist: $bindir/$binary is missing. Build it first." >&2
    exit 1
  fi
  archive="$out/${binary}_${version}_linux_${arch}.tar.gz"
  tar --sort=name --owner=0 --group=0 --numeric-owner --mtime="@${epoch}" \
    --mode='a+rX,u+w,go-w' -cf - \
    -C "$bindir" "$binary" -C "$root" LICENSE CHANGELOG.md | gzip -n -9 > "$archive"
  echo "dist: $archive"
done

(cd "$out" && sha256sum -- *.tar.gz > "${binary}_${version}_SHA256SUMS")
echo "dist: $out/${binary}_${version}_SHA256SUMS"
