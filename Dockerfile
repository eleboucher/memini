# syntax=docker/dockerfile:1
ARG GO_VERSION=1.27.1
ARG NODE_VERSION=24

FROM --platform=$BUILDPLATFORM node:${NODE_VERSION}-alpine AS ui
WORKDIR /ui
RUN npm install -g pnpm@11
# ui is a standalone pnpm project (its own lockfile, not a workspace member),
# so --ignore-workspace; the Docker context copies only ui/, never the
# workspace root. gen-api is NOT run here — the generated api-schema is
# committed, and this stage cannot see ../api/openapi.yaml to regenerate it.
COPY ui/package.json ui/pnpm-lock.yaml ./
RUN --mount=type=cache,target=/root/.local/share/pnpm/store \
    pnpm install --ignore-workspace --frozen-lockfile
COPY ui/ ./
RUN pnpm run build

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS build
WORKDIR /workspace

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .
COPY --from=ui /internal/api/ui/dist ./internal/api/ui/dist

ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG REVISION=none
ARG DATE=unknown

# -p 1 caps Go compile parallelism: concurrent package compiles stack up
# gigabytes of RSS, which OOM-killed the memory-tight CI runner while
# cross-compiling the large anthropic-sdk-go dependency.
RUN --mount=type=cache,target=/go/pkg/mod \
  --mount=type=cache,target=/root/.cache/go-build,id=gobuild-${TARGETARCH} \
  CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build \
  -p 1 \
  -ldflags "-s -w \
  -X github.com/eleboucher/memini/internal/version.Version=${VERSION} \
  -X github.com/eleboucher/memini/internal/version.Commit=${REVISION} \
  -X github.com/eleboucher/memini/internal/version.Date=${DATE}" \
  -o /out/memini ./cmd/memini

# Bare binary for `--target artifact --output type=local`; the release
# workflow extracts these instead of recompiling for the archives.
FROM scratch AS artifact
COPY --from=build /out/memini /memini

# The released image without the debug base's busybox shell. No workflow builds
# it yet: `docker build --target nonroot` (see docs/operations/distribution.md).
# Keep it in step with the final stage below, which stays the default target.
FROM gcr.io/distroless/static-debian13:nonroot AS nonroot
LABEL org.opencontainers.image.source="https://git.erwanleboucher.dev/eleboucher/memini"
LABEL org.opencontainers.image.url="https://git.erwanleboucher.dev/eleboucher/memini"
LABEL org.opencontainers.image.documentation="https://git.erwanleboucher.dev/eleboucher/memini"
LABEL org.opencontainers.image.licenses="AGPL-3.0-only"
COPY --from=build /out/memini /usr/local/bin/memini
ENV MEMINI_SQLITE_PATH=/home/nonroot/memini.db
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/memini"]

FROM gcr.io/distroless/static-debian13:debug-nonroot
LABEL org.opencontainers.image.source="https://git.erwanleboucher.dev/eleboucher/memini"
LABEL org.opencontainers.image.url="https://git.erwanleboucher.dev/eleboucher/memini"
LABEL org.opencontainers.image.documentation="https://git.erwanleboucher.dev/eleboucher/memini"
LABEL org.opencontainers.image.licenses="AGPL-3.0-only"
COPY --from=build /out/memini /usr/local/bin/memini
# The path the image has always used: the binary's old default, memini.db, in
# the base image's working directory. Set explicitly so the binary's default
# can change without moving a container's data. Mount a volume and override
# this (see docs/operations/deployment.md) to keep the database.
ENV MEMINI_SQLITE_PATH=/home/nonroot/memini.db
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/memini"]
