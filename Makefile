# Local CI parity for github.com/eshu-hq/eshu-local.
GO ?= go
GOLANGCI_LINT_VERSION ?= v2.13.0

.PHONY: ci build test test-nocgo race vet lint tidy-check verify shellcheck install-test

build:
	CGO_ENABLED=1 CGO_CFLAGS="-O2 -g -std=gnu17" $(GO) build ./...
	CGO_ENABLED=0 $(GO) build ./...

test:
	CGO_ENABLED=1 CGO_CFLAGS="-O2 -g -std=gnu17" $(GO) test -count=1 ./...

test-nocgo:
	CGO_ENABLED=0 $(GO) test -count=1 ./...

race:
	CGO_ENABLED=1 CGO_CFLAGS="-O2 -g -std=gnu17" $(GO) test -race -count=1 ./...

vet:
	$(GO) vet ./...

lint:
	golangci-lint run ./...
	golangci-lint fmt --diff ./...

tidy-check:
	$(GO) mod tidy -diff

shellcheck:
	shellcheck scripts/install.sh scripts/tests/test-install-sh.sh

install-test: shellcheck
	bash scripts/tests/test-install-sh.sh

ci: vet lint tidy-check test test-nocgo race build install-test

verify: ci
