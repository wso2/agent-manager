#!/usr/bin/env bash
# stamp-product.sh — make the Compose bundle a product's distribution.
#
# A product (acp/config/products.yaml) is the core plus the
# modules on by default. This writes its modules into docker-compose.yml's
# x-modules default, names its optional modules in .env.example's
# COMPOSE_PROFILES example, names the Helm charts after the product (the
# product chart <dist>, the observability plane's <dist>-observability-plane:
# Chart.yaml name and description) and sets its values.yaml product and each module's
# enabled default (on for the product's modules, off for its optional ones),
# and records the product in .github/release-product so a promotion rebuilds
# the same distribution. Run it in the release commit, after stamp-release.sh.
#
# Usage: stamp-product.sh <product>   (run from the repo root)
set -euo pipefail

PRODUCT="${1:?usage: stamp-product.sh <product>}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
COMPOSE_FILE="deployments/compose/docker-compose.yml"
ENV_FILE="deployments/compose/.env.example"

info="$(bash "$SCRIPT_DIR/product-info.sh" "$PRODUCT")"
value() { sed -n "s/^$1=//p" <<<"$info"; }
MODULES="$(value modules)"
OPTIONAL="$(value optional)"
TITLE="$(value title)"
DIST="$(value dist)"
CHART_DIR="deployments/helm/acp"

tmp="$(mktemp)"
sed "s#^x-modules: &modules .*#x-modules: \&modules \${ACP_MODULES:-${MODULES},\${COMPOSE_PROFILES:-}}#" "$COMPOSE_FILE" > "$tmp"
mv "$tmp" "$COMPOSE_FILE"
grep -qF "x-modules: &modules \${ACP_MODULES:-${MODULES},\${COMPOSE_PROFILES:-}}" "$COMPOSE_FILE" \
    || { echo "failed to set x-modules in $COMPOSE_FILE" >&2; exit 1; }

tmp="$(mktemp)"
if [ -n "$OPTIONAL" ]; then
    sed "s/^#COMPOSE_PROFILES=.*/#COMPOSE_PROFILES=${OPTIONAL}/" "$ENV_FILE" > "$tmp"
else
    grep -v '^#COMPOSE_PROFILES=' "$ENV_FILE" > "$tmp"
fi
mv "$tmp" "$ENV_FILE"

# A release tree from before the chart (a promotion of an older pre-release)
# has none: stamp the Compose bundle and the product only.
CHART_STAMPED=none
if [ -f "$CHART_DIR/Chart.yaml" ]; then
    # The chart: its name and description, and in values.yaml the product and
    # each module's enabled default. A module of the product the chart does not
    # list is an error, so the chart never ships without it.
    tmp="$(mktemp)"
    sed -e "s/^name: .*/name: ${DIST}/" \
        -e "s/^description: .*/description: ${TITLE}, part of Choreo AI and Agent Management, on Kubernetes/" \
        "$CHART_DIR/Chart.yaml" > "$tmp"
    mv "$tmp" "$CHART_DIR/Chart.yaml"
    grep -qx "name: ${DIST}" "$CHART_DIR/Chart.yaml" \
        || { echo "failed to set the chart name in $CHART_DIR/Chart.yaml" >&2; exit 1; }
    tmp="$(mktemp)"
    awk -v product="$PRODUCT" -v on="$MODULES" -v off="$OPTIONAL" '
        BEGIN {
            n = split(on, a, ","); for (i = 1; i <= n; i++) if (a[i] != "") want[a[i]] = "true"
            n = split(off, b, ","); for (i = 1; i <= n; i++) if (b[i] != "") want[b[i]] = "false"
        }
        /^product: / { print "product: " product; next }
        /^[^ #]/ { inmodules = ($0 == "modules:"); current = "" }
        inmodules && /^  [a-z][a-z0-9-]*:$/ { current = substr($0, 3, length($0) - 3) }
        inmodules && current != "" && /^    enabled: / {
            if (current in want) { print "    enabled: " want[current]; seen[current] = 1; next }
            print "    enabled: false"; next
        }
        { print }
        END { for (m in want) if (!(m in seen)) { print "values.yaml lists no module " m > "/dev/stderr"; exit 1 } }
    ' "$CHART_DIR/values.yaml" > "$tmp" || { rm -f "$tmp"; echo "failed to stamp $CHART_DIR/values.yaml" >&2; exit 1; }
    mv "$tmp" "$CHART_DIR/values.yaml"
    CHART_STAMPED="$DIST"
fi
# The observability plane's chart is published per product too, as
# <dist>-observability-plane, so products released at the same version don't
# overwrite each other's. Its resources keep the name observability-plane.
PLANE_CHART="deployments/helm/observability-plane/Chart.yaml"
if [ -f "$PLANE_CHART" ]; then
    tmp="$(mktemp)"
    sed -e "s/^name: .*/name: ${DIST}-observability-plane/" \
        -e "s/^description: .*/description: The observability plane of ${TITLE}, part of Choreo AI and Agent Management, on Kubernetes/" \
        "$PLANE_CHART" > "$tmp"
    mv "$tmp" "$PLANE_CHART"
    grep -qx "name: ${DIST}-observability-plane" "$PLANE_CHART" \
        || { echo "failed to set the chart name in $PLANE_CHART" >&2; exit 1; }
    CHART_STAMPED="${CHART_STAMPED} and ${DIST}-observability-plane"
fi

echo "$PRODUCT" > .github/release-product
echo "Stamped product ${PRODUCT}: modules ${MODULES}, optional ${OPTIONAL:-none}, charts ${CHART_STAMPED}"
