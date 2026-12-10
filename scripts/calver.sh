#!/usr/bin/env bash
# Print a CalVer release number in the form YYYYMM.N.
#
# YYYYMM is the year and the month in UTC. N starts at 1 in each month. N
# increases by 1 for each release in that month. Git tags keep the numbers:
# a release has the SemVer tag (for example v0.1.0) and the CalVer tag (for
# example 202612.1) on the same commit.
#
# Usage:
#   calver.sh current   Print the CalVer tag on HEAD. Print nothing if HEAD
#                       has no CalVer tag.
#   calver.sh next      Print the CalVer number for a release in this month.
set -euo pipefail

case "${1:-}" in
current)
    git tag --points-at HEAD |
        { grep -E '^[0-9]{6}\.[1-9][0-9]*$' || true; } |
        sort -t. -k1,1n -k2,2n | tail -n 1
    ;;
next)
    month=$(TZ=UTC0 date +%Y%m)
    last=$(git tag --list "${month}.*" |
        { grep -E "^${month}\.[1-9][0-9]*$" || true; } |
        cut -d. -f2 | sort -n | tail -n 1)
    echo "${month}.$((${last:-0} + 1))"
    ;;
*)
    echo "usage: $0 current|next" >&2
    exit 2
    ;;
esac
