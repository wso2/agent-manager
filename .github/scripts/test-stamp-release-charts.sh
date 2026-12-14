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
# both Helm charts at the release version: stamp-release.sh, then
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
rm -rf "$work/repo/deployments/helm/amp/charts" "$work/repo/deployments/helm/amp/Chart.lock"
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
gateway_tag="$(tr -d '[:space:]' <deployments/gateway-version)"
# A pre-release: the docs check passes without the network.
bash .github/scripts/stamp-release.sh "$version" ghcr.io/wso2 >/dev/null
check "gateway chart version stamped" grep -qx "version: $version" deployments/helm/gateway/Chart.yaml
check "product chart version stamped" grep -qx "version: $version" deployments/helm/amp/Chart.yaml
check "product chart's gateway dependency stamped" grep -qx "    version: $version" deployments/helm/amp/Chart.yaml
check "gateway appVersion" grep -qx "appVersion: \"$gateway_tag\"" deployments/helm/gateway/Chart.yaml
# The release commit's chart builds as the docs say: no stale lock to refuse it.
check "product chart builds at the release version" helm dependency build deployments/helm/amp >/dev/null

bash .github/scripts/package-charts.sh "$version" out >/dev/null
check "gateway package" test -f "out/gateway-$version.tgz"
check "product package" test -f "out/amp-$version.tgz"
if [ -f "out/gateway-$version.tgz" ]; then
	check "gateway package appVersion" test "$(helm show chart "out/gateway-$version.tgz" | sed -n 's/^appVersion: //p' | tr -d '"')" = "$gateway_tag"
fi
if [ -f "out/amp-$version.tgz" ]; then
	check "product package bundles the gateway chart" \
		grep -qx "version: $version" <<<"$(tar -xzOf "out/amp-$version.tgz" amp/charts/gateway/Chart.yaml)"
	check "product package appVersion" test "$(helm show chart "out/amp-$version.tgz" | sed -n 's/^appVersion: //p')" = "$version"
fi

# Packaging again at another version (a promotion) restamps both charts.
bash .github/scripts/package-charts.sh 2.0.0 out2 >/dev/null
check "promoted gateway package" test -f out2/gateway-2.0.0.tgz
if [ -f out2/amp-2.0.0.tgz ]; then
	check "promoted product package bundles the gateway chart" \
		grep -qx "version: 2.0.0" <<<"$(tar -xzOf out2/amp-2.0.0.tgz amp/charts/gateway/Chart.yaml)"
else
	echo "FAIL promoted product package" >&2
	fail=1
fi

if [ "$fail" = 0 ]; then echo "ok: a release stamps and packages both charts"; fi
exit "$fail"
