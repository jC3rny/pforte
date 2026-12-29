# SPDX-License-Identifier: AGPL-3.0-only
# Copyright (C) 2026 Jan Černý
#
# The only entry point for building and checking pforte. Everything runs in containers, so the host
# needs Docker and make, nothing else. The exceptions are check-pf and integration, which test with
# the pf of macOS and need only what macOS has. Start with `make help`.

SHELL := /bin/bash
.DEFAULT_GOAL := help

# Binaries to build: each name is a directory under cmd/. A new binary is one more word here.
BINARIES := pfortectl pforte

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
DIST ?= dist

# Time stamp of the files in the release archives: the commit, so that a rebuild gives the same bytes.
SOURCE_DATE_EPOCH ?= $(shell git log -1 --format=%ct 2>/dev/null || echo 0)

# FRESH=--no-cache rebuilds every layer; `make fresh` sets it.
FRESH ?=
DOCKER_BUILD = docker build --progress=plain $(FRESH)
# Repeats only the named stage. Docker does not accept it together with --no-cache, which covers it.
uncached = $(if $(FRESH),,--no-cache-filter=$(1))

GO_IMAGE = $(shell sed -n 's/^FROM \(golang:[^ ]*\) AS deps$$/\1/p' Dockerfile)

.PHONY: help lint vulncheck test build dist check-pf integration golden fresh

help: ## Show the targets
	@awk -F ':.*## ' '/^[a-z-]+:.*## / { printf "  %-12s %s\n", $$1, $$2 }' Makefile
	@printf '\nVariables: VERSION=%s DIST=%s\n' '$(VERSION)' '$(DIST)'

lint: ## Check Go code, scripts, workflows, licences and that pfortectl is stdlib-only
	$(DOCKER_BUILD) --target=lint-files .
	$(DOCKER_BUILD) --target=stdlib-only .
	$(DOCKER_BUILD) --target=licenses --build-arg BINARIES='$(BINARIES)' .
	$(DOCKER_BUILD) --target=lint .

# The scan stage never comes from the cache: the vulnerability database changes, the source does not.
vulncheck: ## Look for known vulnerabilities in reachable code
	$(DOCKER_BUILD) $(call uncached,vulncheck) --target=vulncheck .

# The test stage never comes from the cache, otherwise the counts would not be printed.
test: ## Run all tests with the race detector and print the counts
	$(DOCKER_BUILD) $(call uncached,test) --target=test .

build: ## Build the darwin binaries for arm64 and amd64 into DIST
	$(DOCKER_BUILD) --target=artifacts --build-arg VERSION='$(VERSION)' \
		--build-arg BINARIES='$(BINARIES)' --output type=local,dest='$(DIST)' .

dist: ## Build the release archives and SHA256SUMS into DIST
	$(DOCKER_BUILD) --target=archives --build-arg VERSION='$(VERSION)' \
		--build-arg BINARIES='$(BINARIES)' --build-arg SOURCE_DATE_EPOCH='$(SOURCE_DATE_EPOCH)' \
		--output type=local,dest='$(DIST)' .

check-pf: ## Let pfctl parse the sample rules, loads nothing (macOS, after make build)
	/bin/bash scripts/check-pf.sh '$(DIST)'

# Changes the firewall of the machine. The script refuses to run anywhere but on a GitHub runner.
integration: ## Test the root helper with the real pf (GitHub macOS runner only)
	/bin/bash scripts/integration-macos.sh '$(DIST)'

golden: ## Rewrite the golden pf samples from the renderer, then review the diff
	docker run --rm --network none -v '$(CURDIR)':/src -w /src '$(GO_IMAGE)' \
		go test ./internal/render -run TestGolden -update

fresh: ## Run lint, vulncheck, test, build and dist without the layer cache
	$(MAKE) lint vulncheck test build dist FRESH=--no-cache
