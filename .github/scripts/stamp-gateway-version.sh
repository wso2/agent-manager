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

# stamp-gateway-version.sh — writes an AI Gateway release version into every
# file that runs the gateway: the product chart's ai-gateway dependency, the
# Compose stack's image defaults and .env.example, and the standalone gateway's.
#
# Usage: stamp-gateway-version.sh [<version>]   (run from the repo root)
#   <version>  the ai-gateway release api-platform published: the chart
#              oci://ghcr.io/wso2/api-platform/helm-charts/ai-gateway and the
#              ai-gateway-controller / ai-gateway-runtime images on
#              ghcr.io/wso2/api-platform; also written to deployments/gateway-version.
#              Default: the version deployments/gateway-version holds.
set -euo pipefail

# shellcheck source=.github/scripts/gateway-version-files.sh
source "$(dirname "$0")/gateway-version-files.sh"
tag="${1:-$(tr -d '[:space:]' <"$GATEWAY_VERSION_FILE")}"
tag="${tag#v}"
[[ "$tag" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] || { echo "not a version: '$tag'" >&2; exit 2; }

printf '%s\n' "$tag" >"$GATEWAY_VERSION_FILE"
for f in "${GATEWAY_TAG_FILES[@]}"; do
    [ -f "$f" ] || { echo "missing $f (run from the repo root)" >&2; exit 1; }
    set_gateway_tag "$f" "$tag"
done
bash "$(dirname "$0")/check-gateway-version.sh"
