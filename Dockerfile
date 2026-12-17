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

FROM --platform=$BUILDPLATFORM golang:1.26-bookworm AS build
ARG TARGETOS TARGETARCH
ARG VERSION=0.3.0 COMMIT=unknown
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

# Official, statically linked Docker Compose for stacks.
FROM docker/compose-bin:v5.8.1 AS compose

# Static docker CLI for docker stack deploy on Swarm environments (M21).
FROM docker:29-cli AS dockercli

FROM gcr.io/distroless/static-debian12:nonroot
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
