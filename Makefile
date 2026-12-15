BINARY  := pulse
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

GOLANGCI_LINT_VERSION := v2.16.0
PROMETHEUS_VERSION    := v3.17.0
KUBECONFORM_VERSION   := v0.8.0

.DEFAULT_GOAL := help
.PHONY: help build run test cover fmt vet lint alerts-test k8s-validate check docker up down clean

help: ## Show available targets
	@grep -E '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "} {printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}'

build: ## Build a static binary into bin/
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/pulse

run: build ## Build and run with the example config
	./bin/$(BINARY) -config config.example.yaml

test: ## Run unit tests with the race detector
	go test -race -count=1 ./...

cover: ## Run tests and print total coverage
	go test -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1

fmt: ## Format all Go files
	gofmt -w .

vet: ## Run go vet
	go vet ./...

lint: ## Run golangci-lint (via Docker)
	docker run --rm -v "$(CURDIR)":/app -w /app \
		-v pulse-golangci-cache:/root/.cache -v pulse-gomod-cache:/go/pkg/mod \
		golangci/golangci-lint:$(GOLANGCI_LINT_VERSION) golangci-lint run

alerts-test: ## Check and unit-test Prometheus alert rules (via Docker)
	docker run --rm -v "$(CURDIR)/deploy/prometheus":/p:ro -w /p --entrypoint promtool \
		prom/prometheus:$(PROMETHEUS_VERSION) check rules alerts.yml
	docker run --rm -v "$(CURDIR)/deploy/prometheus":/p:ro -w /p --entrypoint promtool \
		prom/prometheus:$(PROMETHEUS_VERSION) test rules alerts_test.yml

k8s-validate: ## Render Kubernetes manifests and validate them against the API schema
	kubectl kustomize deploy/k8s | docker run --rm -i ghcr.io/yannh/kubeconform:$(KUBECONFORM_VERSION) -strict -summary -

check: vet test lint alerts-test k8s-validate ## Run everything CI runs

docker: ## Build the Docker image
	docker build --build-arg VERSION=$(VERSION) -t $(BINARY):$(VERSION) -t $(BINARY):latest .

up: ## Start pulse + Prometheus + Grafana
	docker compose up -d --build

down: ## Stop the demo stack
	docker compose down

clean: ## Remove build artifacts
	rm -rf bin coverage.out
