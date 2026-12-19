#!/usr/bin/env bash
# test-stamp-product.sh — checks stamp-product.sh (the Compose bundle and the
# Helm chart) and build-compose-bundle.sh --product.
#
# Works on a copy of deployments/ and .github/, so the checkout is left alone.
# Needs Go and zip; the Compose checks also need `docker compose`, and the
# Helm chart's need `helm` (and the network, for the gateway chart); each is
# skipped without its tool. Runs from any directory.
set -euo pipefail

REPO_ROOT="$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir "$work/repo"
cp -R "$REPO_ROOT/deployments" "$REPO_ROOT/.github" "$work/repo/"
# A developer's own Compose settings (ACP_MODULES=none, say) would change what
# Compose renders; the checks are about the shipped files only.
rm -f "$work/repo/deployments/compose/.env" "$work/repo/deployments/compose/observability/.env"
ln -s "$REPO_ROOT/acp" "$work/repo/acp"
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

# An unknown product is refused, naming the known ones.
if out="$(bash .github/scripts/stamp-product.sh nope 2>&1)"; then
	echo "FAIL stamp-product.sh accepted an unknown product" >&2
	fail=1
elif [[ "$out" != *"unknown product 'nope' (known: ai-gateway)"* ]]; then
	echo "FAIL stamp-product.sh nope: unexpected message: $out" >&2
	fail=1
fi

bash .github/scripts/stamp-product.sh ai-gateway >/dev/null
check "x-modules default" grep -qxF 'x-modules: &modules ${ACP_MODULES:-ai-gateway,${COMPOSE_PROFILES:-}}' deployments/compose/docker-compose.yml
check "COMPOSE_PROFILES example" grep -qxF '#COMPOSE_PROFILES=observability,ai-hub,shadow-ai-discovery' deployments/compose/.env.example
check "release-product" test "$(cat .github/release-product)" = ai-gateway

check "chart values product" grep -qx 'product: ai-gateway' deployments/helm/acp/values.yaml
if command -v helm >/dev/null 2>&1; then
	chart=deployments/helm/acp
	check "chart name" test "$(helm show chart "$chart" | sed -n 's/^name: //p')" = choreo-ai-gateway
	check "chart description" grep -qx 'description: Choreo AI Gateway, part of Choreo AI and Agent Management, on Kubernetes' "$chart/Chart.yaml"
	check "observability plane chart name" \
		test "$(sed -n 's/^name: //p' deployments/helm/observability-plane/Chart.yaml)" = choreo-ai-gateway-observability-plane
	helm dependency build "$chart" >/dev/null
	chart_modules() { # chart_modules [helm args]: the Deployment's ACP_MODULES
		helm template acp "$chart" "$@" | grep -A1 'name: ACP_MODULES' | sed -n 's/^ *value: "\(.*\)"$/\1/p'
	}
	check "chart modules by default" test "$(chart_modules)" = ai-gateway
	check "chart modules with observability" test "$(chart_modules -f "$chart/ci/observability-values.yaml")" = ai-gateway,observability
	check "chart modules with the AI Hub" test "$(chart_modules --set modules.ai-hub.enabled=true)" = ai-gateway,ai-hub
	check "chart modules all off" test "$(chart_modules --set modules.ai-gateway.enabled=false)" = none
else
	echo "skip: helm is not installed"
fi

if docker compose version >/dev/null 2>&1; then
	modules() { # modules [COMPOSE_PROFILES]: acp's ACP_MODULES
		(cd deployments/compose && env -u ACP_MODULES COMPOSE_PROFILES="${1:-}" docker compose config --format json 2>/dev/null) |
			python3 -c 'import json,sys; print(json.load(sys.stdin)["services"]["acp"]["environment"]["ACP_MODULES"])'
	}
	check "modules with no .env" test "$(modules)" = "ai-gateway,"
	check "modules with observability" test "$(modules observability)" = "ai-gateway,observability"
else
	echo "skip: docker compose is not installed"
fi

# The bundle is named after the product and unpacks to its own folder.
bash .github/scripts/pin-compose-images.sh v2.0.0-m1 ghcr.io/example >/dev/null
bash .github/scripts/build-compose-bundle.sh --product ai-gateway 2.0.0-m1 "$work/dist" >/dev/null
got="$(cd "$work/dist" && ls | sort | tr '\n' ' ')"
want="choreo-ai-gateway-2.0.0-m1.tar.gz choreo-ai-gateway-2.0.0-m1.tar.gz.sha256 choreo-ai-gateway-2.0.0-m1.zip choreo-ai-gateway-2.0.0-m1.zip.sha256 "
check "bundle files: got '$got'" test "$got" = "$want"
listing="$(tar tzf "$work/dist/choreo-ai-gateway-2.0.0-m1.tar.gz")"
check "tar has docker-compose.yml under its folder" grep -qx 'choreo-ai-gateway-2.0.0-m1/docker-compose.yml' <<<"$listing"
check "tar leaves out the build overlay" test -z "$(grep 'docker-compose.build.yml' <<<"$listing")"
check "tar has nothing outside its folder" test -z "$(grep -v '^choreo-ai-gateway-2.0.0-m1/' <<<"$listing")"
zlisting="$(unzip -Z1 "$work/dist/choreo-ai-gateway-2.0.0-m1.zip")"
check "zip has docker-compose.yml under its folder" grep -qx 'choreo-ai-gateway-2.0.0-m1/docker-compose.yml' <<<"$zlisting"
check "zip leaves out the build overlay" test -z "$(grep 'docker-compose.build.yml' <<<"$zlisting")"
if bash .github/scripts/build-compose-bundle.sh 2.0.0-m1 "$work/dist2" >/dev/null 2>&1; then
	echo "FAIL build-compose-bundle.sh ran without --product" >&2
	fail=1
fi

# A tree with no chart (an older release being promoted) still gets the
# Compose stamp and the product.
mkdir "$work/nochart"
cp -R "$REPO_ROOT/deployments" "$REPO_ROOT/.github" "$work/nochart/"
ln -s "$REPO_ROOT/acp" "$work/nochart/acp"
rm -rf "$work/nochart/deployments/helm" "$work/nochart/deployments/compose/.env"
if out="$(cd "$work/nochart" && bash .github/scripts/stamp-product.sh ai-gateway 2>&1)"; then
	check "no-chart release-product" test "$(cat "$work/nochart/.github/release-product")" = ai-gateway
	check "no-chart message" grep -q 'charts none' <<<"$out"
else
	echo "FAIL stamp-product.sh failed on a tree with no chart: $out" >&2
	fail=1
fi

[ "$fail" = 0 ] && echo "ok: products stamp the Compose bundle and the Helm chart"
exit "$fail"
