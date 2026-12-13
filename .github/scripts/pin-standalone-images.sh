#!/usr/bin/env bash
# pin-standalone-images.sh — point the standalone compose bundle at released images.
#
# Rewrites the AMP image lines in deployments/standalone/.env.example, and in
# the observability data plane's own observability/.env.example, from the
# locally built `amp-*:lite` tags to <registry>/<image>:<tag>, so a release
# bundle runs the images published for that release without building anything.
#
# Usage: pin-standalone-images.sh <tag> <registry/org>   (run from the repo root)
#   e.g. pin-standalone-images.sh v1.2.0 ghcr.io/wso2
set -euo pipefail

TAG="${1:?usage: pin-standalone-images.sh <tag> <registry/org>}"
PREFIX="${2:?usage: pin-standalone-images.sh <tag> <registry/org>}"
ENV_FILE="deployments/standalone/.env.example"
PLANE_ENV_FILE="deployments/standalone/observability/.env.example"

for f in "$ENV_FILE" "$PLANE_ENV_FILE"; do
    [ -f "$f" ] || { echo "missing $f (run from the repo root)" >&2; exit 1; }
    tmp="$(mktemp)"
    sed -e "s#^AMP_API_IMAGE=.*#AMP_API_IMAGE=${PREFIX}/amp-api:${TAG}#" \
        -e "s#^AMP_OBSERVABILITY_IMAGE=.*#AMP_OBSERVABILITY_IMAGE=${PREFIX}/amp-observability:${TAG}#" \
        "$f" > "$tmp"
    mv "$tmp" "$f"
done

for image in amp-api amp-observability; do
    grep -q "=${PREFIX}/${image}:${TAG}\$" "$ENV_FILE" \
        || { echo "failed to pin ${image} in $ENV_FILE" >&2; exit 1; }
done
grep -q "=${PREFIX}/amp-observability:${TAG}\$" "$PLANE_ENV_FILE" \
    || { echo "failed to pin amp-observability in $PLANE_ENV_FILE" >&2; exit 1; }
echo "Pinned standalone images to ${PREFIX}/*:${TAG}"
