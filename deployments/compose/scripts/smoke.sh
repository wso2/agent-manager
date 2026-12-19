#!/usr/bin/env bash
# smoke.sh — smoke-test a running Compose stack.
#
#   scripts/smoke.sh acp|acp-core|acp-off [--no-console]
#
# acp is the full stack (`make up`), acp-core the core binary without the AI
# Gateway (`make up-core`), and acp-off the full stack with every module off
# (ACP_MODULES=none), which must look like acp-core. The checks cover sign-in, the core API, which
# routes each distribution serves, the console the API serves and the
# modules GET /api/v2/config lists. --no-console skips the console files, for an
# image built with CONSOLE=none.
#
# Settings come from the environment, else from .env next to the compose
# files: ACP_API_PORT and ACP_INTERNAL_PORT. The admin password is
# ACP_ADMIN_PASSWORD if set, else the one acp-init generated, read from the
# acp container. Sign-in uses the admin account, so the stack must run
# with file sign-in (auth.mode: file). The token is never
# printed. Exits non-zero if any check fails.
set -uo pipefail

DIST=${1:-}
CONSOLE=yes
[ "${2:-}" = "--no-console" ] && CONSOLE=no
case "$DIST" in
  acp | acp-core | acp-off) ;;
  *) echo "usage: $0 acp|acp-core|acp-off [--no-console]" >&2; exit 2 ;;
esac
for tool in curl jq; do
  command -v "$tool" >/dev/null || { echo "$tool is required" >&2; exit 2; }
done

ENV_FILE="$(cd "$(dirname "$0")/.." && pwd)/.env"
setting() { # NAME DEFAULT: the environment, else .env, else DEFAULT
  local v="${!1:-}"
  if [ -z "$v" ] && [ -f "$ENV_FILE" ]; then
    v=$(grep -E "^[[:space:]]*(export[[:space:]]+)?$1=" "$ENV_FILE" | tail -1 | cut -d= -f2-)
    # As Compose reads it: a quoted value is taken inside its quotes; an unquoted one ends
    # at " #" and loses surrounding space.
    v=$(printf '%s' "$v" | sed 's/^[[:space:]]*//')
    case "$v" in
      \"*) v=${v#\"}; v=${v%%\"*} ;;
      \'*) v=${v#\'}; v=${v%%\'*} ;;
      *) v=${v%%[[:space:]]#*}; v=$(printf '%s' "$v" | sed 's/^[[:space:]]*//; s/[[:space:]]*$//') ;;
    esac
  fi
  printf '%s' "${v:-$2}"
}
API_PORT=$(setting ACP_API_PORT 9000)
API=http://localhost:$API_PORT
INT=https://localhost:$(setting ACP_INTERNAL_PORT 9243)
GW_VHOST=http://$(setting GATEWAY_HOST default-default.gateway.localhost):$(setting GATEWAY_PORT 19080)
# The acp container this distribution runs in, if it runs on this machine: make runs
# acp-core as its own project; CI runs either under the file's.
acp_container() {
  command -v docker >/dev/null || return 0
  local project api
  for project in $(setting COMPOSE_PROJECT_NAME "") acp-core acp; do
    [ "$DIST" != acp-core ] && [ "$project" = acp-core ] && continue
    api=$(docker ps -q --filter "label=com.docker.compose.project=$project" \
      --filter "label=com.docker.compose.service=acp" | head -1)
    [ -n "$api" ] && { echo "$api"; return 0; }
  done
}
API_C=$(acp_container)
PASSWORD=${ACP_ADMIN_PASSWORD:-}
if [ -z "$PASSWORD" ] && [ -n "$API_C" ]; then
  # acp prints it, which works on an image with no shell or cat; the dev
  # container (air) has no acp on its PATH, so fall back to the file.
  PASSWORD=$(docker exec "$API_C" acp secret show admin-password 2>/dev/null ||
    docker exec "$API_C" cat /var/lib/agent-manager/secrets/admin-password 2>/dev/null)
fi
[ -n "$PASSWORD" ] || { echo "ACP_ADMIN_PASSWORD is not set and the generated one could not be read" >&2; exit 2; }

