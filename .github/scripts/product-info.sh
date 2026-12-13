#!/usr/bin/env bash
# product-info.sh — print a product of agent-manager-service/config/products.yaml.
#
# Prints name, title, dist, modules and optional as key=value lines (lists
# comma-separated), read by the binary's own parser so the scripts and the
# binary never disagree. Fails, naming the known products, for an unknown one.
#
# Usage: product-info.sh <product>   (run from the repo root)
set -euo pipefail

PRODUCT="${1:?usage: product-info.sh <product>}"
cd agent-manager-service
# The config package logs at start-up; keep only real errors on stderr.
GOFLAGS="${GOFLAGS:--mod=mod}" go run ./cmd/product-info "$PRODUCT" 2> >(grep -v 'growthanalytics' >&2)
