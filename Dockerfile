# SPDX-License-Identifier: AGPL-3.0-only
# Copyright (C) 2026 Jan Černý
#
# Build environment of pforte, driven by the Makefile. No image is published from it.
#   make lint       docker build --target=<stage> .  for stdlib-only, licenses, lint-files and lint
#   make vulncheck  docker build --target=vulncheck .
#   make test       docker build --target=test .
#   make build      docker build --target=artifacts --output type=local,dest=dist .
#   make dist       docker build --target=archives --output type=local,dest=dist .
# The Go version of the binaries is the one of the image below. go.mod names the oldest one that may
# build the module, so a newer image works before go.mod follows. The other way round fails.

# deps: the module cache, so that a source change does not download again.
FROM golang:1.27.5@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a AS deps
ENV GOTOOLCHAIN=local GOFLAGS=-mod=readonly
WORKDIR /src
COPY go.mod go.su[m] ./
RUN go mod download

# source: the module with all its code, base of the stages below.
FROM deps AS source
COPY . .

# stdlib-only: pfortectl runs as root and must not contain third-party code. The self-test proves
# that the check notices a violation.
FROM source AS stdlib-only
RUN scripts/stdlib-only-selftest.sh
RUN scripts/stdlib-only.sh ./cmd/pfortectl

# licenses: the licence texts of everything that is linked into the darwin binaries. Fails when a
# module has none, so that this is noticed before a release.
FROM source AS licenses
ARG BINARIES=pfortectl
RUN mkdir /out && scripts/licenses.sh $BINARIES >/out/THIRD_PARTY_LICENSES

# shellcheck: only the source of its binary. The image has no shell.
FROM koalaman/shellcheck:v0.10.0@sha256:2097951f02e735b613f4a34de20c40f937a6c8f18ecb170612c88c34517221fb AS shellcheck

# lint-files: the scripts and the workflows, whose run blocks actionlint passes to shellcheck.
# actionlint resolves calls between workflows only inside a repository, for which .git is enough.
FROM rhysd/actionlint:1.7.12@sha256:b1934ee5f1c509618f2508e6eb47ee0d3520686341fec936f3b79331f9315667 AS lint-files
COPY --from=shellcheck /bin/shellcheck /usr/local/bin/shellcheck
WORKDIR /lint
COPY .github .github
COPY scripts scripts
RUN mkdir .git && shellcheck scripts/*.sh && actionlint

# golangci: only the source of the linter binary. Its image has an older Go than the module needs.
FROM golangci/golangci-lint:v2.15.0@sha256:fbfcfd12a6f8d7f1b97b3362ca80fc2a244d46863148c73cb88e7793af96c481 AS golangci

# lint: golangci-lint with .golangci.yml, for darwin because that is what ships.
FROM source AS lint
COPY --from=golangci /usr/bin/golangci-lint /usr/local/bin/golangci-lint
RUN GOOS=darwin CGO_ENABLED=0 golangci-lint run ./...

# govulncheck: the pinned scanner alone, so that only the scan is repeated.
FROM deps AS govulncheck
RUN GOFLAGS= go install golang.org/x/vuln/cmd/govulncheck@v1.11.0

# vulncheck: needs the network for the vulnerability database.
FROM source AS vulncheck
COPY --from=govulncheck /go/bin/govulncheck /usr/local/bin/govulncheck
RUN GOOS=darwin CGO_ENABLED=0 govulncheck ./...

# test: all tests with the race detector, which needs cgo and so runs on linux. No network.
FROM source AS test
RUN --network=none --mount=type=cache,id=pforte-go-build,target=/root/.cache/go-build scripts/test.sh

# build: static darwin binaries, <name>-darwin-<arch>.
FROM source AS build
ARG BINARIES=pfortectl
ARG VERSION=dev
RUN --network=none --mount=type=cache,id=pforte-go-build,target=/root/.cache/go-build \
    set -eu; \
    for name in $BINARIES; do \
        for arch in arm64 amd64; do \
            CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" go build -trimpath -buildvcs=false \
                -ldflags "-s -w -X github.com/jC3rny/pforte/internal/notice.version=$VERSION" \
                -o "/out/$name-darwin-$arch" "./cmd/$name"; \
        done; \
    done

# artifacts: only the binaries, exported to the host.
FROM scratch AS artifacts
COPY --from=build /out/ /

# dist: the release archives and SHA256SUMS, the same bytes for the same commit and version.
FROM build AS dist
ARG SOURCE_DATE_EPOCH=0
COPY --from=licenses /out/THIRD_PARTY_LICENSES /licenses/
RUN --network=none scripts/dist.sh "$VERSION" "$SOURCE_DATE_EPOCH" /out /licenses/THIRD_PARTY_LICENSES /archives

# archives: only the archives, exported to the host.
FROM scratch AS archives
COPY --from=dist /archives/ /
