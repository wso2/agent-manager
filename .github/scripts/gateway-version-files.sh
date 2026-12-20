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

# gateway-version-files.sh — where the AI Gateway release version is written,
# for stamp-gateway-version.sh and check-gateway-version.sh. Sourced, not run.
#
# deployments/gateway-version holds the version of the AI gateway release that
# api-platform publishes: the ai-gateway chart (the product chart's dependency)
# and the ai-gateway-controller and ai-gateway-runtime images share it. Each
# function below prints the versions one file holds (gateway_tags <file>), or
# writes a version into it (set_gateway_tag <file> <version>).

# shellcheck disable=SC2034 # used by the scripts that source this file
GATEWAY_VERSION_FILE="deployments/gateway-version"
GATEWAY_TAG_FILES=(
    deployments/helm/acp/Chart.yaml
    deployments/compose/docker-compose.yml
    deployments/compose/.env.example
    deployments/compose/gateway-standalone/docker-compose.yml
    deployments/compose/gateway-standalone/.env.example
)

# gateway_tags <file>: the versions the file holds, one per line.
gateway_tags() {
    case "$1" in
    */helm/acp/Chart.yaml)
        sed -nE '/^  - name: ai-gateway$/,/^    condition:/s/^    version: "?([^"]*)"?$/\1/p' "$1" ;;
    */docker-compose.yml) sed -nE 's#.*api-platform/ai-gateway-(controller|runtime):([^}]*)}.*#\2#p' "$1" ;;
    */.env.example) sed -nE 's#^\#?GATEWAY_(CONTROLLER|RUNTIME)_IMAGE=.*:(.*)$#\2#p' "$1" ;;
    *) echo "gateway_tags: unknown file $1" >&2; return 1 ;;
    esac
}

# set_gateway_tag <file> <version>: writes the version into the file.
set_gateway_tag() {
    local f="$1" tag="$2" tmp
    tmp="$(mktemp)"
    case "$f" in
    */helm/acp/Chart.yaml)
        sed -E "/^  - name: ai-gateway\$/,/^    condition:/s/^    version: .*/    version: $tag/" "$f" >"$tmp" ;;
    */docker-compose.yml) sed -E "s#(api-platform/ai-gateway-(controller|runtime)):[^}]*}#\1:$tag}#" "$f" >"$tmp" ;;
    */.env.example) sed -E "s#^(\#?GATEWAY_(CONTROLLER|RUNTIME)_IMAGE=[^:]*):.*#\1:$tag#" "$f" >"$tmp" ;;
    *) rm -f "$tmp"; echo "set_gateway_tag: unknown file $f" >&2; return 1 ;;
    esac
    cat "$tmp" >"$f"
    rm -f "$tmp"
}
