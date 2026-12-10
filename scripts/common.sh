#!/usr/bin/env bash
# Shared values for the gate scripts. Source this file. Do not run it.
# SPDX-License-Identifier: MPL-2.0

# fork_base is the Consul 1.16.3 commit where the OpenMiso fork starts. The
# ratchet checks only the lines that changed after this commit.
# shellcheck disable=SC2034
fork_base="${FORK_BASE:-1123b47}"

# go_modules lists the Go modules that the gates check. The modules under
# test/integration need Docker. The gates do not check them.
# shellcheck disable=SC2034
read -r -a go_modules <<<"${GO_MODULES:-. api sdk envoyextensions troubleshoot proto-public tools}"

# gen_re matches the paths of generated Go files: protobuf, rpc glue,
# deep-copy and mockery output.
# shellcheck disable=SC2034
gen_re='(\.pb\.go|\.pb\.binary\.go|\.gen\.go|\.deepcopy\.go|(^|/)mock_[^/]*\.go)$'
