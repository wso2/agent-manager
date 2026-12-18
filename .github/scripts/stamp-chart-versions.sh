#!/usr/bin/env bash
# Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
#
# Choreo Labs LLC licenses this file to you under the Apache License,
# Version 2.0 (the "License"); you may not use this file except
# in compliance with the License.
# You may obtain a copy of the License at
#
# http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing,
# software distributed under the License is distributed on an
# "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
# KIND, either express or implied.  See the License for the
# specific language governing permissions and limitations
# under the License.

# stamp-chart-versions.sh — sets the Helm charts' version, and the product
# chart's dependency on the gateway chart, to a release version: they are
# released together at one version. The observability data plane's chart is
# stamped too where the tree has it.
#
# Usage: stamp-chart-versions.sh <version>   (run from the repo root)
set -euo pipefail

VERSION="${1:?usage: stamp-chart-versions.sh <version>}"
GATEWAY_CHART="deployments/helm/gateway/Chart.yaml"
PRODUCT_CHART="deployments/helm/acp/Chart.yaml"
OBSERVABILITY_CHART="deployments/helm/observability-plane/Chart.yaml"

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

if [ -f "$OBSERVABILITY_CHART" ]; then
    tmp="$(mktemp)"
    sed -E "s/^version: .*/version: ${VERSION}/" "$OBSERVABILITY_CHART" >"$tmp"
    cat "$tmp" >"$OBSERVABILITY_CHART"
    rm -f "$tmp"
    [ "$(grep -cx "version: ${VERSION}" "$OBSERVABILITY_CHART")" = 1 ] \
        || { echo "failed to set the version in $OBSERVABILITY_CHART" >&2; exit 1; }
fi
