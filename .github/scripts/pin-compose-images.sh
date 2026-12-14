#!/usr/bin/env bash
# pin-compose-images.sh — point the Compose bundle and the Helm chart at
# released images.
#
# Rewrites the AMP image lines in deployments/compose/.env.example, and in
# the observability data plane's own observability/.env.example, from the
# locally built `amp-*:dev` tags to <registry>/<image>:<tag>, and the Helm
# chart's image (deployments/helm/amp/values.yaml) the same way, so a release
# bundle and chart run the images published for that release without
# building anything. A release tree from before the chart (a promotion of an
# older release candidate) has no chart, and only its bundle is pinned.
#
# Usage: pin-compose-images.sh <tag> <registry/org>   (run from the repo root)
#   e.g. pin-compose-images.sh v1.2.0 ghcr.io/wso2
set -euo pipefail

TAG="${1:?usage: pin-compose-images.sh <tag> <registry/org>}"
PREFIX="${2:?usage: pin-compose-images.sh <tag> <registry/org>}"
ENV_FILE="deployments/compose/.env.example"
PLANE_ENV_FILE="deployments/compose/observability/.env.example"
CHART_VALUES="deployments/helm/amp/values.yaml"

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
if [ ! -f "$CHART_VALUES" ]; then
    echo "Pinned the Compose bundle images to ${PREFIX}/*:${TAG} (no Helm chart in this tree)"
    exit 0
fi
# The chart's image: the repository and tag under the top-level image: key.
tmp="$(mktemp)"
sed -e "/^image:/,/^[^ ]/ s#^  repository: .*#  repository: ${PREFIX}/amp-api#" \
    -e "/^image:/,/^[^ ]/ s#^  tag: .*#  tag: ${TAG}#" \
    "$CHART_VALUES" > "$tmp"
mv "$tmp" "$CHART_VALUES"
[ "$(sed -n '/^image:/,/^[^ ]/p' "$CHART_VALUES" | grep -cE "^  (repository: ${PREFIX}/amp-api|tag: ${TAG})\$")" = 2 ] \
    || { echo "failed to pin the image in $CHART_VALUES" >&2; exit 1; }
echo "Pinned the Compose bundle and the Helm chart images to ${PREFIX}/*:${TAG}"
