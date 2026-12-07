#!/usr/bin/env bash
# build-standalone-bundle.sh — package the Docker Compose bundle attached to a release.
#
# The bundle is deployments/standalone without the overlays that build from
# source (docker-compose.build.yml, docker-compose.observability-build.yml,
# docker-compose.dev.yml, docker-compose.core.yml) and the bundled ClickHouse,
# for development only (docker-compose.observability-clickhouse.yml), so
# `tar xzf … && cd standalone && cp .env.example .env && docker compose up -d --wait`
# runs the released images with nothing else to download from this repository.
# The same bundle is also written as a .zip, for Windows (Expand-Archive).
# Run pin-standalone-images.sh first.
#
# Usage: build-standalone-bundle.sh <version> <out-dir>   (run from the repo root)
set -euo pipefail

VERSION="${1:?usage: build-standalone-bundle.sh <version> <out-dir>}"
OUT_DIR="${2:?usage: build-standalone-bundle.sh <version> <out-dir>}"
mkdir -p "$OUT_DIR"

if grep -qE '^AMP_[A-Z_]+_IMAGE=amp-[a-z]+:lite$' deployments/standalone/.env.example; then
    echo "deployments/standalone/.env.example still uses local images; run pin-standalone-images.sh first" >&2
    exit 1
fi

command -v zip >/dev/null 2>&1 || { echo "zip is needed to build the .zip bundle" >&2; exit 1; }
sha() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi; }

EXCLUDED=(standalone/docker-compose.dev.yml standalone/docker-compose.build.yml standalone/docker-compose.observability-build.yml standalone/docker-compose.core.yml standalone/docker-compose.observability-clickhouse.yml standalone/.env)
NAME="choreolabs-agent-manager-standalone-${VERSION}"
OUT_ABS="$(cd "$OUT_DIR" && pwd)"

tar_excludes=()
for f in "${EXCLUDED[@]}"; do tar_excludes+=(--exclude "$f"); done
tar -czf "${OUT_ABS}/${NAME}.tar.gz" -C deployments "${tar_excludes[@]}" standalone

rm -f "${OUT_ABS}/${NAME}.zip"
( cd deployments && zip -qr "${OUT_ABS}/${NAME}.zip" standalone -x "${EXCLUDED[@]}" )

for ext in tar.gz zip; do
    ( cd "$OUT_ABS" && sha "${NAME}.${ext}" > "${NAME}.${ext}.sha256" )
    echo "Built ${OUT_DIR}/${NAME}.${ext}"
done
