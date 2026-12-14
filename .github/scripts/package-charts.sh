#!/usr/bin/env bash
# package-charts.sh — packages the Helm charts a release publishes, at one
# version: the gateway chart (deployments/helm/gateway), with the gateway
# image tag as its appVersion, and the product chart (deployments/helm/amp),
# which bundles that gateway chart. The release, the promotion and the Helm
# smoke all package with it, so what is smoked is what is pushed.
#
# A release tree from before the gateway chart packages the product chart
# alone, with the dependencies its Chart.lock pins.
#
# Usage: package-charts.sh <version> <out-dir>   (run from the repo root)
set -euo pipefail

VERSION="${1:?usage: package-charts.sh <version> <out-dir>}"
OUT="${2:?usage: package-charts.sh <version> <out-dir>}"
mkdir -p "$OUT"

if [ -d deployments/helm/gateway ]; then
    bash "$(dirname "$0")/stamp-chart-versions.sh" "$VERSION"
    gateway_tag="$(tr -d '[:space:]' <deployments/gateway-version)"
    helm package deployments/helm/gateway --version "$VERSION" --app-version "$gateway_tag" -d "$OUT"
    # The gateway chart's copy inside the product chart, at this version.
    helm dependency update deployments/helm/amp
else
    helm dependency build deployments/helm/amp
fi
helm package deployments/helm/amp --version "$VERSION" --app-version "$VERSION" -d "$OUT"