pass=0 fail=0 skipped=0
check() { # NAME WANT GOT
  if [ "$2" = "$3" ]; then echo "PASS $1 ($3)"; pass=$((pass + 1))
  else echo "FAIL $1: want $2, got $3"; fail=$((fail + 1)); fi
}
skip() { echo "SKIP $1"; skipped=$((skipped + 1)); }
BODY=$(mktemp)
trap 'rm -f "$BODY"' EXIT
code() { curl -s -o "$BODY" -w '%{http_code}' "$@"; }
# The value for acp, or for acp-core (and acp-off).
pick() { if [ "$DIST" = acp ]; then echo "$1"; else echo "$2"; fi; }
# The modules this stack turns on, sorted. acp-core links none, whatever the settings name.
# Otherwise the ACP_MODULES setting, else the one the running acp started with (which
# COMPOSE_PROFILES on make up's command line leaves only there), read as the server reads it:
# "none" in any case is no modules, and separators alone are no list, so the server starts
# its default, the AI Gateway. With neither, as docker-compose.yml has it: the AI Gateway and
# the optional modules COMPOSE_PROFILES names.
names() { printf '%s' "$1" | tr ',' '\n' | sed 's/[[:space:]]//g; /^$/d' | sort -u | paste -sd, -; }
MODULES=""
if [ "$DIST" != acp-core ]; then
  RAW=$(setting ACP_MODULES "")
  # Only from the container that serves the API under test: another project may run beside it.
  if [ -z "$RAW" ] && [ -n "$API_C" ] && docker port "$API_C" | grep -q ":$API_PORT\$"; then
    RAW=$(docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$API_C" |
      sed -n 's/^ACP_MODULES=//p')
  fi
  if [ -z "$RAW" ]; then
    MODULES=$(pick "ai-gateway,$(setting COMPOSE_PROFILES "")" "")
  elif [ "$(printf '%s' "$RAW" | sed 's/^[[:space:]]*//; s/[[:space:]]*$//' |
    tr '[:upper:]' '[:lower:]')" != none ]; then
    MODULES=$(names "$RAW")
    [ -z "$MODULES" ] && MODULES=ai-gateway
  fi
fi
MODULES=$(names "$MODULES")
module_on() { case ",$MODULES," in *",$1,"*) return 0 ;; *) return 1 ;; esac; }
has() { if grep -q "$1" "$BODY"; then echo yes; else echo no; fi; }

# --- Sign-in ---------------------------------------------------------------------
check health 200 "$(code "$API/healthz")"
[ "$fail" -eq 0 ] || { echo "== $DIST: the API at $API is not up; stopping" >&2; exit 1; }
check jwks 200 "$(code "$API/auth/external/jwks.json")"
TOKEN=$(jq -n --arg p "$PASSWORD" '{username: "admin", password: $p}' \
  | curl -s -X POST "$API/auth/login" -H 'Content-Type: application/json' -d @- \
  | jq -r '.access_token // empty')
