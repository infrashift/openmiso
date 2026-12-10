#!/usr/bin/env bash
# Check that a changelog obeys Keep a Changelog 1.1.0 and the OpenMiso
# version rules (ADR-0012).
#
# The rules:
#   - Line 1 is "# Changelog".
#   - The file has the fork notice: "hard fork of HashiCorp Consul 1.16.3" and
#     "MPL-2.0".
#   - The first release section is "## [Unreleased]".
#   - Each other release section is "## [SEMVER+CALVER] - YYYY-MM-DD", for
#     example "## [0.1.0+202612.1] - 2026-12-15". CALVER is YYYYMM.N.
#   - Each change group is one of: Added, Changed, Deprecated, Removed,
#     Fixed, Security.
#   - Each release section has a link definition, for example
#     "[0.1.0+202612.1]: https://...".
#   - Dates go down from the top of the file to the bottom.
#
# Usage: check-changelog.sh CHANGELOG.md
set -euo pipefail

file=${1:?usage: $0 CHANGELOG.md}
[[ -f $file ]] || { echo "FAIL  $file is missing" >&2; exit 1; }

semver='(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?'
calver='[0-9]{4}(0[1-9]|1[0-2])\.[1-9][0-9]*'
release_re="^## \[(${semver}\+${calver})\] - ([0-9]{4}-[0-9]{2}-[0-9]{2})$"
group_re='^### (Added|Changed|Deprecated|Removed|Fixed|Security)$'

errors=0
fail() {
    echo "FAIL  $file:$1: $2" >&2
    errors=$((errors + 1))
}

[[ $(head -n 1 "$file") == "# Changelog" ]] || fail 1 'line 1 must be "# Changelog"'
grep -q 'hard fork of HashiCorp Consul 1.16.3' "$file" || fail 1 'the fork notice is missing'
grep -q 'MPL-2.0' "$file" || fail 1 'the fork notice must name the MPL-2.0 license'

sections=()
first_h2=""
last_date="9999-99-99"
n=0
while IFS= read -r line || [[ -n $line ]]; do
    n=$((n + 1))
    case $line in
    "## "*)
        if [[ -z $first_h2 ]]; then
            first_h2=$line
            if [[ $line == "## [Unreleased]" ]]; then
                sections+=("Unreleased")
                continue
            fi
            fail "$n" 'the first section must be "## [Unreleased]"'
        fi
        if [[ $line =~ $release_re ]]; then
            sections+=("${BASH_REMATCH[1]}")
            date=${BASH_REMATCH[${#BASH_REMATCH[@]} - 1]}
            [[ $date < "$last_date" || $date == "$last_date" ]] ||
                fail "$n" "the date $date is newer than the release above it"
            last_date=$date
        else
            fail "$n" "a release heading must be \"## [SEMVER+YYYYMM.N] - YYYY-MM-DD\": $line"
        fi
        ;;
    "### "*)
        [[ $line =~ $group_re ]] ||
            fail "$n" "a change group must be Added, Changed, Deprecated, Removed, Fixed or Security: $line"
        ;;
    esac
done <"$file"

[[ -n $first_h2 ]] || fail 1 'the file has no "## [Unreleased]" section'

for section in "${sections[@]}"; do
    grep -qF "[$section]: " "$file" || fail 1 "the link definition \"[$section]: <url>\" is missing"
done

if ((errors > 0)); then
    echo "FAIL  $errors changelog problem(s)" >&2
    exit 1
fi
echo "PASS  $file obeys Keep a Changelog 1.1.0 (${#sections[@]} section(s))"
