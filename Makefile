BINARY  := macops
BIN_DIR := bin
PKG     := ./cmd/macops
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.1.0-dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.DEFAULT_GOAL := build

.PHONY: build install test test-race vet clean

build: ## Build the macops binary into bin/macops
	@mkdir -p $(BIN_DIR)
	go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/$(BINARY) $(PKG)

install: ## Install macops into GOPATH/bin (or GOBIN)
	go install -trimpath -ldflags "$(LDFLAGS)" $(PKG)

test: ## Run unit tests
	go test -count=1 ./...

test-race: ## Run unit tests with the race detector enabled
	go test -race -count=1 ./...

vet: ## Run go vet static analysis
	go vet ./...

clean: ## Remove build and test artifacts
	rm -rf $(BIN_DIR) dist coverage.out coverage.html
