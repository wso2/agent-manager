#!/usr/bin/env bash
# pin-compose-images.sh — point the Compose bundle at released images.
#
# Rewrites the AMP image lines in deployments/compose/.env.example, and in
# the observability data plane's own observability/.env.example, from the
# locally built `amp-*:dev` tags to <registry>/<image>:<tag>, so a release
# bundle runs the images published for that release without building anything.
#
# Usage: pin-compose-images.sh <tag> <registry/org>   (run from the repo root)
#   e.g. pin-compose-images.sh v1.2.0 ghcr.io/wso2
set -euo pipefail

TAG="${1:?usage: pin-compose-images.sh <tag> <registry/org>}"
PREFIX="${2:?usage: pin-compose-images.sh <tag> <registry/org>}"
ENV_FILE="deployments/compose/.env.example"
PLANE_ENV_FILE="deployments/compose/observability/.env.example"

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
echo "Pinned the Compose bundle images to ${PREFIX}/*:${TAG}"
