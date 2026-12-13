#!/usr/bin/env bash
# stamp-release.sh — stamp a release version into the Compose bundle.
#
# Pins deployments/compose/.env.example to the release's images and points
# the console's documentation links (console.docs_url in
# deployments/compose/amp.yaml) at the docs version this release ships
# with (release candidates and nightlies keep following /docs/latest), after
# checking that docs version is published.
#
# Usage: stamp-release.sh <target-version> <registry/org>   (run from the repo root)
set -euo pipefail

TARGET_VERSION="${1:?usage: stamp-release.sh <target-version> <registry/org>}"
PREFIX="${2:?usage: stamp-release.sh <target-version> <registry/org>}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
AMP_YAML="deployments/compose/amp.yaml"

DOCS_VERSION="$(bash "$SCRIPT_DIR/resolve-docs-version.sh" "$TARGET_VERSION")"
bash "$SCRIPT_DIR/assert-docs-version-published.sh" "$DOCS_VERSION" "$TARGET_VERSION"

bash "$SCRIPT_DIR/pin-compose-images.sh" "v${TARGET_VERSION}" "$PREFIX"

DOCS_URL="https://choreolabs.com/agent-platform/docs/${DOCS_VERSION:-latest}"
tmp="$(mktemp)"
sed "s#^\(  docs_url: \).*#\1${DOCS_URL}#" "$AMP_YAML" > "$tmp"
mv "$tmp" "$AMP_YAML"
grep -q "^  docs_url: ${DOCS_URL}\$" "$AMP_YAML" \
    || { echo "failed to set console.docs_url in $AMP_YAML" >&2; exit 1; }
echo "Console documentation links follow /docs/${DOCS_VERSION:-latest}"
