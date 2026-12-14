#!/usr/bin/env bash
# stamp-chart-versions.sh — sets both Helm charts' version, and the product
# chart's dependency on the gateway chart, to a release version: the two are
# released together at one version.
#
# Usage: stamp-chart-versions.sh <version>   (run from the repo root)
set -euo pipefail

VERSION="${1:?usage: stamp-chart-versions.sh <version>}"
GATEWAY_CHART="deployments/helm/gateway/Chart.yaml"
PRODUCT_CHART="deployments/helm/amp/Chart.yaml"

for f in "$GATEWAY_CHART" "$PRODUCT_CHART"; do
    [ -f "$f" ] || { echo "missing $f (run from the repo root)" >&2; exit 1; }
    tmp="$(mktemp)"
    sed -E "s/^version: .*/version: ${VERSION}/" "$f" >"$tmp"
    cat "$tmp" >"$f"
    rm -f "$tmp"
done
tmp="$(mktemp)"
sed -E "/^  - name: gateway$/,/^    condition:/ s/^    version: .*/    version: ${VERSION}/" "$PRODUCT_CHART" >"$tmp"
cat "$tmp" >"$PRODUCT_CHART"
rm -f "$tmp"

[ "$(grep -cx "version: ${VERSION}" "$GATEWAY_CHART")" = 1 ] \
    || { echo "failed to set the version in $GATEWAY_CHART" >&2; exit 1; }
[ "$(grep -cE "^(  )?  version: ${VERSION}\$|^version: ${VERSION}\$" "$PRODUCT_CHART")" = 2 ] \
    || { echo "failed to set the version and the gateway dependency's in $PRODUCT_CHART" >&2; exit 1; }
