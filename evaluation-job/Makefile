.PHONY: all help lint format-check type-check test sandbox-test docker-build docker-clean clean

# Variables
TAG ?= 0.0.0-dev
APP_NAME = amp-evaluation-runner
DOCKER_IMAGE = $(APP_NAME):$(TAG)

# The image builds from the repository root, to include libs/amp-evaluation
PROJECT_ROOT = ..

all: help ## Default target

clean: docker-clean ## Clean build artifacts

help: ## Show this help message
	@echo 'Usage: make [target]'
	@echo ''
	@echo 'Available targets:'
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "  %-25s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

lint: ## Run ruff linter
	@ruff check .

format-check: ## Check code formatting with ruff
	@ruff format --check .

type-check: ## Run mypy type checker
	@mypy main.py scorer.py sandbox.py sandbox_child.py settings.py prompts.py --install-types --non-interactive

test: ## Run unit tests on Python 3.13, against a fake server (the image checks are skipped; see sandbox-test)
	@python -m pytest -v

docker-build: ## Build the runner image from the local libs/amp-evaluation
	@docker build -t $(DOCKER_IMAGE) -f Dockerfile $(PROJECT_ROOT)
	@echo "Built: $(DOCKER_IMAGE)"

sandbox-test: ## Attack the sandbox in the built image (1 GB, no network containers named amp-eval-sandbox-*)
	@EVALUATION_RUNNER_IMAGE=$(DOCKER_IMAGE) python -m pytest -v test_sandbox_image.py

docker-clean: ## Remove the runner image
	@docker rmi $(DOCKER_IMAGE) || true
