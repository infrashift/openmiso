# OpenMiso build. zmake reads the ZMakefile, which has the same targets in
# modern mode. GNU Make reads this file. "zmake parity" proves that they agree.
# SPDX-License-Identifier: MPL-2.0

# The pinned toolchain from tools.lock is in .tools/ (zmake tools-install).
# Set a variable on the command line to use another binary.
SHELL := bash
TOOLS ?= $(shell pwd)/.tools
GO ?= $(TOOLS)/go/bin/go
GOLANGCI_LINT ?= $(TOOLS)/bin/golangci-lint
OKFW ?= $(TOOLS)/bin/okfw
SEMSCOPE ?= $(TOOLS)/bin/semscope
LEXISCOPE ?= $(TOOLS)/bin/lexiscope
ZMAKE ?= $(TOOLS)/bin/zmake
WHAC ?= $(TOOLS)/bin/whac
SHELLCHECK ?= $(TOOLS)/bin/shellcheck
GOVULNCHECK ?= $(TOOLS)/bin/govulncheck
GOTESTSUM ?= $(TOOLS)/bin/gotestsum
export PATH := $(TOOLS)/go/bin:$(TOOLS)/bin:$(PATH)
export GOTOOLCHAIN := local

# BINARY is the name of the program (ADR-0004).
BINARY := miso
GO_MODULE := github.com/infrashift/openmiso
GIT_COMMIT := $(shell git rev-parse HEAD)
GIT_DIRTY := $(if $(shell git status --porcelain),+CHANGES)
BUILD_DATE ?= $(shell TZ=UTC0 git show -s --format=%cd --date=format-local:'%Y-%m-%dT%H:%M:%SZ' HEAD)
# CALVER is the CalVer number of a release (YYYYMM.N). The default is the
# CalVer tag on HEAD. The build puts it in the version as SemVer build metadata.
CALVER ?= $(shell scripts/calver.sh current)
GO_LDFLAGS := -X $(GO_MODULE)/version.GitCommit=$(GIT_COMMIT)$(GIT_DIRTY) -X $(GO_MODULE)/version.BuildDate=$(BUILD_DATE) -X $(GO_MODULE)/version.VersionMetadata=$(CALVER)
GO_TAGS ?=
CGO_ENABLED ?= 0
# DIST_ARCHES are the Linux architectures of a release (ADR-0016).
DIST_ARCHES := amd64 arm64
# GOTEST_GROUP selects the package groups of ci/test-core.json for "test".
GOTEST_GROUP ?= agent consul command connect quick
# VULN_STRICT=1 makes "vuln" fail on a reachable vulnerability (Phase 4).
VULN_STRICT ?= 0
# VULN_MODE=binary makes "vuln" scan the built program, not the source of the
# main module. It needs 0.2 GB of memory, not 17 GB.
VULN_MODE ?= source
HELP_FILE := Makefile

.DEFAULT_GOAL := help

.PHONY: help tools tools-install parity shellcheck fmt vet lint-go lint-code
.PHONY: lint-docs secrets licenses vuln wiki changelog calver layering tidy tidy-check
.PHONY: generate proto envoy-packages deep-copy dev test test-quick test-modules test-envoy-integ test-oidc missing loc clean
.PHONY: version verify ci dist

## help: list the targets
help:
	@grep -E '^## ' $(HELP_FILE) | sed -e 's/^## /  /'

## tools: compare the installed tools with tools.lock
tools:
	scripts/check-tools.sh

## tools-install: install the pinned toolchain from tools.lock into .tools/ (Linux amd64)
tools-install:
	scripts/install-tools.sh

## parity: prove that the Makefile and the ZMakefile agree
parity:
	MAKE_CMD=make ZMAKE_CMD="$(ZMAKE)" scripts/check-make-parity.sh

