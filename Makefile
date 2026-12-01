.PHONY: build test run-sim linux clean web
BUILD_STAMP ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo nogit)-$(shell date -u +%Y%m%d%H%M)

BIN := bin

build:
	go build -o $(BIN)/propagationd ./cmd/propagationd

# Build the frontend and embed it into the binary's webdist.
web:
	cd web && npm install --silent && npm run build
	rm -rf internal/api/webdist
	mkdir -p internal/api/webdist
	cp -r web/dist/* internal/api/webdist/
	touch internal/api/webdist/.gitkeep
	$(MAKE) build

test:
	go test ./...

# Development on any machine, no hardware required (spec §24.4).
run-sim: build
	$(BIN)/propagationd -simulation -log-pretty -log-level debug -data-dir ./data

# Cross-compile for the Piconium (x86_64, static — no CGo thanks to modernc sqlite).
linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w -X propagation-controller/internal/version.Build=$(BUILD_STAMP)" -o $(BIN)/propagationd-linux-amd64 ./cmd/propagationd
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o $(BIN)/propagation-watchdog-linux-amd64 ./cmd/propagation-watchdog
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o $(BIN)/probe-address-linux-amd64 ./cmd/probe-address

clean:
	rm -rf $(BIN) data
