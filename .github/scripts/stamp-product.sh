#!/usr/bin/env bash
# stamp-product.sh — make the Compose bundle a product's distribution.
#
# A product (agent-manager-service/config/products.yaml) is the core plus the
# modules on by default. This writes its modules into docker-compose.yml's
# x-modules default, names its optional modules in .env.example's
# COMPOSE_PROFILES example, and records the product in .github/release-product
# so a promotion rebuilds the same distribution. Run it in the release commit,
# after stamp-release.sh.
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

tmp="$(mktemp)"
sed "s#^x-modules: &modules .*#x-modules: \&modules \${AMP_MODULES:-${MODULES},\${COMPOSE_PROFILES:-}}#" "$COMPOSE_FILE" > "$tmp"
mv "$tmp" "$COMPOSE_FILE"
grep -qF "x-modules: &modules \${AMP_MODULES:-${MODULES},\${COMPOSE_PROFILES:-}}" "$COMPOSE_FILE" \
    || { echo "failed to set x-modules in $COMPOSE_FILE" >&2; exit 1; }

tmp="$(mktemp)"
if [ -n "$OPTIONAL" ]; then
    sed "s/^#COMPOSE_PROFILES=.*/#COMPOSE_PROFILES=${OPTIONAL}/" "$ENV_FILE" > "$tmp"
else
    grep -v '^#COMPOSE_PROFILES=' "$ENV_FILE" > "$tmp"
fi
mv "$tmp" "$ENV_FILE"

echo "$PRODUCT" > .github/release-product
echo "Stamped product ${PRODUCT}: modules ${MODULES}, optional ${OPTIONAL:-none}"
