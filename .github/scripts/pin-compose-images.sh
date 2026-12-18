#!/usr/bin/env bash
# pin-compose-images.sh — point the Compose bundle and the Helm charts at
# released images.
#
# Rewrites the AMP image lines in deployments/compose/.env.example, and in
# the observability data plane's own observability/.env.example, from the
# locally built `amp-*:dev` tags to <registry>/<image>:<tag>, and the Helm
# chart's image (deployments/helm/amp/values.yaml) the same way, so a release
# bundle and chart run the images published for that release without
# building anything. Agent Discovery's scanner image is pinned too: in the
# bundle as ACP_AGENT_DISCOVERY_SCANNER_IMAGE, and in the chart as
# modules.shadow-ai-discovery.scannerImage. The observability data plane's chart
# (deployments/helm/amp-observability/values.yaml) is pinned too where the
# tree has it, and the evaluation runner's image in both .env.example files
# and in that chart's runner.image. A release tree from before the chart or
# the runner's line (a promotion of an older release candidate) has none, and
# only what it has is pinned.
#
# Usage: pin-compose-images.sh <tag> <registry/org>   (run from the repo root)
#   e.g. pin-compose-images.sh v1.2.0 ghcr.io/wso2
set -euo pipefail

TAG="${1:?usage: pin-compose-images.sh <tag> <registry/org>}"
PREFIX="${2:?usage: pin-compose-images.sh <tag> <registry/org>}"
ENV_FILE="deployments/compose/.env.example"
PLANE_ENV_FILE="deployments/compose/observability/.env.example"
CHART_VALUES="deployments/helm/amp/values.yaml"
PLANE_CHART_VALUES="deployments/helm/amp-observability/values.yaml"

for f in "$ENV_FILE" "$PLANE_ENV_FILE"; do
    [ -f "$f" ] || { echo "missing $f (run from the repo root)" >&2; exit 1; }
    tmp="$(mktemp)"
    sed -e "s#^AMP_API_IMAGE=.*#AMP_API_IMAGE=${PREFIX}/amp-api:${TAG}#" \
        -e "s#^AMP_OBSERVABILITY_IMAGE=.*#AMP_OBSERVABILITY_IMAGE=${PREFIX}/amp-observability:${TAG}#" \
        -e "s#^AMP_EVALUATION_RUNNER_IMAGE=.*#AMP_EVALUATION_RUNNER_IMAGE=${PREFIX}/amp-evaluation-runner:${TAG}#" \
        -e "s#^ACP_AGENT_DISCOVERY_SCANNER_IMAGE=.*#ACP_AGENT_DISCOVERY_SCANNER_IMAGE=${PREFIX}/acp-agent-discovery-scanner:${TAG}#" \
        "$f" > "$tmp"
    mv "$tmp" "$f"
    # The evaluation runner's image, where the tree runs a released one.
    if grep -q '^AMP_EVALUATION_RUNNER_IMAGE=' "$f"; then
        grep -q "^AMP_EVALUATION_RUNNER_IMAGE=${PREFIX}/amp-evaluation-runner:${TAG}\$" "$f" \
            || { echo "failed to pin amp-evaluation-runner in $f" >&2; exit 1; }
    fi
done

for image in amp-api amp-observability acp-agent-discovery-scanner; do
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
# Agent Discovery's scanner image: scannerImage under modules.shadow-ai-discovery.
tmp="$(mktemp)"
sed -e "/^  shadow-ai-discovery:/,/^  [^ ]/ s#^    scannerImage: .*#    scannerImage: ${PREFIX}/acp-agent-discovery-scanner:${TAG}#" \
    "$CHART_VALUES" > "$tmp"
mv "$tmp" "$CHART_VALUES"
grep -qx "    scannerImage: ${PREFIX}/acp-agent-discovery-scanner:${TAG}" "$CHART_VALUES" \
    || { echo "failed to pin the scanner image in $CHART_VALUES" >&2; exit 1; }
# The observability data plane's chart, where the tree has it.
if [ -f "$PLANE_CHART_VALUES" ]; then
    tmp="$(mktemp)"
    sed -e "/^image:/,/^[^ ]/ s#^  repository: .*#  repository: ${PREFIX}/amp-observability#" \
        -e "/^image:/,/^[^ ]/ s#^  tag: .*#  tag: ${TAG}#" \
        "$PLANE_CHART_VALUES" > "$tmp"
    mv "$tmp" "$PLANE_CHART_VALUES"
    [ "$(sed -n '/^image:/,/^[^ ]/p' "$PLANE_CHART_VALUES" | grep -cE "^  (repository: ${PREFIX}/amp-observability|tag: ${TAG})\$")" = 2 ] \
        || { echo "failed to pin the image in $PLANE_CHART_VALUES" >&2; exit 1; }
    # Its evaluation runner's image, under runner.image.
    if grep -q '^runner:' "$PLANE_CHART_VALUES"; then
        tmp="$(mktemp)"
        sed -e "/^runner:/,/^[^ ]/ s#^    repository: .*#    repository: ${PREFIX}/amp-evaluation-runner#" \
            -e "/^runner:/,/^[^ ]/ s#^    tag: .*#    tag: ${TAG}#" \
            "$PLANE_CHART_VALUES" > "$tmp"
        mv "$tmp" "$PLANE_CHART_VALUES"
        [ "$(sed -n '/^runner:/,/^[^ ]/p' "$PLANE_CHART_VALUES" | grep -cE "^    (repository: ${PREFIX}/amp-evaluation-runner|tag: ${TAG})\$")" = 2 ] \
            || { echo "failed to pin the runner's image in $PLANE_CHART_VALUES" >&2; exit 1; }
    fi
fi
echo "Pinned the Compose bundle and the Helm chart images to ${PREFIX}/*:${TAG}"
