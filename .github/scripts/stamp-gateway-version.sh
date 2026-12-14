#!/usr/bin/env bash
# stamp-gateway-version.sh — writes an AI Gateway image tag into every file
# that runs the gateway: the gateway chart's images and appVersion, the
# Compose stack's defaults and .env.example, and the standalone gateway's.
#
# Usage: stamp-gateway-version.sh [<tag>]   (run from the repo root)
#   <tag>  the gateway-controller / gateway-runtime tag on
#          ghcr.io/wso2/api-platform; also written to deployments/gateway-version.
#          Default: the tag deployments/gateway-version holds.
set -euo pipefail

# shellcheck source=.github/scripts/gateway-version-files.sh
source "$(dirname "$0")/gateway-version-files.sh"
tag="${1:-$(tr -d '[:space:]' <"$GATEWAY_VERSION_FILE")}"
tag="${tag#v}"
[[ "$tag" =~ ^[0-9A-Za-z][0-9A-Za-z._-]*$ ]] || { echo "not an image tag: '$tag'" >&2; exit 2; }

printf '%s\n' "$tag" >"$GATEWAY_VERSION_FILE"
for f in "${GATEWAY_TAG_FILES[@]}"; do
    [ -f "$f" ] || { echo "missing $f (run from the repo root)" >&2; exit 1; }
    set_gateway_tag "$f" "$tag"
done
bash "$(dirname "$0")/check-gateway-version.sh"
