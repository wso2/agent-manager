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

# package-charts.sh — packages the Helm charts a release publishes: the
# product chart (deployments/helm/acp) at the release version, bundling the
# gateway chart (deployments/helm/gateway) stamped to the same version, and
# beside it the observability data plane's chart
# (deployments/helm/observability-plane) at that version, where the tree has
# it. The gateway chart is not published on its own: mode gateway of the
# product chart runs a gateway of your own. The release, the promotion and
# the Helm smoke all package with it, so what is smoked is what is pushed.
#
# A release tree from before the gateway chart packages the product chart with
# the dependencies its Chart.lock pins.
#
# Usage: package-charts.sh <version> <out-dir>   (run from the repo root)
set -euo pipefail

VERSION="${1:?usage: package-charts.sh <version> <out-dir>}"
OUT="${2:?usage: package-charts.sh <version> <out-dir>}"
mkdir -p "$OUT"

if [ -d deployments/helm/gateway ]; then
    bash "$(dirname "$0")/stamp-chart-versions.sh" "$VERSION"
    # The gateway chart's copy inside the product chart, at this version.
    helm dependency update deployments/helm/acp
else
    helm dependency build deployments/helm/acp
fi
helm package deployments/helm/acp --version "$VERSION" --app-version "$VERSION" -d "$OUT"
if [ -d deployments/helm/observability-plane ]; then
    helm package deployments/helm/observability-plane --version "$VERSION" --app-version "$VERSION" -d "$OUT"
fi
