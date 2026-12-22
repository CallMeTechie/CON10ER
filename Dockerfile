# syntax=docker/dockerfile:1.7
# CON10ER server image: web build -> Go build -> minimal runtime.

FROM --platform=$BUILDPLATFORM node:22-bookworm-slim AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY api/ /src/api/
COPY assets/ /src/assets/
COPY web/ ./
RUN npm run build

# Exact, patched Go toolchain (must match the toolchain directive in go.mod); GOTOOLCHAIN=local
# keeps go from switching to a different toolchain behind our back.
FROM --platform=$BUILDPLATFORM golang:1.26.12-bookworm AS build
ENV GOTOOLCHAIN=local
ARG TARGETOS TARGETARCH
ARG VERSION=0.10.2 COMMIT=unknown
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd/ cmd/
COPY internal/ internal/
# The handbook is embedded into the server (package docs/handbuch).
COPY docs/handbuch/ docs/handbuch/
# The official app catalog is embedded as well (package catalog).
COPY catalog/ catalog/
COPY --from=web /src/web/build/ internal/webui/dist/
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags "-s -w -X github.com/callmetechie/con10er/internal/version.Version=${VERSION} -X github.com/callmetechie/con10er/internal/version.Commit=${COMMIT} -X github.com/callmetechie/con10er/internal/version.BuildDate=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
      -o /out/con10er-server ./cmd/con10er-server \
 && mkdir -p /out/data

# Docker Compose for stacks, built from the official v5.8.1 sources. The upstream binary
# (docker/compose-bin:v5.8.1) is built with go1.27.4, golang.org/x/net v0.60.0 and OpenTelemetry
# v1.46.0, all of which have known vulnerabilities. We rebuild the same release with our patched Go
# toolchain and raise only these dependencies; the result stays a static binary.
FROM --platform=$BUILDPLATFORM golang:1.26.12-bookworm AS compose
ENV GOTOOLCHAIN=local GOFLAGS=-modcacherw
ARG TARGETOS TARGETARCH
ARG COMPOSE_VERSION=v5.8.1
ARG XNET_VERSION=v0.64.0 OTEL_VERSION=v1.47.0
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build <<EOS
set -eu
go mod download "github.com/docker/compose/v5@${COMPOSE_VERSION}"
cp -r "$(go env GOMODCACHE)/github.com/docker/compose/v5@${COMPOSE_VERSION}" /src-compose
cd /src-compose
# Raise every OpenTelemetry v1 module that go.mod requires (they are released in lockstep) plus x/net.
otel=$(grep -oE '^\s+go\.opentelemetry\.io/otel(/[^ ]+)? v1\.[^ ]+' go.mod | awk '{print $1"@'"${OTEL_VERSION}"'"}')
go get "golang.org/x/net@${XNET_VERSION}" $otel
go mod tidy
CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -tags e2e \
  -ldflags "-s -w -X github.com/docker/compose/v5/internal.Version=${COMPOSE_VERSION}" \
  -o /docker-compose ./cmd
EOS

# Static docker CLI for docker stack deploy on Swarm environments (M21); exact tag for reproducible builds.
FROM docker:29.10.2-cli AS dockercli

FROM gcr.io/distroless/static-debian13:nonroot
LABEL org.opencontainers.image.title="CON10ER server" \
      org.opencontainers.image.description="Container management, simplified." \
      org.opencontainers.image.source="https://github.com/CallMeTechie/CON10ER" \
      io.con10er.role="server"
COPY --from=build /out/con10er-server /usr/local/bin/con10er-server
COPY --from=compose /docker-compose /usr/local/bin/docker-compose
COPY --from=dockercli /usr/local/bin/docker /usr/local/bin/docker
COPY --from=build --chown=nonroot:nonroot /out/data /data
ENV CON10ER_DATA_DIR=/data \
    CON10ER_LISTEN=:8080
VOLUME ["/data"]
EXPOSE 8080
USER nonroot:nonroot
# distroless has no shell or curl: the binary checks its own /healthz.
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
  CMD ["/usr/local/bin/con10er-server", "-healthcheck"]
ENTRYPOINT ["/usr/local/bin/con10er-server"]
