export GOBIN := $(abspath ./.bin)
export PATH := $(GOBIN):$(PATH)

# Pinned dev tools (`make tools` at the repo root); puts ../.tools/bin first on PATH.
include $(dir $(lastword $(MAKEFILE_LIST)))../tools.mk

PROJECT_ROOT := $(shell pwd)
GO_VERSION := 1.25

.PHONY: help
help: ## Display available commands.
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "\033[36m%-30s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

.PHONY: gen-keys
gen-keys: ## Generate RSA keys for JWT signing.
	@bash scripts/gen_keys.sh

.PHONY: run
run: gen-keys ## Run development server with hot-reloading.
	air -c .air.toml

.PHONY: wire
wire: ## Run wire code gen.
	@echo "Running wire code gen"
	@(cd wiring && wire)
	@(cd modules/aigateway/gwwire && wire)
	@echo "Wire code gen done"

.PHONY: schema
schema: ## Render the schema files into the per-database migrations, then the PostgreSQL schema file.
	@go run ./db_migrations/schema/cmd/schemagen
	@go run ./cmd/gen-postgres-schema ../deployments/compose/db/postgres/schema.sql

.PHONY: gen-instrumentation-contract
gen-instrumentation-contract: ## Regenerate the instrumentation-matrix JSON schemas from cmd/gen-instrumentation-contract.
	@go run ./cmd/gen-instrumentation-contract ../test/instrumentation-matrix/contracts/traceloop/v1
	@echo "Regenerated traceloop/v1 contract schemas."

.PHONY: gen-evaluators
gen-evaluators: ## Generate the observability module's built-in evaluator list from libs/amp-evaluation. Set PYTHON for a 3.10+ interpreter.
	@bash scripts/generate-builtin-evaluators.sh

.PHONY: codegen
config-docs: ## Write the configuration reference (docs/platform/configuration.md).
	@go run ./cmd/gen-config-docs ../docs/platform/configuration.md

codegen: ## Run code gen.
	@echo "Running go generate"
	@# Requires the `moq` binary on PATH (mock generation for client + repository
	@# interfaces, see //go:generate directives). Install with (version pinned in README):
	@#   go install github.com/matryer/moq@v0.5.3
	@command -v moq >/dev/null 2>&1 || echo "WARNING: 'moq' not found on PATH; go generate will still run but mock (re)generation will fail. Install: go install github.com/matryer/moq@v0.5.3"
	@go generate -tags=wireinject ./...
	@echo "Go generate done"

MOQ_REQUIRED_VERSION := v0.5.3

.PHONY: mocks
mocks: ## Regenerate moq mocks only (runs every //go:generate moq directive; codegen also runs this plus wire). Usage: make mocks [PKG=./repositories/...]
	@command -v moq >/dev/null 2>&1 || { echo "ERROR: 'moq' not found on PATH. Install: make tools (repo root)"; exit 1; }
	@# `moq --version` prints "dev" for go-installed builds; read the module version instead.
	@moq_version="$$(go version -m "$$(command -v moq)" | awk '$$1 == "mod" {print $$3}')"; \
	if [ "$$moq_version" != "$(MOQ_REQUIRED_VERSION)" ]; then \
		echo "ERROR: 'moq' version $$moq_version found, but $(MOQ_REQUIRED_VERSION) is required (a different version reformats import ordering across every mock file it touches). Install: make tools (repo root)"; \
		exit 1; \
	fi
	@echo "Regenerating moq mocks in $(if $(PKG),$(PKG),$$(go list ./... | grep -v '/wiring$$'))"
	@go generate -tags=wireinject $(if $(PKG),$(PKG),$$(go list ./... | grep -v '/wiring$$'))
	@echo "Mock generation done"

.PHONY: fmt
fmt: ## Format code.
	sh scripts/fmt.sh

.PHONY: format
format: ## Format code (alias for fmt).
	sh scripts/fmt.sh

.PHONY: test-unit
test-unit: gen-keys ## Run fast unit tests (no database required).
	bash scripts/run_unit_tests.sh

.PHONY: test-integration
test-integration: gen-keys ## Run integration tests with an isolated test database (-tags=integration).
	bash scripts/run_tests_isolated.sh

.PHONY: test-run
test-run: gen-keys ## Run one test/pattern with the unit-tier config env vars set. Usage: make test-run RUN=TestAgentKindService PKG=./services/
	@bash scripts/run_single_test.sh "$(RUN)" "$(PKG)"

.PHONY: dev-test
dev-test: test-integration ## Alias for test-integration (isolated DB). Kept for backwards compatibility.