## shellcheck: lint the shell scripts
shellcheck:
	$(SHELLCHECK) -x scripts/*.sh

## fmt: fail if gofmt would change a Go file
fmt:
	GO="$(GO)" scripts/check-gofmt.sh

## vet: run go vet on each Go module
vet:
	GO="$(GO)" scripts/vet.sh

## lint-go: run strict golangci-lint on the changed lines of each Go module
lint-go:
	GO="$(GO)" GOLANGCI_LINT="$(GOLANGCI_LINT)" scripts/lint-go.sh

## lint-code: check Go code against NASA Power of 10 with semscope (ratchet)
lint-code:
	GO="$(GO)" SEMSCOPE="$(SEMSCOPE)" scripts/lint-code.sh

## lint-docs: check Markdown, the wiki and Go comments against ASD-STE100 with lexiscope (ratchet)
lint-docs:
	GO="$(GO)" LEXISCOPE="$(LEXISCOPE)" scripts/lint-docs.sh

## secrets: scan changed lines and the fork history for secrets with whac; write SARIF to bin/reports
secrets:
	GO="$(GO)" WHAC="$(WHAC)" scripts/secrets.sh

## licenses: check that each Go module dependency has an open source license (ADR-0001); write the list to bin/reports
licenses:
	GO="$(GO)" scripts/licenses.sh

## vuln: report reachable vulnerabilities with govulncheck (VULN_STRICT=1 fails on one)
vuln:
	GO="$(GO)" GOVULNCHECK="$(GOVULNCHECK)" VULN_STRICT=$(VULN_STRICT) VULN_MODE=$(VULN_MODE) scripts/vuln.sh

## wiki: check the OKF wiki schema and links
wiki:
	$(OKFW) validate --all
	scripts/check-wiki-links.sh

## changelog: check that CHANGELOG.md obeys Keep a Changelog 1.1.0 and the version rules
changelog:
	scripts/check-changelog.sh CHANGELOG.md

## calver: print the CalVer number for a release in this month
calver:
	@scripts/calver.sh next

## layering: check that the api and sdk modules import no package of the main module
layering:
	GO="$(GO)" scripts/check-layering.sh

## tidy: tidy the go.mod files of each module
tidy:
	GO="$(GO)" scripts/tidy.sh

## tidy-check: fail if go mod tidy would change a go.mod or go.sum file
tidy-check:
	GO="$(GO)" scripts/check-tidy.sh

## generate: run go generate on the main module
generate:
	$(GO) generate ./...

## proto: generate the protobuf bindings with buf
proto:
	build-support/scripts/protobuf.sh

## envoy-packages: import each Envoy protobuf package in the xds packages
envoy-packages:
	PATH="$(TOOLS)/go/bin:$$PATH" GOTOOLCHAIN=local scripts/envoy-packages.sh

## deep-copy: generate the DeepCopy methods with deep-copy
deep-copy:
	for pkg in agent/structs agent/proxycfg agent/config; do PATH="$(TOOLS)/bin:$(TOOLS)/go/bin:$$PATH" GOTOOLCHAIN=local bash $$pkg/deep-copy.sh || exit 1; done

## dev: build bin/$(BINARY) for this machine
dev:
	CGO_ENABLED=$(CGO_ENABLED) $(GO) build -trimpath -ldflags "$(GO_LDFLAGS)" -tags "$(GO_TAGS)" -o bin/$(BINARY) .

## test: run the unit tests of the GOTEST_GROUP package groups
test: dev
	GO="$(GO)" GOTESTSUM="$(GOTESTSUM)" GO_TAGS="$(GO_TAGS)" scripts/test.sh $(GOTEST_GROUP)

## test-quick: run the unit tests of the quick package group
test-quick: dev
	GO="$(GO)" GOTESTSUM="$(GOTESTSUM)" GO_TAGS="$(GO_TAGS)" scripts/test.sh quick

## test-modules: run the unit tests of each Go module other than the main module
test-modules: dev
	GOTESTSUM="$(GOTESTSUM)" scripts/test-modules.sh

## test-envoy-integ: run the Envoy integration cases in containers (ENVOY_VERSION, ENVOY_CASES)
test-envoy-integ: dev
	GO="$(GO)" scripts/test-envoy-integ.sh $(ENVOY_CASES)

## test-oidc: run the OIDC and JWT auth method tests against Ory Hydra in a container
test-oidc:
	GO="$(GO)" scripts/test-oidc.sh

## missing: list the packages that no test group covers
missing:
	GO="$(GO)" scripts/missing.sh ci/test-core.json

## loc: count the lines of code by group
loc:
	scripts/loc-report.sh

## clean: remove build artifacts
clean:
	rm -rf bin/ pkg/

## version: print the version that a build puts in the binary
version:
	@scripts/version.sh $(CALVER)

## verify: run every local quality gate
verify: tools parity shellcheck fmt vet lint-go lint-code lint-docs secrets licenses wiki changelog layering tidy-check missing dev test-quick test-modules

## ci: the CI workflow: every quality gate and the vulnerability report (run tools-install first)
ci: verify vuln

## dist: build the Linux release archives (tar.gz) and their SHA256SUMS in pkg/dist (ADR-0016)
dist:
	for arch in $(DIST_ARCHES); do CGO_ENABLED=$(CGO_ENABLED) GOOS=linux GOARCH=$$arch $(GO) build -trimpath -ldflags "$(GO_LDFLAGS)" -tags "$(GO_TAGS)" -o pkg/linux_$$arch/$(BINARY) . || exit 1; done
	scripts/dist.sh $(BINARY) "$$(scripts/version.sh $(CALVER))" $(DIST_ARCHES)

# pkg/linux_ARCH/$(BINARY) builds a release binary for Linux on ARCH.
pkg/linux_%/$(BINARY):
	CGO_ENABLED=$(CGO_ENABLED) GOOS=linux GOARCH=$* $(GO) build -trimpath -ldflags "$(GO_LDFLAGS)" -tags "$(GO_TAGS)" -o $@ .
