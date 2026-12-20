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

# test-stamp-release-charts.sh — checks that a release stamps and packages
# the Helm charts at the release version: stamp-release.sh, then
# package-charts.sh, as the release workflow runs them.
#
# Works on a copy of deployments/ and .github/, so the checkout is left alone.
# Needs helm. Runs from any directory.
set -euo pipefail

REPO_ROOT="$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir "$work/repo"
cp -R "$REPO_ROOT/deployments" "$REPO_ROOT/.github" "$work/repo/"
rm -rf "$work/repo/deployments/helm/acp/charts" "$work/repo/deployments/helm/acp/Chart.lock"
cd "$work/repo"
fail=0
check() { # check <description> <command...>
	local what="$1"
	shift
	if ! "$@"; then
		echo "FAIL $what" >&2
		fail=1
	fi
}

version=2.0.0-m1
image_tag=choreo-ai-gateway-$version
gateway_tag="$(tr -d '[:space:]' <deployments/gateway-version)"
# A pre-release: the docs check passes without the network.
bash .github/scripts/stamp-release.sh "$version" "$image_tag" ghcr.io/wso2 >/dev/null
check "gateway chart version stamped" grep -qx "version: $version" deployments/helm/gateway/Chart.yaml
check "product chart version stamped" grep -qx "version: $version" deployments/helm/acp/Chart.yaml
check "product chart's gateway dependency stamped" grep -qx "    version: $version" deployments/helm/acp/Chart.yaml
check "gateway appVersion" grep -qx "appVersion: \"$gateway_tag\"" deployments/helm/gateway/Chart.yaml
check "observability chart version stamped" grep -qx "version: $version" deployments/helm/observability-plane/Chart.yaml
check "observability chart image pinned" test "$(sed -n '/^image:/,/^[^ ]/p' deployments/helm/observability-plane/values.yaml |
	grep -cxE "  (repository: ghcr.io/wso2/agent-manager/observability-controller|tag: $image_tag)")" = 2
check "observability chart runner image pinned" test "$(sed -n '/^runner:/,/^[^ ]/p' deployments/helm/observability-plane/values.yaml |
	grep -cxE "    (repository: ghcr.io/wso2/agent-manager/evaluation-runner|tag: $image_tag)")" = 2
for f in deployments/compose/.env.example deployments/compose/observability/.env.example; do
	check "$f runner image pinned" grep -qx "EVALUATION_RUNNER_IMAGE=ghcr.io/wso2/agent-manager/evaluation-runner:$image_tag" "$f"
done
for f in deployments/compose/docker-compose.evaluation.yml deployments/compose/observability/docker-compose.evaluation.yml; do
	check "$f takes the runner image from .env" grep -qF "image: \${EVALUATION_RUNNER_IMAGE:-" "$f"
done
check "product chart's scanner image pinned" \
	grep -qx "    scannerImage: ghcr.io/wso2/agent-manager/agent-discovery-scanner:$image_tag" deployments/helm/acp/values.yaml
check "bundle's scanner image pinned" \
	grep -qx "AGENT_DISCOVERY_SCANNER_IMAGE=ghcr.io/wso2/agent-manager/agent-discovery-scanner:$image_tag" deployments/compose/.env.example
# The release commit's chart builds as the docs say: no stale lock to refuse it.
check "product chart builds at the release version" helm dependency build deployments/helm/acp >/dev/null

bash .github/scripts/package-charts.sh "$version" out >/dev/null
check "product package" test -f "out/acp-$version.tgz"
# The gateway chart ships only inside the product chart; the observability
# data plane's chart beside it.
check "the product and observability charts are packaged" test "$(ls out | tr '\n' ' ')" = "acp-$version.tgz observability-plane-$version.tgz "
if [ -f "out/acp-$version.tgz" ]; then
	check "bundled gateway appVersion" \
		grep -qxE "appVersion: \"?$gateway_tag\"?" <<<"$(tar -xzOf "out/acp-$version.tgz" acp/charts/gateway/Chart.yaml)"
	check "product package bundles the gateway chart" \
		grep -qx "version: $version" <<<"$(tar -xzOf "out/acp-$version.tgz" acp/charts/gateway/Chart.yaml)"
	check "product package appVersion" test "$(helm show chart "out/acp-$version.tgz" | sed -n 's/^appVersion: //p')" = "$version"
fi
if [ -f "out/observability-plane-$version.tgz" ]; then
	check "observability package appVersion" \
		test "$(helm show chart "out/observability-plane-$version.tgz" | sed -n 's/^appVersion: //p')" = "$version"
	check "observability package runs the pinned image" \
		grep -qx "  repository: ghcr.io/wso2/agent-manager/observability-controller" <<<"$(helm show values "out/observability-plane-$version.tgz")"
	check "observability package runs the pinned runner image" \
		grep -qx "    repository: ghcr.io/wso2/agent-manager/evaluation-runner" <<<"$(helm show values "out/observability-plane-$version.tgz")"
fi

# Packaging again at another version (a promotion) restamps both charts.
bash .github/scripts/package-charts.sh 2.0.0 out2 >/dev/null
check "promoted: the product and observability charts" test "$(ls out2 | tr '\n' ' ')" = "acp-2.0.0.tgz observability-plane-2.0.0.tgz "
if [ -f out2/acp-2.0.0.tgz ]; then
	check "promoted product package bundles the gateway chart" \
		grep -qx "version: 2.0.0" <<<"$(tar -xzOf out2/acp-2.0.0.tgz acp/charts/gateway/Chart.yaml)"
else
	echo "FAIL promoted product package" >&2
	fail=1
fi

if [ "$fail" = 0 ]; then echo "ok: a release stamps the charts and packages the product and observability charts"; fi
exit "$fail"
