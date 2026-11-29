# Portwell build helpers. `make` builds the web UI and a binary for this OS.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null | sed 's/^v//' || echo 0.0.0-dev)
COMMIT  ?= $(shell git rev-parse HEAD 2>/dev/null || echo unknown)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
PKG     := github.com/rhisijmuiden/portwell/internal/version
LDFLAGS := -s -w -X $(PKG).Version=$(VERSION) -X $(PKG).Commit=$(COMMIT) -X $(PKG).Date=$(DATE)

.PHONY: all web embed build test lint run dev clean docker

all: build

web:
	cd web && npm ci && npm run build

# Copy the UI build into the Go embed directory.
embed: web
	find internal/webui/dist -mindepth 1 ! -name .keep -delete
	cp -r web/dist/. internal/webui/dist/

build: embed
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/portwell ./cmd/portwell

test:
	go test ./...
	cd web && npm test

lint:
	go vet ./...
	cd web && npm run typecheck

run: build
	PORTWELL_DATA_DIR=./.data PORTWELL_CONFIG=./.data/portwell.yaml ./bin/portwell run

# Backend on :8080 plus Vite dev server on :5173 with API proxy.
dev:
	PORTWELL_DATA_DIR=./.data go run ./cmd/portwell run --config ./.data/portwell.yaml & cd web && npm run dev

docker:
	docker build -t portwell:dev --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) .

clean:
	rm -rf bin dist web/dist .data
	find internal/webui/dist -mindepth 1 ! -name .keep -delete
