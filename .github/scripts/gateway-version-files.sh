#!/usr/bin/env bash
# gateway-version-files.sh — where the AI Gateway image tag is written, for
# stamp-gateway-version.sh and check-gateway-version.sh. Sourced, not run.
#
# deployments/gateway-version holds the tag; each function below prints the
# tags one file holds (gateway_tags <file>), or writes a tag into it
# (set_gateway_tag <file> <tag>). The console's default carries a leading v.

# shellcheck disable=SC2034 # used by the scripts that source this file
GATEWAY_VERSION_FILE="deployments/gateway-version"
GATEWAY_TAG_FILES=(
    deployments/helm/gateway/values.yaml
    deployments/helm/gateway/Chart.yaml
    deployments/compose/docker-compose.yml
    deployments/compose/.env.example
    deployments/compose/gateway-standalone/docker-compose.yml
    deployments/compose/gateway-standalone/.env.example
    console/workspaces/ui-modules/ai-gateway/pages/gateways/src/subComponents/SelfHostedSetupSteps.tsx
    console/apps/web-ui/.env.development
)

# gateway_tags <file>: the tags the file holds, one per line.
gateway_tags() {
    case "$1" in
    */helm/gateway/values.yaml)
        sed -nE '/repository: ghcr.io\/wso2\/api-platform\/gateway-(controller|runtime)$/{n;s/^ *tag: "?([^"]*)"?$/\1/p;}' "$1" ;;
    */Chart.yaml) sed -nE 's/^appVersion: "?([^"]*)"?$/\1/p' "$1" ;;
    */docker-compose.yml) sed -nE 's#.*api-platform/gateway-(controller|runtime):([^}]*)}.*#\2#p' "$1" ;;
    */.env.example) sed -nE 's#^\#?GATEWAY_(CONTROLLER|RUNTIME)_IMAGE=.*:(.*)$#\2#p' "$1" ;;
    *.tsx) sed -nE 's/^const DEFAULT_GATEWAY_VERSION = "v(.*)";$/\1/p' "$1" ;;
    */.env.development) sed -nE 's/^GATEWAY_VERSION=v(.*)$/\1/p' "$1" ;;
    *) echo "gateway_tags: unknown file $1" >&2; return 1 ;;
    esac
}

# set_gateway_tag <file> <tag>: writes the tag into the file.
set_gateway_tag() {
    local f="$1" tag="$2" tmp
    tmp="$(mktemp)"
    case "$f" in
    */helm/gateway/values.yaml)
        sed -E "/repository: ghcr.io\/wso2\/api-platform\/gateway-(controller|runtime)$/{n;s/^( *tag: ).*/\1\"$tag\"/;}" "$f" >"$tmp" ;;
    */Chart.yaml) sed -E "s/^appVersion: .*/appVersion: \"$tag\"/" "$f" >"$tmp" ;;
    */docker-compose.yml) sed -E "s#(api-platform/gateway-(controller|runtime)):[^}]*}#\1:$tag}#" "$f" >"$tmp" ;;
    */.env.example) sed -E "s#^(\#?GATEWAY_(CONTROLLER|RUNTIME)_IMAGE=[^:]*):.*#\1:$tag#" "$f" >"$tmp" ;;
    *.tsx) sed -E "s/^const DEFAULT_GATEWAY_VERSION = \".*\";$/const DEFAULT_GATEWAY_VERSION = \"v$tag\";/" "$f" >"$tmp" ;;
    */.env.development) sed -E "s/^GATEWAY_VERSION=.*/GATEWAY_VERSION=v$tag/" "$f" >"$tmp" ;;
    *) rm -f "$tmp"; echo "set_gateway_tag: unknown file $f" >&2; return 1 ;;
    esac
    cat "$tmp" >"$f"
    rm -f "$tmp"
}
