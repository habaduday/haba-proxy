GOLANGCI_LINT_VERSION := v2.16.0
GOTESTSUM_VERSION     := v1.13.0

# Packages with hand-written code, used for coverage. Expanded lazily so that
# targets which do not use it do not shell out to `go list`.
APP_PACKAGES = $(shell go list ./... | grep -v -E '/internal/application/api/gen|/internal/domain/testutil')

# The same packages as a comma-separated list, the form -coverpkg expects.
APP_COVERPKG = $(shell go list ./... | grep -v -E '/internal/application/api/gen|/internal/domain/testutil' | paste -sd, -)

# ----------
# Setup

.PHONY: setup-dev

setup-dev:
	go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	go install gotest.tools/gotestsum@$(GOTESTSUM_VERSION)
	go install tool

# ----------
# Code generation

.PHONY: generate

generate:
	go generate ./...

# ----------
# Format

.PHONY: fmt

fmt:
	go fmt ./... && go fix ./...

# ----------
# Build

.PHONY: build

build:
	go build ./...

# ----------
# Run

.PHONY: run-habapa

# Test token for local runs; an exported HABAPA_API_TOKEN takes precedence.
run-habapa: export HABAPA_API_TOKEN ?= dev-token

run-habapa:
	go run ./cmd/habapa

# ----------
# Lint

.PHONY: lint

lint:
	golangci-lint run ./...

# ----------
# Test

.PHONY: test

test:
	gotestsum -- -race -coverprofile=coverage.out $(APP_PACKAGES)

.PHONY: test-v

test-v:
	gotestsum -- -v -race -coverprofile=coverage.out $(APP_PACKAGES)

# -coverpkg measures hand-written packages as a whole, so cross-package tests
# count towards coverage and the profile has a single project-wide total.
.PHONY: test-cover

test-cover:
	go test -race -coverprofile=coverage.out -coverpkg=$(APP_COVERPKG) ./...

# ----------
# Check everything

.PHONY: ci

ci: build lint test
