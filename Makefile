SHELL := bash

GO ?= go
GOLANGCI_LINT ?= golangci-lint
PACKAGES := ./...
GOFMT_DIRS := cmd examples internal pkg

GREMLINS ?= gremlins
GREMLINS_VERSION := v0.10.2

COVERAGE_MIN := 90
# Entry points and live broker connections are excluded, as in .gremlins.yaml.
COVERAGE_PACKAGES = $(shell $(GO) list ./... | grep -vE '/cmd/|/pkg/broker/coinbase$$')
comma := ,
empty :=
space := $(empty) $(empty)

.PHONY: build test example cover mutation install-gremlins vet fmt fmt-check lint tidy docker clean help

## build: compile all packages
build:
	$(GO) build $(PACKAGES)

## test: run tests with the race detector and coverage
test:
	$(GO) test -race -cover $(PACKAGES)

## example: test the example project, which uses at as a library
example:
	cd examples/custom-strategy && $(GO) vet ./... && $(GO) test ./...

## cover: run tests and fail if coverage is below COVERAGE_MIN
cover:
	set -o pipefail; $(GO) test -race -coverpkg=$(subst $(space),$(comma),$(strip $(COVERAGE_PACKAGES))) -coverprofile=coverage.out $(PACKAGES) | sed 's/ of statements in .*//'
	@$(GO) tool cover -func=coverage.out | awk -v min=$(COVERAGE_MIN) ' \
		$$1 == "total:" { found = 1; total = $$3 + 0 } \
		END { \
			if (!found) { print "No coverage data found"; exit 1 } \
			printf "Coverage: %.1f%% (minimum %s%%)\n", total, min; \
			exit total < min \
		}'

## mutation: change the code in small ways and fail if the tests notice too few of the changes
mutation:
	$(GREMLINS) unleash --output-statuses l .

## install-gremlins: install the mutation testing tool (needs a newer Go than this project)
install-gremlins:
	GOTOOLCHAIN=auto $(GO) install github.com/go-gremlins/gremlins/cmd/gremlins@$(GREMLINS_VERSION)

## vet: run go vet
vet:
	$(GO) vet $(PACKAGES)

## fmt: format all Go sources in place
fmt:
	gofmt -w $(GOFMT_DIRS)

## fmt-check: fail if any Go source is not gofmt-formatted
fmt-check:
	@unformatted=$$(gofmt -l $(GOFMT_DIRS)); \
	if [ -n "$$unformatted" ]; then \
		echo "Not gofmt-formatted:"; echo "$$unformatted"; exit 1; \
	fi

## lint: run golangci-lint
lint:
	$(GOLANGCI_LINT) run $(PACKAGES)

## tidy: tidy and re-vendor dependencies
tidy:
	$(GO) mod tidy
	$(GO) mod vendor

## docker: build the container image
docker:
	docker build -f docker/Dockerfile -t at .

## clean: remove build/backtest artifacts
clean:
	rm -rf results data

## help: list available targets
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/## //'
