# syntax=docker/dockerfile:1
# One Dockerfile for every service:
#   docker build --build-arg SERVICE=gateway -f deployments/docker/Dockerfile .
#
# Multi-stage and multi-arch. The build stage always runs on the builder's own
# platform (--platform=$BUILDPLATFORM) and Go cross-compiles for the target
# via GOOS/GOARCH, so the compile of an amd64 image on an arm64 Mac needs no
# CPU emulation. The final stage is kept free of RUN steps for the same
# reason; the one it has now is the package floor explained above it, and it
# is the only step of a build that runs emulated. CGO stays off: the static
# binary runs on Alpine's musl, a glibc-linked one would not start. Final
# image ~40 MB (≈32 MB binary on ≈9 MB Alpine), with busybox wget for
# container healthchecks.
#
# Both bases are pinned by digest as well as tag: a tag can be republished
# with other contents, the digest cannot. Each is the multi-platform index
# digest, so the pin holds for every target architecture. Dependabot bumps
# tag and digest together; the golang tag also has to match go.mod's
# toolchain line.
#
# The browser client (web/) is built by a Node stage and embedded in the
# gateway's binary, only when SERVICE is gateway: for every other service that
# stage builds nothing and hands over an empty directory. Node is a build
# stage like Go's and never reaches the final image. Its tag is the Node
# major CI's web job runs.
FROM --platform=$BUILDPLATFORM golang:1.26.11-alpine3.24@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab AS modules
WORKDIR /src
COPY go.mod go.sum ./
# The modules go into this layer, not into a cache mount: CI's layer cache
# (GitHub Actions) keeps layers but not the contents of cache mounts, so with
# a mount every CI build fetched every module again, and a proxy error failed
# it (finding #99). The layer changes only with go.mod and go.sum. It is a
# stage of its own because two builds of it differ (Go's telemetry files,
# directory times): CI builds it once, in the go-modules job, and every
# service's build takes that one from the cache instead of making its own
# 200 MiB copy.
RUN go mod download

# The client. The Vite build writes into internal/gateway/webui/embedded/app
# (see web/vite.config.ts), and its type check reads one shared test vector
# file from internal/ghosttag/testdata, so the paths are the repository's.
FROM --platform=$BUILDPLATFORM node:26.14.0-alpine3.24@sha256:0b8e30cad39525bc7475b098af04fae90f37a981945a51bc129288087ec9129f AS web
ARG SERVICE
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN if [ "$SERVICE" = gateway ]; then npm ci; fi
COPY web/ ./
COPY internal/ghosttag/testdata/validate_vectors.json /src/internal/ghosttag/testdata/validate_vectors.json
RUN mkdir -p /out; \
    if [ "$SERVICE" = gateway ]; then \
      npm run build && cp -r /src/internal/gateway/webui/embedded/app/. /out/; \
    fi

FROM modules AS build
# web/ is left out: the client enters the Go build only as the built files
# below, so a change to its source does not rebuild every service.
COPY --exclude=web . .
# Empty for every service but the gateway.
COPY --from=web /out internal/gateway/webui/embedded/app
ARG SERVICE
ARG TARGETOS TARGETARCH
# The commit this image is built from; /health and traces report it.
ARG VERSION=dev
# The build cache stays a cache mount (kept between local builds, so a code
# change recompiles only the packages it touches). GOPROXY=off: every module
# must come from the layer above; a missing one fails the build instead of
# being fetched.
RUN --mount=type=cache,target=/root/.cache/go-build \
    test -n "$SERVICE" || { echo "set --build-arg SERVICE=<name of a cmd/ dir>" >&2; exit 1; }; \
    CGO_ENABLED=0 GOPROXY=off GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath \
      -ldflags="-s -w -X github.com/alpnuhoglu/gamemesh/pkg/config.version=$VERSION" \
      -o /out/service "./cmd/$SERVICE"

FROM alpine:3.25.0@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc
# Fixes Alpine has published as packages but not yet as a base image: 3.24.4
# is still the newest alpine:3.24 and ships busybox 1.37.0-r31 and OpenSSL
# 3.5.9-r0, which the image scan fails on (CVE-2026-140044, CVE-2026-124709,
# CVE-2026-107494; red since the nightly scan of 2026-12-01). busybox-binsh
# follows busybox. Floors, not `apk upgrade`: the build cache keys on this
# line, so an unchanged `apk upgrade` would be answered from a cached layer
# and take nothing new, and a floor the index cannot meet fails the build
# instead of passing with the old package. The step costs 7 MB an image (the
# replaced files stay in the base layer). Delete it when the base image's
# digest moves to one that already has these versions: the stage then runs
# nothing again.
RUN apk add --no-cache \
      'busybox>=1.37.0-r32' 'ssl_client>=1.37.0-r32' \
      'libcrypto3>=3.5.10-r0' 'libssl3>=3.5.10-r0'
COPY --from=build /out/service /service
# Numeric, so Kubernetes' runAsNonRoot can verify the user is not root; no
# passwd entry is needed for a static binary.
USER 10001:10001
ENTRYPOINT ["/service"]
