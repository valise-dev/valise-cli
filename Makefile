BINARY   := valise
PKG      := github.com/valise-dev/valise-cli
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT   ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
LDFLAGS  := -s -w -X $(PKG)/internal/version.Version=$(VERSION) -X $(PKG)/internal/version.Commit=$(COMMIT)

# Container tests (make e2e): base image and suite (distro or repos).
IMAGE    ?= debian:trixie
SUITE    ?= distro

.DEFAULT_GOAL := help

.PHONY: help build test test-race lint vet vuln secrets e2e release-check release-snapshot notices notices-check fmt tidy clean

help: ## Show available targets
	@grep -E '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-17s %s\n", $$1, $$2}'

build: ## Build the valise binary into bin/
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/valise

test: ## Run unit tests
	go test ./...

test-race: ## Run unit tests with the race detector (needs cgo and a C compiler)
	CGO_ENABLED=1 go test -race ./...

vet: ## Run go vet
	go vet ./...

lint: ## Run golangci-lint (install: https://golangci-lint.run/welcome/install/)
	@command -v golangci-lint >/dev/null || { echo "golangci-lint not found. See https://golangci-lint.run/welcome/install/"; exit 1; }
	golangci-lint run

vuln: ## Check dependencies and the Go toolchain for known vulnerabilities (govulncheck)
	@command -v govulncheck >/dev/null || { echo "govulncheck not found. Run 'mise install' (see mise.toml)"; exit 1; }
	govulncheck ./...

secrets: ## Scan the git history for committed secrets (gitleaks)
	@command -v gitleaks >/dev/null || { echo "gitleaks not found. Run 'mise install' (see mise.toml)"; exit 1; }
	gitleaks git --redact --no-banner --exit-code 1

e2e: ## Container tests (needs Docker): make e2e IMAGE=debian:trixie [SUITE=repos]
	CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY)-e2e ./cmd/valise
	test/e2e/run.sh --suite "$(SUITE)" "$(IMAGE)" bin/$(BINARY)-e2e

release-check: ## Validate .goreleaser.yaml (goreleaser check)
	@command -v goreleaser >/dev/null || { echo "goreleaser not found. Run 'mise install' (see mise.toml)"; exit 1; }
	goreleaser check

release-snapshot: ## Build the release archives into dist/ without publishing
	@command -v goreleaser >/dev/null || { echo "goreleaser not found. Run 'mise install' (see mise.toml)"; exit 1; }
	goreleaser release --snapshot --clean

notices: ## Regenerate THIRD_PARTY_NOTICES (licenses of the modules linked into valise)
	go run ./internal/tools/notices > THIRD_PARTY_NOTICES.tmp || { rm -f THIRD_PARTY_NOTICES.tmp; exit 1; }
	mv THIRD_PARTY_NOTICES.tmp THIRD_PARTY_NOTICES

notices-check: ## Fail if THIRD_PARTY_NOTICES is out of date (run make notices)
	go run ./internal/tools/notices -check THIRD_PARTY_NOTICES

fmt: ## Format code
	gofmt -s -w .

tidy: ## Tidy go.mod and go.sum
	go mod tidy

clean: ## Remove build output
	rm -rf bin/ dist/
