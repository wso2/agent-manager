#!/usr/bin/env bash
# pin-compose-images.sh — point the Compose bundle and the Helm charts at
# released images.
#
# The images are published under <registry/org>/agent-manager/: acp (the
# control plane), observability-controller and evaluation-runner (the
# observability plane) and agent-discovery-scanner (the scan a user runs on
# their own machine). This rewrites their lines in
# deployments/compose/.env.example and the observability plane's own
# observability/.env.example from the locally built `<image>:dev` tags to
# <registry/org>/agent-manager/<image>:<tag>, and the same images in both Helm
# charts: the product chart's image and
# modules.shadow-ai-discovery.scannerImage, and the observability plane
# chart's image and runner.image. A release bundle and chart then run the
# images published for that release without building anything.
#
# Usage: pin-compose-images.sh <tag> <registry/org>   (run from the repo root)
#   e.g. pin-compose-images.sh choreo-ai-gateway-2.0.0 ghcr.io/wso2
set -euo pipefail

TAG="${1:?usage: pin-compose-images.sh <tag> <registry/org>}"
PREFIX="${2:?usage: pin-compose-images.sh <tag> <registry/org>}/agent-manager"
ENV_FILE="deployments/compose/.env.example"
PLANE_ENV_FILE="deployments/compose/observability/.env.example"
CHART_VALUES="deployments/helm/acp/values.yaml"
PLANE_CHART_VALUES="deployments/helm/observability-plane/values.yaml"

for f in "$ENV_FILE" "$PLANE_ENV_FILE" "$CHART_VALUES" "$PLANE_CHART_VALUES"; do
    [ -f "$f" ] || { echo "missing $f (run from the repo root)" >&2; exit 1; }
done

for f in "$ENV_FILE" "$PLANE_ENV_FILE"; do
    tmp="$(mktemp)"
    sed -e "s#^ACP_IMAGE=.*#ACP_IMAGE=${PREFIX}/acp:${TAG}#" \
        -e "s#^OBSERVABILITY_CONTROLLER_IMAGE=.*#OBSERVABILITY_CONTROLLER_IMAGE=${PREFIX}/observability-controller:${TAG}#" \
        -e "s#^EVALUATION_RUNNER_IMAGE=.*#EVALUATION_RUNNER_IMAGE=${PREFIX}/evaluation-runner:${TAG}#" \
        -e "s#^AGENT_DISCOVERY_SCANNER_IMAGE=.*#AGENT_DISCOVERY_SCANNER_IMAGE=${PREFIX}/agent-discovery-scanner:${TAG}#" \
        "$f" > "$tmp"
    mv "$tmp" "$f"
done
for image in acp observability-controller evaluation-runner agent-discovery-scanner; do
    grep -q "=${PREFIX}/${image}:${TAG}\$" "$ENV_FILE" \
        || { echo "failed to pin ${image} in $ENV_FILE" >&2; exit 1; }
done
for image in observability-controller evaluation-runner; do
    grep -q "=${PREFIX}/${image}:${TAG}\$" "$PLANE_ENV_FILE" \
        || { echo "failed to pin ${image} in $PLANE_ENV_FILE" >&2; exit 1; }
done

# pin_image <values file> <top-level key> <indent> <repository>: the repository
# and tag under <key>'s image, at <indent>.
pin_image() {
    local file="$1" key="$2" indent="$3" repo="$4" tmp
    tmp="$(mktemp)"
    sed -e "/^${key}:/,/^[^ ]/ s#^${indent}repository: .*#${indent}repository: ${repo}#" \
        -e "/^${key}:/,/^[^ ]/ s#^${indent}tag: .*#${indent}tag: ${TAG}#" \
        "$file" > "$tmp"
    mv "$tmp" "$file"
    [ "$(sed -n "/^${key}:/,/^[^ ]/p" "$file" | grep -cE "^${indent}(repository: ${repo}|tag: ${TAG})\$")" = 2 ] \
        || { echo "failed to pin ${key}'s image in $file" >&2; exit 1; }
}

pin_image "$CHART_VALUES" image "  " "${PREFIX}/acp"
tmp="$(mktemp)"
sed -e "/^  shadow-ai-discovery:/,/^  [^ ]/ s#^    scannerImage: .*#    scannerImage: ${PREFIX}/agent-discovery-scanner:${TAG}#" \
    "$CHART_VALUES" > "$tmp"
mv "$tmp" "$CHART_VALUES"
grep -qx "    scannerImage: ${PREFIX}/agent-discovery-scanner:${TAG}" "$CHART_VALUES" \
    || { echo "failed to pin the scanner image in $CHART_VALUES" >&2; exit 1; }

pin_image "$PLANE_CHART_VALUES" image "  " "${PREFIX}/observability-controller"
pin_image "$PLANE_CHART_VALUES" runner "    " "${PREFIX}/evaluation-runner"

echo "Pinned the Compose bundle and the Helm charts' images to ${PREFIX}/*:${TAG}"
