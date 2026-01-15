.PHONY: help build test clean lint lint-fix fmt vet docker-up docker-down run run-demo install-tools

GOBIN := $(HOME)/go/bin

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-20s\033[0m %s\n", $$1, $$2}'

build: ## Build the application
	go build ./cmd/trader

test: ## Run tests
	go test ./...

clean: ## Clean build artifacts
	go clean ./...
	rm -f trader

lint: ## Run linters (requires golangci-lint)
	@PATH=$$PATH:$(GOBIN) command -v golangci-lint >/dev/null 2>&1 || (echo "golangci-lint not found, installing..." && go install github.com/golangci/golangci-lint/cmd/golangci-lint@latest)
	@PATH=$$PATH:$(GOBIN) golangci-lint run

lint-fix: ## Run linters and auto-fix issues
	@PATH=$$PATH:$(GOBIN) command -v golangci-lint >/dev/null 2>&1 || (echo "golangci-lint not found, installing..." && go install github.com/golangci/golangci-lint/cmd/golangci-lint@latest)
	@PATH=$$PATH:$(GOBIN) golangci-lint run --fix

fmt: ## Format code
	go fmt ./...
	@PATH=$$PATH:$(GOBIN) command -v goimports >/dev/null 2>&1 || (echo "goimports not found, installing..." && go install golang.org/x/tools/cmd/goimports@latest)
	@PATH=$$PATH:$(GOBIN) goimports -w .

vet: ## Run go vet
	go vet ./...

docker-up: ## Start PostgreSQL with docker-compose
	docker compose up -d

docker-down: ## Stop PostgreSQL with docker-compose
	docker compose down

run: ## Run the application (requires config.yaml)
	go run ./cmd/trader --config configs/config.yaml

run-demo: docker-up ## Run with demo config (requires config.yaml)
	sleep 3
	go run ./cmd/trader --config configs/config.yaml

install-tools: ## Install development tools
	go install github.com/golangci/golangci-lint/cmd/golangci-lint@latest
	go install golang.org/x/tools/cmd/goimports@latest