.PHONY: test
test: gen-keys ## Run all tests (unit + integration) against the main database. For development.
	bash scripts/run_tests.sh

.PHONY: test-coverage
test-coverage: gen-keys ## Run unit + integration tests and produce a merged HTML coverage report.
	bash scripts/run_coverage.sh

COVERAGE_SUMMARY = python3 ../scripts/coverage/go_summary.py localdata/coverage-unit.out localdata/coverage-integration.out \
	--module github.com/wso2/agent-manager/agent-manager-service --exclude-file coverage-excludes.txt --out localdata/coverage-summary.json

BASE ?= upstream/amp-2.x

.PHONY: coverage-check
coverage-check: ## Report the profiles from `make test-coverage` against coverage-gate.json and changes since BASE (report only: CI also runs PostgreSQL and enforces it).
	$(COVERAGE_SUMMARY)
	python3 ../scripts/coverage/gate.py localdata/coverage-summary.json coverage-gate.json --title "agent-manager-service coverage" \
		--go-profile localdata/coverage-unit.out --go-profile localdata/coverage-integration.out \
		--module github.com/wso2/agent-manager/agent-manager-service --module-dir agent-manager-service \
		--exclude-file coverage-excludes.txt --repo-root .. --base $(BASE) --report-only

.PHONY: console-embed
console-embed: ## Build the console (../console, needs pnpm) and copy it here for `go build -tags console`.
	cd ../console && pnpm install --frozen-lockfile && NODE_OPTIONS=--max-old-space-size=3072 pnpm build
	rm -rf webconsole/dist
	mkdir -p webconsole/dist
	cp -r ../console/apps/web-ui/dist/. webconsole/dist/

.PHONY: build
build: ## Build bin/amp and bin/amp-core, with the console when `make console-embed` has run.
	@tags=; [ -f webconsole/dist/index.html ] && tags=console; \
	for d in amp amp-core; do go build -tags "$$tags" -o bin/$$d ./cmd/$$d || exit 1; done; \
	echo "built bin/amp and bin/amp-core (tags: $${tags:-none})"

.PHONY: build-observability
build-observability: ## Build bin/amp-observability, the observability data plane.
	go build -o bin/amp-observability ./cmd/amp-observability

.PHONY: image-observability
image-observability: ## Build the observability data plane's image, amp-observability:dev.
	docker build -f cmd/amp-observability/Dockerfile -t amp-observability:dev .

.PHONY: lint
lint: ## Lint code.
	bash scripts/lint.sh

.PHONY: spec
spec: ## Code gen the API types (pkg/apiv1) and the operations table from the one spec.
	sh scripts/gen_client.sh
	go run ./cmd/gen-apiv1-ops docs/api_v1_openapi.yaml pkg/apiv1/operations_gen.go
	sh scripts/fmt.sh

# Pin the oapi-codegen CLI version. Must stay in lockstep with the
# `github.com/oapi-codegen/runtime` version in go.mod — mismatched versions
# emit code that drifts from what is already checked in (interface{} vs any,
# subtle param-handling changes, etc.). Bump both together.
OAPI_CODEGEN := go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.4.1

.PHONY: gen-api-platform-client
gen-api-platform-client: ## Generate API Platform API client from upstream OpenAPI spec.
	@echo "Generating Gateway client"
	@curl -sL "https://raw.githubusercontent.com/wso2/api-platform/refs/heads/main/platform-api/src/resources/openapi.yaml" -o /tmp/gw-api.yaml
	@$(OAPI_CODEGEN) -config clients/apiplatformsvc/gen/oapi-codegen.yaml /tmp/gw-api.yaml
	@$(OAPI_CODEGEN) -config clients/apiplatformsvc/gen/oapi-codegen-client.yaml /tmp/gw-api.yaml
	@rm /tmp/gw-api.yaml
	@$(MAKE) fmt
	@echo "API Platform client generated successfully"

.PHONY: codegenfmt-check
codegenfmt-check:
	@$(MAKE) wire
	@$(MAKE) spec
	@$(MAKE) codegen
	@$(MAKE) fmt
	@go mod tidy
	@echo ""
	@if [ ! -z "$$(git status --porcelain -- '*.go')" ]; then \
	  git diff --color -- '*.go' | cat; \
	  git status --porcelain -- '*.go'; \
      echo "There are new changes to .go files after code generation & formatting."; \
	  echo "Please run 'make codegenfmt-check' locally and commit the changes."; \
      exit 1; \
    fi

