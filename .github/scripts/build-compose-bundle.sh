#!/usr/bin/env bash
# Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
#
# Choreo Labs licenses this file to you under the Apache License,
# Version 2.0 (the "License"); you may not use this file except
# in compliance with the License.
# You may obtain a copy of the License at
#
# http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing,
# software distributed under the License is distributed on an
# "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
# KIND, either express or implied. See the License for the
# specific language governing permissions and limitations
# under the License.

# build-compose-bundle.sh — package the Docker Compose bundle attached to a release.
#
# The bundle is deployments/compose without the overlays that build from
# source (docker-compose.build.yml, docker-compose.dev.yml,
# docker-compose.core.yml) or run an image that is built from source (the two
# docker-compose.evaluation.yml), so
# `tar xzf <dist>-<version>.tar.gz && cd <dist>-<version> && cp .env.example .env && docker compose up -d --wait`
# runs the released images with nothing else to download from this repository.
# It also holds observability/, the observability data plane on its own for
# production, which reads the same observability.yaml, and gateway-standalone/,
# an AI Gateway of your own, which reads the bundled gateway's files beside it.
# The same bundle is also written as a .zip, for Windows (Expand-Archive).
# Run pin-compose-images.sh first.
#
# The archives are named after the product (products.yaml's dist) and unpack
# to a folder of the same name with the version, choreo-ai-gateway-2.0.0/.
#
# Usage: build-compose-bundle.sh --product <product> <version> <out-dir>   (run from the repo root)
set -euo pipefail

USAGE="usage: build-compose-bundle.sh --product <product> <version> <out-dir>"
[ "${1:-}" = --product ] || { echo "$USAGE" >&2; exit 2; }
PRODUCT="${2:?$USAGE}"
VERSION="${3:?$USAGE}"
OUT_DIR="${4:?$USAGE}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DIST="$(bash "$SCRIPT_DIR/product-info.sh" "$PRODUCT" | sed -n 's/^dist=//p')"
mkdir -p "$OUT_DIR"

for f in deployments/compose/.env.example deployments/compose/observability/.env.example; do
    # [a-z-]: an image name can have more than one word (acp-agent-discovery-scanner).
    if grep -qE '^AMP_[A-Z_]+_IMAGE=amp-[a-z-]+:dev$' "$f"; then
        echo "$f still uses local images; run pin-compose-images.sh first" >&2
        exit 1
    fi
done

command -v zip >/dev/null 2>&1 || { echo "zip is needed to build the .zip bundle" >&2; exit 1; }
sha() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi; }

EXCLUDED=(compose/docker-compose.dev.yml compose/docker-compose.build.yml compose/docker-compose.core.yml
          compose/docker-compose.evaluation.yml compose/observability/docker-compose.evaluation.yml
          compose/.env compose/observability/.env compose/gateway-standalone/.env compose/secrets)
NAME="${DIST}-${VERSION}"
OUT_ABS="$(cd "$OUT_DIR" && pwd)"

# Stage the bundle under its own folder name, then archive that.
stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT
tar_excludes=()
for f in "${EXCLUDED[@]}"; do tar_excludes+=(--exclude "$f"); done
tar -cf - -C deployments "${tar_excludes[@]}" compose | tar -xf - -C "$stage"
mv "$stage/compose" "$stage/$NAME"

tar -czf "${OUT_ABS}/${NAME}.tar.gz" -C "$stage" "$NAME"

rm -f "${OUT_ABS}/${NAME}.zip"
( cd "$stage" && zip -qr "${OUT_ABS}/${NAME}.zip" "$NAME" )

for ext in tar.gz zip; do
    ( cd "$OUT_ABS" && sha "${NAME}.${ext}" > "${NAME}.${ext}.sha256" )
    echo "Built ${OUT_DIR}/${NAME}.${ext}"
done
