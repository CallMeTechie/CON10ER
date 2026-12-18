# CON10ER – build and development tasks
VERSION    ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT     ?= $(shell git rev-parse HEAD 2>/dev/null || echo unknown)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
PKG        := github.com/callmetechie/con10er/internal/version
LDFLAGS    := -s -w -X $(PKG).Version=$(VERSION) -X $(PKG).Commit=$(COMMIT) -X $(PKG).BuildDate=$(BUILD_DATE)
GOFLAGS    := -trimpath

.PHONY: all build server agent relay docker-relay web web-deps generate check-generate test test-race lint fmt run dev-web docker clean

all: web build

## build: compile server and agent into ./bin (embeds the current web build)
build: server agent

server:
	CGO_ENABLED=0 go build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o bin/con10er-server ./cmd/con10er-server

agent:
	CGO_ENABLED=0 go build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o bin/con10er-agent ./cmd/con10er-agent

## relay: the relay for remote support (support.con10er.com, docs/fernsupport.md)
relay:
	CGO_ENABLED=0 go build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o bin/con10er-relay ./cmd/con10er-relay

web-deps:
	cd web && npm ci

## web: build the web interface and copy it into the Go embed directory
web:
	cd web && npm run build
	find internal/webui/dist -mindepth 1 ! -name .gitkeep -delete
	cp -R web/build/. internal/webui/dist/

## generate: regenerate API code (Go server + TypeScript types) from api/openapi.yaml
generate:
	go generate ./...
	cd web && npm run generate:api

check-generate: generate
	git diff --exit-code -- internal/api web/src/lib/api

test:
	go test ./...

test-race:
	go test -race -timeout 25m ./...

lint:
	go vet ./...
	golangci-lint run
	cd web && npm run lint && npm run check

fmt:
	gofmt -w cmd internal
	cd web && npm run format

## run: start the server locally with data in ./data
run: server
	CON10ER_LOG_FORMAT=text ./bin/con10er-server

## dev-web: Vite dev server with hot reload, proxying /api to localhost:8080
dev-web:
	cd web && npm run dev

docker:
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) -t con10er-server:$(VERSION) .

docker-relay:
	docker build -f Dockerfile.relay --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) -t con10er-relay:$(VERSION) .


clean:
	rm -rf bin web/build
	find internal/webui/dist -mindepth 1 ! -name .gitkeep -delete
