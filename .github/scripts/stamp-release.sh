#!/usr/bin/env bash
# stamp-release.sh — stamp a release version into the Compose bundle.
#
# Pins deployments/compose/.env.example and the Helm charts to the release's
# images (acp-api, acp-observability and amp-evaluation-runner), writes the
# AI Gateway tag (deployments/gateway-version) into every file that runs the
# gateway, sets both Helm charts' version to the release's,
# and points the console's documentation links (console.docs_url in
# deployments/compose/config.yaml, console.docsUrl in the chart's values.yaml) at
# the docs version this release ships with (release candidates and nightlies
# keep following /docs/latest), after checking that docs version is published.
#
# Usage: stamp-release.sh <target-version> <registry/org>   (run from the repo root)
set -euo pipefail

TARGET_VERSION="${1:?usage: stamp-release.sh <target-version> <registry/org>}"
PREFIX="${2:?usage: stamp-release.sh <target-version> <registry/org>}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CONFIG_YAML="deployments/compose/config.yaml"
CHART_VALUES="deployments/helm/acp/values.yaml"

DOCS_VERSION="$(bash "$SCRIPT_DIR/resolve-docs-version.sh" "$TARGET_VERSION")"
bash "$SCRIPT_DIR/assert-docs-version-published.sh" "$DOCS_VERSION" "$TARGET_VERSION"

bash "$SCRIPT_DIR/pin-compose-images.sh" "v${TARGET_VERSION}" "$PREFIX"
# A release tree from before the gateway chart has no gateway tag file.
if [ -f deployments/gateway-version ]; then
    bash "$SCRIPT_DIR/stamp-gateway-version.sh"
    bash "$SCRIPT_DIR/stamp-chart-versions.sh" "$TARGET_VERSION"
fi

DOCS_URL="https://choreolabs.com/agent-platform/docs/${DOCS_VERSION:-latest}"
tmp="$(mktemp)"
sed "s#^\(  docs_url: \).*#\1${DOCS_URL}#" "$CONFIG_YAML" > "$tmp"
mv "$tmp" "$CONFIG_YAML"
grep -q "^  docs_url: ${DOCS_URL}\$" "$CONFIG_YAML" \
    || { echo "failed to set console.docs_url in $CONFIG_YAML" >&2; exit 1; }
# A release tree from before the chart has none to stamp.
if [ -f "$CHART_VALUES" ]; then
    tmp="$(mktemp)"
    sed "s#^\(  docsUrl: \).*#\1${DOCS_URL}#" "$CHART_VALUES" > "$tmp"
    mv "$tmp" "$CHART_VALUES"
    grep -q "^  docsUrl: ${DOCS_URL}\$" "$CHART_VALUES" \
        || { echo "failed to set console.docsUrl in $CHART_VALUES" >&2; exit 1; }
fi
echo "Console documentation links follow /docs/${DOCS_VERSION:-latest}"