if [ -n "$TOKEN" ]; then check login ok ok; else check login ok "no token (is AUTH_MODE file?)"; fi
A=(-H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json')

# --- Core API ------------------------------------------------------------------------
check organizations 200 "$(code "${A[@]}" "$API/api/v2/organizations")"
# The organization list is the token's organization, there before anything is written to it.
ORG=$(jq -r '.organizations[0].name // empty' "$BODY" 2>/dev/null)
if [ -n "$ORG" ]; then check orgs-listed ok ok; else check orgs-listed ok "none"; fi
ORG=${ORG:-default}
check organization-current 200 "$(code "${A[@]}" "$API/api/v2/organizations/current")"
# The AI Gateway module's operations are under /api/v2 like the core's; they
# take the org from the token.
GWR=$API/api/v2
P=smoke-$RANDOM
AG=ext-$RANDOM
# Projects are documents at /api/v2/projects; the org comes from the token.
PRS=$API/api/v2/projects
# Agents are documents at /api/v2/agents; the project is the metadata project-id annotation, or ?project= on an agent's own path.
AGS=$API/api/v2/agents
EXT='"provisioning":{"type":"external"},"agentType":{"type":"external-agent-api","subType":"custom-api"}'
agent_doc() { echo "{\"apiVersion\":\"acp.choreolabs.com/v1\",\"kind\":\"Agent\",\"metadata\":{\"name\":\"$1\",\"annotations\":{\"acp.choreolabs.com/project-id\":\"$P\"}},\"spec\":{\"displayName\":\"$2\",$EXT${3:-}}}"; }
check project-create 202 "$(code "${A[@]}" -X POST "$PRS" -d "{\"apiVersion\":\"acp.choreolabs.com/v1\",\"kind\":\"Project\",\"metadata\":{\"name\":\"$P\"},\"spec\":{\"displayName\":\"Smoke $P\"}}")"
check project-get 200 "$(code "${A[@]}" "$PRS/$P")"
check agent-create 202 "$(code "${A[@]}" -X POST "$AGS" -d "$(agent_doc "$AG" "Ext $AG")")"
check agent-get 200 "$(code "${A[@]}" "$AGS/$AG?project=$P")"
check agent-list 200 "$(code "${A[@]}" "$AGS?project=$P")"
check agent-update 200 "$(code "${A[@]}" -X PUT "$AGS/$AG?project=$P" -d "$(agent_doc "$AG" "Renamed" ',"description":"smoke"')")"
check environments 200 "$(code "${A[@]}" "$API/api/v2/environments")"
# Smoke signs in from a file, which has no identity provider: users, groups
# and roles answer 409 IDENTITY_PROVIDER_REQUIRED.
check identity-roles 409 "$(code "${A[@]}" "$API/api/v2/identities/roles")"
check events-types 200 "$(code "${A[@]}" "$API/api/v2/events/event-types")"
# LLM providers and MCP servers are the core's; only a provider's gateway config is the AI Gateway's.
LP=smoke-$RANDOM
check llm-providers 200 "$(code "${A[@]}" "$API/api/v2/llm-providers")"
check llm-provider-create 201 "$(code "${A[@]}" -X POST "$API/api/v2/llm-providers" -d "{\"apiVersion\":\"acp.choreolabs.com/v1\",\"kind\":\"LlmProvider\",\"metadata\":{\"name\":\"$LP\"},\"spec\":{\"displayName\":\"Smoke $LP\",\"template\":\"openai\",\"upstream\":{}}}")"
check llm-provider-gateway-config "$(pick 200 501)" "$(code "${A[@]}" "$API/api/v2/llm-providers/$LP/gateway-config")"
check llm-provider-delete 204 "$(code "${A[@]}" -X DELETE "$API/api/v2/llm-providers/$LP")"
check mcp-servers 200 "$(code "${A[@]}" "$API/api/v2/mcp-servers")"

# --- Gateway operations: served by acp; 501 module_disabled in acp-core and acp-off ---------
check gateways "$(pick 200 501)" "$(code "${A[@]}" "$GWR/gateways")"
if [ "$DIST" != acp ]; then check gateways-module-disabled yes "$(has '"code":"module_disabled"')"; fi
check gateways-module-off-needs-token 401 "$(code "$GWR/gateways")"
check mcp-proxies "$(pick 200 501)" "$(code "${A[@]}" "$GWR/mcp-proxies")"
check mcp-proxy-issuers "$(pick 404 501)" "$(code "${A[@]}" "$GWR/mcp-proxies/smoke-none/issuers")"
check agent-deployments "$(pick 200 501)" "$(code "${A[@]}" "$GWR/agents/$AG/deployments?project=$P")"
check agent-config "$(pick 200 501)" "$(code "${A[@]}" "$GWR/agents/$AG/configurations?project=$P")"
check catalog "$(pick 200 501)" "$(code "${A[@]}" "$GWR/catalog")"
check budgets "$(pick 200 501)" "$(code "${A[@]}" "$GWR/budgets")"
check costs "$(pick 200 501)" "$(code "${A[@]}" "$GWR/costs")"
# The bundled gateway's controller connects over the internal WebSocket.
if [ "$DIST" = acp ]; then
  connected=no
  for _ in $(seq 30); do
    code "${A[@]}" "$GWR/gateways" >/dev/null
    connected=$(has '"state":"ACTIVE"')
    [ "$connected" = yes ] && break
    sleep 2
  done
  check gateway-connected yes "$connected"
  # The bundled gateway acp registers at startup, at the host agents reach
  # it on.
  check default-gateway-vhost "$GW_VHOST" "$(jq -r '[.list[]? | select(.metadata.name == "default") | .spec.endpoint] | first // "none"' "$BODY" 2>/dev/null)"
fi
check mcp-endpoint 401 "$(code -X POST "$API/mcp" -d '{}')"
check ws-internal "$(pick 401 404)" "$(code -k "$INT/api/internal/v1/ws/gateways/connect")"
# Where a gateway pushes the artifacts it created itself; it needs the gateway's api-key.
check gateway-import "$(pick 401 404)" "$(code -k -X POST "$INT/api/internal/v1/artifacts/import-gateway-artifacts")"
# Where a gateway fetches an organization's own LLM provider template; it needs the gateway's api-key.
check gateway-llm-template "$(pick 401 404)" "$(code -k "$INT/api/internal/v1/llm-provider-templates/smoke")"
# Trace content is served by observability-controller, outside acp: acp
# has no trace routes, whether or not the observability module is on.
OBS=$API/api/v2/observability/traces
WINDOW="startTime=2026-01-01T00:00:00Z&endTime=2026-01-02T00:00:00Z"
check traces-not-in-acp 404 "$(code "${A[@]}" "$OBS?project=$P&agent=$AG&$WINDOW")"
check traces-export-not-in-acp 404 "$(code "${A[@]}" "$OBS/export?project=$P&agent=$AG&$WINDOW")"
check trace-spans-not-in-acp 404 "$(code "${A[@]}" "$OBS/t/spans?$WINDOW")"
check trace-span-not-in-acp 404 "$(code "${A[@]}" "$OBS/t/spans/s")"
# The observability module's setup page: served while it is on, 501 while it is off.
check observability-setup "$(module_on observability && echo 200 || echo 501)" \
  "$(code "${A[@]}" "$API/api/v2/observability/setup")"
check workload-heartbeat-bad 401 "$(code -k -X POST "$INT/api/internal/v1/workloads/heartbeat" -d '{"credential":"x.y","protocol":"p/v1"}')"

check agent-delete 204 "$(code "${A[@]}" -X DELETE "$AGS/$AG?project=$P")"
check agent-gone 404 "$(code "${A[@]}" "$AGS/$AG?project=$P")"
check project-delete 204 "$(code "${A[@]}" -X DELETE "$PRS/$P")"

# --- Console, served by the API ---------------------------------------------------------
if [ "$CONSOLE" = yes ]; then
  check console-index 200 "$(code "$API/")"
  check console-index-html yes "$(has '<div id="root">')"
  ASSET=$(grep -o '/assets/[^"]*\.js' "$BODY" | head -1)
  check console-deep-link 200 "$(code "$API/org/default/projects/x/agents")"
  check console-deep-link-is-index yes "$(has '<div id="root">')"
  check console-hashed-asset "200 public, max-age=31536000, immutable" \
    "$(curl -s -o /dev/null -w '%{http_code} %header{cache-control}' "$API$ASSET")"
  check console-missing-asset 404 "$(code "$API/assets/nosuch.js")"
  check console-api-typo-404 404 "$(code "$API/api/nosuch")"
  check console-config 200 "$(code "$API/config.js")"
  check config-authmode yes "$(has "authMode: 'file'")"
  check config-apibase yes "$(has "apiBaseUrl: '$API'")"
  # The console's gateway setup instructions.
  check config-gateway-control-plane yes "$(has "gatewayControlPlaneUrl: '$INT'")"
  # A compiled-in module's scopes stay registered while it is off; acp-core has no gateway.
  check config-scopes-gateway "$([ "$DIST" = acp-core ] && echo no || echo yes)" "$(has 'acp:ai_gateway:gateway:read')"
  check config-scopes-core yes "$(has 'acp:agent:create')"
else
  skip "console files (--no-console)"
fi

# --- Modules that are on ------------------------------------------------------------------
check config-modules "$MODULES" "$(curl -s "$API/api/v2/config" | jq -r '.modules | sort | join(",")')"

echo "== $DIST: $pass passed, $fail failed, $skipped skipped"
[ "$fail" -eq 0 ]
