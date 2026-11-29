# Targets mirror the CI repository variables (LINT_CMD, FORMAT_CHECK_CMD, TEST_CMD).
GOLANGCI_VERSION := v1.64.8

.PHONY: help fmt fmt-check lint test test-short test-stress

help: ## list targets
	@grep -E '^[a-z-]+:.*##' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-12s %s\n", $$1, $$2}'

fmt: ## format all Go files
	gofmt -w .

fmt-check: ## fail if any file needs gofmt
	@test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)

lint: ## run golangci-lint in Docker (same version as CI)
	docker run --rm -v "$(CURDIR)":/app -w /app golangci/golangci-lint:$(GOLANGCI_VERSION) golangci-lint run ./...

test: ## all tests with race detector (DB tests need Docker)
	go test ./... -race -cover -count=1

test-short: ## unit tests only, no Docker
	go test ./... -short -race -count=1

test-stress: ## repeat concurrency tests to shake out flakes
	go test ./... -race -count=5 -run 'Concurrency|Concurrent' -timeout 10m
