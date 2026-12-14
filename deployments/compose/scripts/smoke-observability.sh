#!/usr/bin/env bash
# smoke-observability.sh — smoke-test the observability data plane (a stack
# started with COMPOSE_PROFILES=observability, with the bundled ClickHouse or
# your own): an agent sends spans straight to the OTel collector
# with its agent key, and they are read back from observability-query with the
# token of a signed-in user.
#
#   scripts/smoke-observability.sh [--key-checks]
#
# Signs in as admin, creates a project and an external agent and issues the
# agent's key, as smoke.sh does. Then it checks that:
#   - the collector's and observability-query's ports are published on
#     127.0.0.1 only and the bundled ClickHouse's on no address; the
#     collector shares no network with amp-api, and observability-query
#     shares one only with amp-api, and none with ThunderID, whose keys it
#     reaches through this machine;
#   - amp-api and amp-init mount no data-plane folder and hold no store
#     setting; observability-query never mounts amp-api's data, runs as 1000
#     with a read-only root filesystem, and its credential is 0600, owned by
#     1000, and kept when its step runs again;
#   - observability-query alone writes the keys folder, which the collector
#     mounts read-only: the folder 0755 and the keys file 0644, both owned
#     by 1000, and the file holds the keys amp-api serves; beside it the
#     gateway keys file, 0644 and owned by 1000, holds every gateway key
#     amp-api lists for the admin's organization, or with none a key that
#     checks nothing;
#   - with the bundled gateway, amp-api writes its key 0640 in a 0750
#     folder, both owned by 1000, and gateway-runtime can read it;
#   - observability-query skips the check of amp-api's self-signed
#     certificate only because its setting says so, logged that warning
#     once, and connected without a restart;
#   - the schema step applied the schema reading only its own folder;
#   - the module shows agents the collector's address and the console
#     observability-query's, and amp-api serves no trace route;
#   - a raw OTLP/HTTP span sent with the key is stored under the key's
#     organization, project and agent, whatever the span itself claims, and
#     is read back with a user token; a user of another organization reads
#     none of it, and no token, an agent key, a workload token or a bad user
#     token reads nothing;
#   - with the bundled gateway, a call it refuses for want of an API key,
#     carrying that span in traceparent, adds one gateway span under it;
#   - `amp module health observability` shows observability-query connected,
#     and no other workload, the store answering and a newest span no older
#     than this run, and names the collector and the keys' last fetch from
#     its report;
#   - the collector refuses (401) no key, a user token, a tampered key,
#     keys from other issuers or signed by another key, an expired key and a
#     key with an unknown kid, and drops a span whose key names no agent;
#   - with amp-api stopped, the user token still reads; with
#     observability-query stopped, the module is degraded;
#   - with the module off (amp-api recreated without it in AMP_MODULES), the
#     collector refuses the agent key, the gateway keys file holds only a key
#     that checks nothing and reads answer 503, and all work again once it is
#     back on;
#   - no store password, credential, agent key or user token is in any
#     container's logs.
# --key-checks also checks the keys (about 3 minutes; it stops and recreates
# amp-api, and restores its signing keys at the end): an unknown kid makes no
# one fetch amp-api's keys sooner; while amp-api is down spans are accepted, and
# observability-query and the collector restart from the keys file and serve;
# observability-query reconnects once amp-api is back; and a signing key
# rotation in the documented order reaches the keys file.
# Last, it deletes the agent and checks in ClickHouse itself that
# observability-query deleted the agent's spans once their delete was queued.
# Those store checks run clickhouse-client as ClickHouse's default user inside
# STORE_CONTAINER (your own ClickHouse's container), else inside the bundled
# ClickHouse; with neither, they are skipped. They never use a store password.
#
# Settings come from the environment, else from .env next to the compose
# files: AMP_API_PORT, AMP_OTLP_PORT, AMP_QUERY_PORT, GATEWAY_HOST,
# GATEWAY_PORT and COMPOSE_PROJECT_NAME.
# It recreates amp-api with the compose files and the module list it was
# started with.
# The admin password is AMP_ADMIN_PASSWORD if set, else the one amp-init
# generated. Tokens, keys and the secrets the log check looks for stay in 0600
# files in a temporary folder removed on exit, are sent with curl -H @file or
# grep -f, and are never printed. Exits non-zero if any check fails.
set -uo pipefail

KEY_CHECKS=no
case "${1:-}" in
  "") ;;
  --key-checks) KEY_CHECKS=yes ;;
  *) echo "usage: $0 [--key-checks]" >&2; exit 2 ;;
esac
for tool in curl jq openssl docker; do
  command -v "$tool" >/dev/null || { echo "$tool is required" >&2; exit 2; }
done

ENV_FILE="$(cd "$(dirname "$0")/.." && pwd)/.env"
setting() { # NAME DEFAULT: the environment, else .env, else DEFAULT
  local v="${!1:-}"
  if [ -z "$v" ] && [ -f "$ENV_FILE" ]; then
    v=$(grep -E "^$1=" "$ENV_FILE" | tail -1 | cut -d= -f2-)
  fi
  printf '%s' "${v:-$2}"
}
API=http://localhost:$(setting AMP_API_PORT 9000)
OTLP_PORT=$(setting AMP_OTLP_PORT 4318)
OTLP=http://localhost:$OTLP_PORT
QUERY_PORT=$(setting AMP_QUERY_PORT 9098)
QUERY=http://localhost:$QUERY_PORT
GW=http://$(setting GATEWAY_HOST default-default.gateway.localhost):$(setting GATEWAY_PORT 19080)
PROJECT=$(setting COMPOSE_PROJECT_NAME amp)
container() { # SERVICE [-a]: its running container, or with -a its newest
  docker ps -q ${2:+"$2"} --filter "label=com.docker.compose.project=$PROJECT" \
    --filter "label=com.docker.compose.service=$1" | head -1
}
API_C=$(container amp-api)
INIT_C=$(container amp-init -a)
THUNDER_C=$(container thunder)
COLLECTOR_C=$(container otel-collector)
QUERY_C=$(container observability-query)
MIGRATE_C=$(container observability-migrate -a)
OBS_INIT_C=$(container observability-init -a)
CREDENTIAL_C=$(container observability-credential -a)
BUNDLED_C=$(container clickhouse)
STORE_C=${STORE_CONTAINER:-$BUNDLED_C}
if [ -z "$API_C" ] || [ -z "$COLLECTOR_C" ] || [ -z "$QUERY_C" ] ||
  [ -z "$MIGRATE_C" ] || [ -z "$OBS_INIT_C" ] || [ -z "$CREDENTIAL_C" ]; then
  echo "The observability data plane of Compose project $PROJECT is not running (COMPOSE_PROFILES=observability make up)" >&2
  exit 2
fi
OBS_IMAGE=$(docker inspect -f '{{.Config.Image}}' "$QUERY_C")
# Reads files from CONTAINER's volumes as root, in a throwaway container of
# the data plane's image: CONTAINER COMMAND...
in_volumes_of() { local c=$1; shift; docker run --rm --volumes-from "$c" --user 0:0 --network none --entrypoint "$1" "$OBS_IMAGE" "${@:2}"; }
# The schema step's settings, which observability-init writes.
MIGRATE_SETTINGS=$(in_volumes_of "$MIGRATE_C" cat /amp/migrate/settings.yaml)
# The span table, in the database the store's settings name (clickhouse.database).
SPAN_TABLE="$(sed -n "s/^clickhouse.database: *[\"']*\([A-Za-z0-9_]*\).*/\1/p" <<<"$MIGRATE_SETTINGS").otel_traces"
# The compose command that started amp-api: its project, folder and files.
label() { docker inspect -f "{{index .Config.Labels \"com.docker.compose.project.$1\"}}" "$API_C"; }
COMPOSE=(docker compose -p "$PROJECT" --project-directory "$(label working_dir)")
IFS=, read -ra files <<<"$(label config_files)"
for f in "${files[@]}"; do COMPOSE+=(-f "$f"); done
# The module list amp-api runs with, so amp-api is recreated with it however
# the stack started.
MODULES=$(docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$API_C" | sed -n 's/^AMP_MODULES=//p')
export AMP_MODULES=$MODULES
# The images the stack runs, so the services it runs or recreates use them
# whatever the environment says.
AMP_API_IMAGE=$(docker inspect -f '{{.Config.Image}}' "$INIT_C")
AMP_OBSERVABILITY_IMAGE=$OBS_IMAGE
export AMP_API_IMAGE AMP_OBSERVABILITY_IMAGE

umask 077
DIR=$(mktemp -d)
BODY=$DIR/body
JWT_DIR=/var/lib/agent-manager/secrets/jwt
SIGNING_KEY=$JWT_DIR/private.pem
P=obs-smoke-$RANDOM
AG=obs-agent-$RANDOM
LP=obs-smoke-llm-$RANDOM
CREATED=no DELETED=no LP_CREATED=no ROTATING=no STOPPED=no QUERY_STOPPED=no MODULE_OFF=no
pass=0 fail=0 skipped=0

check() { # NAME WANT GOT
  if [ "$2" = "$3" ]; then echo "PASS $1 ($3)"; pass=$((pass + 1))
  else echo "FAIL $1: want $2, got $3"; fail=$((fail + 1)); fi
}
skip() { echo "SKIP $1 ($2)"; skipped=$((skipped + 1)); } # NAME WHY
yes_no() { if "$@"; then echo yes; else echo no; fi; }
b64url() { openssl base64 -A | tr '+/' '-_' | tr -d '='; }
unb64url() {
  local s
  s=$(tr '_-' '/+')
  case $((${#s} % 4)) in 2) s="$s==" ;; 3) s="$s=" ;; esac
  printf '%s' "$s" | openssl base64 -d -A
}
iso() { date -u -d "@$1" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -r "$1" +%Y-%m-%dT%H:%M:%SZ; }
healthy() { # CONTAINER: waits up to 2 minutes for it to be healthy
  local _
  for _ in $(seq 60); do
    [ "$(docker inspect -f '{{.State.Health.Status}}' "$1" 2>/dev/null)" = healthy ] && return 0
    sleep 2
  done
  return 1
}
jwks_fetches() { docker logs "$API_C" 2>&1 | grep -c 'GetJWKS request received'; }
# The kids, sorted, in the keys file observability-query keeps, and in the key
# set amp-api serves.
file_kids() { docker exec "$QUERY_C" cat /amp/keys/jwks.json 2>/dev/null | jq -r '[.keys[].kid] | sort | join(",")'; }
api_kids() { curl -s "$API/auth/external/jwks.json" | jq -r '[.keys[].kid] | sort | join(",")'; }
keys_sum() { docker exec "$QUERY_C" sha256sum /amp/keys/jwks.json | cut -d' ' -f1; }
# The kids, sorted, in the gateway keys file, and of the gateway keys amp-api
# lists for the admin's organization, or the key that checks nothing when it
# lists none.
gateway_file_kids() { docker exec "$QUERY_C" cat /amp/keys/gateway-jwks.json 2>/dev/null | jq -r '[.keys[].kid] | sort | join(",")'; }
api_gateway_kids() {
  local gw kids
  kids=$(for gw in $(curl -s -H "@$DIR/user.h" "$API/api/v1/gateways" | jq -r '.list[]?.metadata.name'); do
    curl -s -H "@$DIR/user.h" "$API/api/v1/gateways/$gw/span-keys" | jq -r '.list[]?.id'
  done | sort | paste -sd, -)
  printf '%s' "${kids:-no-gateway-keys}"
}
# Restarts observability-query, which downloads amp-api's keys as it starts.
restart_query() { docker restart "$QUERY_C" >/dev/null && healthy "$QUERY_C"; }
# Waits up to 60 seconds for the keys file to hold the keys amp-api serves,
# then for the collector to reload it.
keys_file_current() {
  local want _
  want=$(api_kids)
  [ -n "$want" ] || return 1
  for _ in $(seq 60); do
    [ "$(file_kids)" = "$want" ] && { sleep 3; return 0; }
    sleep 1
  done
  return 1
}
# Whether CONTAINER logged that it connected to the core since SINCE, waiting
# up to 90 seconds, past observability-query's retry backoff: CONTAINER SINCE.
reconnected() {
  local _
  for _ in $(seq 90); do
    docker logs --since "$2" "$1" 2>&1 | grep -q 'connected to the core' && { echo yes; return; }
    sleep 1
  done
  echo no
}
# What COMMAND prints, waiting up to 60 seconds for it to print WANT: WANT COMMAND...
becomes() {
  local want=$1 got= _
  shift
  for _ in $(seq 60); do
    got=$("$@")
    [ "$got" = "$want" ] && break
    sleep 1
  done
  printf '%s' "$got"
}
# Recreates amp-api with a module list, failing when it doesn't come back up: MODULES.
recreate_api() {
  local rc=0
  AMP_MODULES=$1 "${COMPOSE[@]}" up -d --no-deps --wait amp-api >/dev/null 2>&1 || { rc=$?; echo "WARN amp-api did not come back up" >&2; }
  API_C=$(container amp-api)
  return "$rc"
}
# Whether the collector accepts a span with the agent key again, waiting up to
# 30 seconds after a restart: TRACE.
accepts_again() {
  local _
  for _ in $(seq 30); do
    [ "$(send "$DIR/agent.h" "$1")" = 200 ] && { echo yes; return; }
    sleep 1
  done
  echo no
}

# Signs the admin in, for the API calls and for reading traces: their token
# in user.jwt, and as a header in user.h. Every token used is kept in tokens,
# for the log check.
signin() {
  if [ -n "${AMP_ADMIN_PASSWORD:-}" ]; then printf '%s' "$AMP_ADMIN_PASSWORD"
  else docker exec "$API_C" cat /var/lib/agent-manager/secrets/admin-password; fi |
    jq -Rn '{username: "admin", password: input}' |
    curl -s -X POST "$API/auth/login" -H 'Content-Type: application/json' -d @- |
    jq -r '.access_token // empty' > "$DIR/user.jwt"
  cat "$DIR/user.jwt" >> "$DIR/tokens"
  bearer "$DIR/user.jwt" "$DIR/user.h"
}
api() { curl -s -o "$BODY" -w '%{http_code}' -H "@$DIR/user.h" -H 'Content-Type: application/json' "$@"; }

# Issues an agent key for the smoke agent: OUT_JWT.
agent_key() {
  api -X POST "$API/api/v1/agents/$AG/token?project=$P" -d '{}' >/dev/null
  jq -r '.token // empty' "$BODY" > "$1"
  cat "$1" >> "$DIR/tokens"
  : > "$BODY"
  [ -s "$1" ]
}
# An API resource's ID: PATH.
uid() { api "$API$1" >/dev/null; jq -r '.metadata.uid // empty' "$BODY"; }
bearer() { printf 'Authorization: Bearer %s\n' "$(cat "$1")" > "$2"; } # JWT HEADER_FILE
header_of() { cut -d. -f1 "$1" | unb64url; }
claims_of() { cut -d. -f2 "$1" | unb64url; }
# Signs a token with a key in amp-api, which never leaves it: OUT HEADER CLAIMS.
mint() {
  local input sig
  input="$(printf '%s' "$2" | b64url).$(printf '%s' "$3" | b64url)"
  sig=$(printf '%s' "$input" | docker exec -i "$API_C" openssl dgst -sha256 -sign "$SIGNING_KEY" | b64url)
  printf 'Authorization: Bearer %s.%s\n' "$input" "$sig" > "$1"
}
# Signs a token with a key Agent Manager doesn't have: OUT HEADER CLAIMS.
forge() {
  local input
  input="$(printf '%s' "$2" | b64url).$(printf '%s' "$3" | b64url)"
  printf 'Authorization: Bearer %s.%s\n' "$input" \
    "$(printf '%s' "$input" | openssl dgst -sha256 -sign "$DIR/other.pem" | b64url)" > "$1"
}

# A span as an agent's own OpenTelemetry SDK sends it, claiming another
# organization on its resource and on itself: TRACE SPAN [CLAIMED_AGENT_UID].
span_json() {
  local now
  now=$(date +%s)
  jq -n --arg trace "$1" --arg span "$2" --arg agent "${3:-}" \
    --arg start "$(((now - 1) * 1000000000))" --arg end "$((now * 1000000000))" '
    def attr($k; $v): {key: $k, value: {stringValue: $v}};
    {resourceSpans: [{
      resource: {attributes: ([
        attr("service.name"; "smoke-observability"),
        attr("agent-manager/org-id"; "spoofed-org"),
        attr("agent-manager/agent-version"; "smoke-1.2.3")
      ] + (if $agent == "" then [] else [attr("agent-manager/agent-uid"; $agent)] end))},
      scopeSpans: [{scope: {name: "smoke"}, spans: [{
        traceId: $trace, spanId: $span, name: "invoke_agent smoke", kind: 2,
        startTimeUnixNano: $start, endTimeUnixNano: $end,
        attributes: [attr("agent-manager/org-id"; "spoofed-org"), attr("gen_ai.operation.name"; "invoke_agent")],
        status: {code: 1}
      }]}]
    }]}'
}
# Sends a span to the collector: HEADER_FILE|- TRACE [SPAN [CLAIMED_AGENT_UID]].
send() {
  local auth=()
  [ "$1" != - ] && auth=(-H "@$1")
  span_json "$2" "${3:-$(openssl rand -hex 8)}" "${4:-}" > "$DIR/span.json"
  curl -s -o /dev/null -w '%{http_code}' ${auth[@]+"${auth[@]}"} -H 'Content-Type: application/json' \
    --data-binary "@$DIR/span.json" "$OTLP/v1/traces"
}
# Reads from observability-query: HEADER_FILE|- PATH.
read_query() {
  local auth=()
  [ "$1" != - ] && auth=(-H "@$1")
  curl -s -o "$BODY" -w '%{http_code}' ${auth[@]+"${auth[@]}"} "$QUERY$2"
}
# Whether the agent's trace list, read with HEADER_FILE (the user token by
# default), holds TRACE, waiting up to WAIT seconds: TRACE [WAIT [HEADER_FILE]].
stored() {
  local _
  for _ in $(seq "${2:-30}"); do
    read_query "${3:-$DIR/user.h}" "$LIST&limit=1000" >/dev/null
    jq -e --arg t "$1" '.traces | any(.traceId == $t)' "$BODY" >/dev/null 2>&1 && { echo yes; return; }
    sleep 1
  done
  echo no
}
# Calls the smoke's LLM provider through the bundled gateway with no API key,
# under SPAN of TRACE, until its route is there: TRACE SPAN.
gateway_call() {
  local _ code=
  for _ in $(seq 60); do
    code=$(curl -s -o /dev/null -w '%{http_code}' -X POST -H "traceparent: 00-$1-$2-01" \
      -H 'Content-Type: application/json' -d '{"model":"smoke","messages":[]}' "$GW/$LP/chat/completions")
    [ "$code" = 404 ] || break
    sleep 1
  done
  printf '%s' "$code"
}
# The parents of the gateway spans in TRACE's span list, waiting up to 30 seconds for one: TRACE.
gateway_parents() {
  local _ got=
  for _ in $(seq 30); do
    read_query "$DIR/user.h" "/traces/$1/spans?$SCOPE&$WINDOW" >/dev/null
    got=$(jq -r '[.spans[]? | select(.source == "gateway") | .parentSpanId] | join(",")' "$BODY" 2>/dev/null)
    [ -n "$got" ] && break
    sleep 1
  done
  printf '%s' "$got"
}
# The store's count of an agent's spans: ORG AGENT. Read as ClickHouse's
# default user, which its image keeps to the container's own loopback.
store_spans() {
  docker exec "$STORE_C" clickhouse-client --param_org="$1" --param_agent="$2" \
    -q "SELECT count() FROM $SPAN_TABLE WHERE org_id = {org:String} AND agent_id = {agent:String}" 2>/dev/null
}
# Whether the store holds none of an agent's spans, waiting up to 90 seconds: ORG AGENT.
spans_gone() {
  local _
  for _ in $(seq 90); do
    [ "$(store_spans "$1" "$2")" = 0 ] && { echo yes; return; }
    sleep 1
  done
  echo no
}
# amp-api's amp CLI: the release image's, and in dev the binary air builds,
# run as the service's user.
AMP_CLI=(amp)
docker exec "$API_C" sh -c 'command -v amp' >/dev/null 2>&1 || AMP_CLI=(su-exec 1000:1000 ./tmp/agent-manager-service)
module_health() { docker exec "$API_C" "${AMP_CLI[@]}" module health observability 2>/dev/null; }
# The module's status, ok or degraded, waiting up to 60 seconds for WANT: WANT.
status_becomes() {
  local _ got=
  for _ in $(seq 30); do
    got=$(module_health | awk '$1 == "observability" { print $2; exit }')
    [ "$got" = "$1" ] && break
    sleep 2
  done
  printf '%s' "$got"
}

cleanup() {
  if [ "$QUERY_STOPPED" = yes ]; then docker start "$QUERY_C" >/dev/null; healthy "$QUERY_C"; fi
  if [ "$STOPPED" = yes ]; then docker start "$API_C" >/dev/null; healthy "$API_C"; fi
  if [ "$MODULE_OFF" = yes ]; then
    echo "== turning the observability module on again"
    recreate_api "$MODULES"
  fi
  if [ "$ROTATING" = yes ]; then
    echo "== restoring amp-api's signing keys"
    docker exec "$API_C" sh -c "mv -f $JWT_DIR/public-keys-config.json.smoke $JWT_DIR/public-keys-config.json &&
      rm -f $JWT_DIR/private-key-2.pem $JWT_DIR/public-key-2.pem"
    "${COMPOSE[@]}" up -d --no-deps --wait amp-api >/dev/null 2>&1 || echo "WARN amp-api did not come back up" >&2
    API_C=$(container amp-api)
    restart_query
    keys_file_current || echo "WARN observability-query did not fetch the restored keys" >&2
  fi
  if [ "$CREATED" = yes ]; then
    signin
    [ "$DELETED" = yes ] || api -X DELETE "$API/api/v1/agents/$AG?project=$P" >/dev/null
    if [ "$LP_CREATED" = yes ]; then api -X DELETE "$API/api/v1/llm-providers/$LP" >/dev/null; fi
    api -X DELETE "$API/api/v1/projects/$P" >/dev/null
  fi
  rm -rf "$DIR"
}
trap cleanup EXIT

# --- Network ---------------------------------------------------------------------
check otlp-port-published "127.0.0.1:$OTLP_PORT" "$(docker port "$COLLECTOR_C" 4318/tcp | tr '\n' ' ' | sed 's/ $//')"
check query-port-published "127.0.0.1:$QUERY_PORT" "$(docker port "$QUERY_C" 8080/tcp | tr '\n' ' ' | sed 's/ $//')"
if [ -n "$BUNDLED_C" ]; then
  check store-not-published "" "$(docker port "$BUNDLED_C")"
else
  skip store-not-published "no bundled ClickHouse"
fi
networks() { docker inspect -f '{{range $n, $_ := .NetworkSettings.Networks}}{{$n}} {{end}}' "$1" | tr ' ' '\n' | sed '/^$/d' | sort; }
check collector-shares-no-network-with-api "" "$(comm -12 <(networks "$COLLECTOR_C") <(networks "$API_C") | tr '\n' ' ')"
members() { # NETWORK...: the containers on them
  docker network inspect -f '{{range $id, $_ := .Containers}}{{$id}} {{end}}' "$@" | tr ' ' '\n' | sed '/^$/d' | cut -c1-12 | sort -u
}
SHARED_WITH_API=$(comm -12 <(networks "$QUERY_C") <(networks "$API_C"))
check query-shares-internal-network-only-with-api "$API_C " "$(members $SHARED_WITH_API | grep -vx "$QUERY_C" | tr '\n' ' ')"
for c in "$QUERY_C" "$COLLECTOR_C"; do
  name=$(docker inspect -f '{{index .Config.Labels "com.docker.compose.service"}}' "$c")
  check "$name-shares-no-network-with-thunder" "" "$(comm -12 <(networks "$c") <(networks "$THUNDER_C") | tr '\n' ' ')"
done
# observability-query reaches ThunderID's keys through this machine, as the docs set.
THUNDER_OUT=$(docker port "$THUNDER_C" | head -1 | sed 's/.*://')
check query-reaches-thunder-keys-through-host yes \
  "$(yes_no docker exec "$QUERY_C" wget -qO /dev/null -T 5 "http://host.docker.internal:$THUNDER_OUT/oauth2/jwks")"
# From inside the collector's network namespace, with a curl image.
CURL_IMAGE=curlimages/curl:8.23.0
API_IP=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}' "$API_C" | cut -d' ' -f1)
in_collector() { docker run --rm --network "container:$COLLECTOR_C" "$CURL_IMAGE" -s -m 3 "$@"; }
for target in amp-api:8080 "$API_IP:8080"; do
  check "collector-cannot-reach-api ($target)" 000 "$(in_collector -o /dev/null -w '%{http_code}' "http://$target/healthz")"
done

# --- What amp holds ----------------------------------------------------------------
# amp-api and amp-init mount no data-plane folder, and hold no store setting
# or password.
volumes_of() { docker inspect -f '{{range .Mounts}}{{if .Name}}{{.Name}} {{end}}{{end}}' "$1" | tr ' ' '\n' | sed '/^$/d' | sed "s/^${PROJECT}_//" | sort; }
for c in "$API_C" "$INIT_C"; do
  name=$(docker inspect -f '{{index .Config.Labels "com.docker.compose.service"}}' "$c")
  check "$name-mounts-no-data-plane-folder" "" "$(volumes_of "$c" | grep -E '^observability-' | tr '\n' ' ')"
  check "$name-holds-no-store-setting" "" "$(docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$c" | grep -E '^MODULE_OBSERVABILITY_CLICKHOUSE_' | cut -d= -f1 | tr '\n' ' ')"
done
# observability-query never mounts amp-api's data or secrets, runs as 1000
# with a read-only root filesystem, and reads its credential, 0600 and owned
# by 1000.
check query-mounts-no-amp-data "" "$(volumes_of "$QUERY_C" | grep -E '^amp-(data|secrets|shared-secrets)$' | tr '\n' ' ')"
check query-user 1000:1000 "$(docker inspect -f '{{.Config.User}}' "$QUERY_C")"
check query-read-only true "$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}}' "$QUERY_C")"
check credential-file "600 1000:1000" "$(in_volumes_of "$QUERY_C" stat -c '%a %u:%g' /amp/credential/observability-query)"
check credential-step-done 0 "$(docker inspect -f '{{.State.ExitCode}}' "$CREDENTIAL_C")"
# Run again, the credential step keeps the credential.
credential_sum() { in_volumes_of "$QUERY_C" sha256sum /amp/credential/observability-query | cut -d' ' -f1; }
before=$(credential_sum)
"${COMPOSE[@]}" run --rm --no-deps observability-credential > "$DIR/credential.out" 2>&1
check credential-rerun-keeps-it yes "$(yes_no grep -q 'kept the credential already in' "$DIR/credential.out")"
check credential-unchanged "$before" "$(credential_sum)"
# observability-query skips the check of amp-api's self-signed certificate
# only because its setting says so, logged that warning once since it last
# started, and connected without a restart.
check query-skips-core-cert-check-by-setting true "$(in_volumes_of "$QUERY_C" cat /amp/query/settings.yaml | sed -n 's/^query.core-insecure-skip-verify: "*\([a-z]*\)"*$/\1/p')"
check query-warned-of-skipped-cert-check-once 1 "$(docker logs --since "$(docker inspect -f '{{.State.StartedAt}}' "$QUERY_C")" "$QUERY_C" 2>&1 | grep -c "not checking amp-api's certificate (MODULE_OBSERVABILITY_QUERY_CORE_INSECURE_SKIP_VERIFY)")"
check query-restarts 0 "$(docker inspect -f '{{.RestartCount}}' "$QUERY_C")"
check query-connected-to-core yes "$(yes_no grep -q 'connected to the core' <(docker logs "$QUERY_C" 2>&1))"
# observability-query alone writes the keys folder; the collector reads it.
keys_rw() { docker inspect -f '{{range .Mounts}}{{if eq .Destination "/amp/keys"}}{{.RW}}{{end}}{{end}}' "$1"; }
check query-writes-keys true "$(keys_rw "$QUERY_C")"
check collector-reads-keys false "$(keys_rw "$COLLECTOR_C")"
check keys-folder "755 1000:1000" "$(in_volumes_of "$QUERY_C" stat -c '%a %u:%g' /amp/keys)"
check keys-file "644 1000:1000" "$(in_volumes_of "$QUERY_C" stat -c '%a %u:%g' /amp/keys/jwks.json)"
check keys-file-holds-api-keys "$(api_kids)" "$(file_kids)"
# With the bundled gateway, amp-api writes its key for itself and its group
# alone, which gateway-runtime joins.
GATEWAY_C=$(container gateway-runtime)
if [ -n "$GATEWAY_C" ]; then
  check span-key-folder "750 1000:1000" "$(in_volumes_of "$API_C" stat -c '%a %u:%g' /amp/gateway-span-key)"
  check span-key-file "640 1000:1000" "$(in_volumes_of "$API_C" stat -c '%a %u:%g' /amp/gateway-span-key/span-key)"
  check gateway-runtime-reads-span-key yes "$(yes_no docker exec "$GATEWAY_C" sh -c 'test -r /amp/gateway-span-key/span-key')"
else
  skip span-key-folder "no gateway-runtime"
  skip span-key-file "no gateway-runtime"
  skip gateway-runtime-reads-span-key "no gateway-runtime"
fi

# --- The schema step ------------------------------------------------------------------
# It applied the schema, reading only its own folder: no core volume, a
# read-only root filesystem, and no password in its environment or settings.
check schema-step-applied 0 "$(docker inspect -f '{{.State.ExitCode}}' "$MIGRATE_C")"
check schema-step-mounts-only-its-folder "/amp/migrate:false" "$(docker inspect -f '{{range .Mounts}}{{.Destination}}:{{.RW}} {{end}}' "$MIGRATE_C" | sed 's/ $//')"
check schema-step-read-only true "$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}}' "$MIGRATE_C")"
check schema-step-env-holds-no-password "" "$(docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$MIGRATE_C" | grep -iE '^[^=]*(PASSWORD|SECRET|TOKEN)=' | cut -d= -f1 | tr '\n' ' ')"
check schema-step-settings-hold-no-password "" "$(grep -v '^#' <<<"$MIGRATE_SETTINGS" | cut -d: -f1 | grep -iE '(PASSWORD|SECRET|TOKEN)' | tr '\n' ' ')"
check schema-step-settings-name-store yes "$(yes_no grep -q '^clickhouse.url: ' <<<"$MIGRATE_SETTINGS")"

# Spans the collector dropped for lack of an org, project or agent, from its own metrics.
dropped() {
  in_collector http://127.0.0.1:8888/metrics |
    awk '/^otelcol_processor_filter_spans_filtered\{filter="filter\/no-identity"\}/ { n = $2 } END { printf "%d", n }'
}

# --- The agent ---------------------------------------------------------------------
signin
if [ -s "$DIR/user.jwt" ]; then check login ok ok; else check login ok "no token (is AUTH_MODE file?)"; exit 1; fi
# observability-query keeps the gateway keys amp-api lists beside the agent
# keys, downloading them every 30 seconds.
check gateway-keys-file "644 1000:1000" "$(in_volumes_of "$QUERY_C" stat -c '%a %u:%g' /amp/keys/gateway-jwks.json)"
GATEWAY_KIDS=$(api_gateway_kids)
check gateway-keys-file-holds-api-keys "$GATEWAY_KIDS" "$(becomes "$GATEWAY_KIDS" gateway_file_kids)"
check setup 200 "$(api "$API/api/v1/observability/setup")"
check setup-otlp-endpoint "$OTLP" "$(jq -r '.otlpEndpoint' "$BODY")"
check setup-query-url "$QUERY" "$(jq -r '.queryUrl' "$BODY")"
check project-create 202 "$(api -X POST "$API/api/v1/projects" \
  -d "{\"apiVersion\":\"ai-control-plane.choreolabs.com/v1\",\"kind\":\"Project\",\"metadata\":{\"name\":\"$P\"},\"spec\":{\"displayName\":\"Smoke $P\"}}")"
check agent-create 202 "$(api -X POST "$API/api/v1/agents" \
  -d "{\"apiVersion\":\"ai-control-plane.choreolabs.com/v1\",\"kind\":\"Agent\",\"metadata\":{\"name\":\"$AG\",\"annotations\":{\"ai-control-plane.choreolabs.com/project-id\":\"$P\"}},\"spec\":{\"displayName\":\"Smoke $AG\",\"provisioning\":{\"type\":\"external\"},\"agentType\":{\"type\":\"external-agent-api\",\"subType\":\"custom-api\"}}}")"
CREATED=yes
if agent_key "$DIR/agent.jwt"; then check agent-key ok ok; else check agent-key ok none; exit 1; fi
bearer "$DIR/agent.jwt" "$DIR/agent.h"
HEADER=$(header_of "$DIR/agent.jwt")
CLAIMS=$(claims_of "$DIR/agent.jwt")
claim() { jq -r --arg c "$1" '.[$c] // empty' <<<"$CLAIMS"; }
# The IDs the console and amctl name the agent by are those in its key.
PROJECT_ID=$(uid "/api/v1/projects/$P") AGENT_ID=$(uid "/api/v1/agents/$AG?project=$P")
check project-id "$(claim project_uid)" "$PROJECT_ID"
check agent-id "$(claim component_uid)" "$AGENT_ID"
T0=$(date +%s)
WINDOW="startTime=$(iso $((T0 - 600)))&endTime=$(iso $((T0 + 3600)))"
SCOPE="projectId=$PROJECT_ID&agentId=$AGENT_ID"
LIST="/traces?$SCOPE&$WINDOW"
check no-trace-routes-on-amp 404 "$(api "$API/api/v1/observability$LIST")"
check no-read-tokens-on-amp 404 "$(api -X POST "$API/api/v1/observability/read-token" -d '{}')"

# --- A span from the agent's own SDK, read with a user token ---------------------------
TRACE=$(openssl rand -hex 16)
SPAN=$(openssl rand -hex 8)
check span-accepted 200 "$(send "$DIR/agent.h" "$TRACE" "$SPAN")"
check span-stored-under-agent yes "$(stored "$TRACE")"
check span-read 200 "$(read_query "$DIR/user.h" "/traces/$TRACE/spans/$SPAN?$SCOPE")"
res() { jq -r --arg k "$1" '.resource[$k] // empty' "$BODY"; }
check span-org-from-key "$(claim org_id)" "$(res agent-manager/org-id)"
check span-project-from-key "$(claim project_uid)" "$(res agent-manager/project-uid)"
check span-agent-from-key "$(claim component_uid)" "$(res agent-manager/agent-uid)"
check span-environment-from-key "$(claim environment_uid)" "$(res agent-manager/environment-uid)"
check span-agent-version-kept smoke-1.2.3 "$(res agent-manager/agent-version)"
check span-spoofed-org-gone no "$(yes_no grep -q spoofed-org "$BODY")"
# observability-query reads only with a user token, for one agent.
check query-no-token 401 "$(read_query - "$LIST")"
check query-agent-key 401 "$(read_query "$DIR/agent.h" "$LIST")"
check query-no-agent 400 "$(read_query "$DIR/user.h" "/traces?$WINDOW")"

# --- A call through the bundled gateway ------------------------------------------------
# A provider that asks for an API key, so the gateway refuses the call itself;
# its upstream never resolves, so nothing leaves the stack.
if [ -n "$GATEWAY_C" ]; then
  LP_CREATED=yes
  check llm-provider-create 201 "$(api -X POST "$API/api/v1/llm-providers" -d "$(jq -n --arg n "$LP" '{
    apiVersion: "ai-control-plane.choreolabs.com/v1", kind: "LlmProvider", metadata: {name: $n},
    spec: {displayName: ("Smoke " + $n), template: "openai", upstream: {main: {url: "http://upstream.invalid/v1",
      auth: {type: "api-key", header: "Authorization", value: "Bearer smoke-placeholder"}}}}}')")"
  check llm-provider-on-gateway 200 "$(api -X PUT "$API/api/v1/llm-providers/$LP/gateway-config" -d "$(jq -n --arg n "$LP" '{
    context: ("/" + $n), security: {enabled: true, apiKey: {enabled: true, key: "API-Key", in: "header"}},
    accessControl: {mode: "allow_all", exceptions: []}, gateways: ["default"]}')")"
  check gateway-call-refused 401 "$(gateway_call "$TRACE" "$SPAN")"
  check gateway-span-under-agent-span "$SPAN" "$(gateway_parents "$TRACE")"
else
  for c in llm-provider-create llm-provider-on-gateway gateway-call-refused gateway-span-under-agent-span; do
    skip "$c" "no gateway-runtime"
  done
fi

# --- Two organizations ------------------------------------------------------------------
# What amp-api would sign for another organization: the same user and agent
# IDs under another organization's ID. An agent key for it sends a span there;
# neither organization's user reads the other's.
USER_HEADER=$(header_of "$DIR/user.jwt")
USER_CLAIMS=$(claims_of "$DIR/user.jwt")
check user-org-is-agents "$(claim org_id)" "$(jq -r .ouId <<<"$USER_CLAIMS")"
ORG_B=$(od -An -tx1 -N16 /dev/urandom | tr -d ' \n' | sed -E 's/^(.{8})(.{4}).(.{3}).(.{3})(.{12})$/\1-\2-4\3-8\4-\5/')
mint "$DIR/user-b.h" "$USER_HEADER" "$(jq -c --arg o "$ORG_B" '.ouId = $o' <<<"$USER_CLAIMS")"
mint "$DIR/agent-b.h" "$HEADER" "$(jq -c --arg o "$ORG_B" '.org_id = $o' <<<"$CLAIMS")"
TRACE_B=$(openssl rand -hex 16)
check other-org-span-accepted 200 "$(send "$DIR/agent-b.h" "$TRACE_B")"
check other-org-reads-its-span yes "$(stored "$TRACE_B" 30 "$DIR/user-b.h")"
check other-org-reads-none-of-ours no "$(stored "$TRACE" 1 "$DIR/user-b.h")"
check ours-reads-none-of-other-org no "$(stored "$TRACE_B" 1)"
check other-org-reads-not-our-span 404 "$(read_query "$DIR/user-b.h" "/traces/$TRACE/spans/$SPAN?$SCOPE")"
check naming-our-org-reads-none-either no "$(LIST="$LIST&organization=$(claim org_id)&orgId=$(claim org_id)" stored "$TRACE" 1 "$DIR/user-b.h")"

# --- Health ------------------------------------------------------------------------
# observability-query reports every 30 seconds; waits for a report with the
# span sent above.
check health-query-connected yes "$(yes_no grep -Eq '^observability +ok +observability-query \(required\) +[^- ]' <(module_health))"
check health-lists-only-query 1 "$(module_health | awk '$1 == "observability" && $2 != "reports:"' | wc -l | tr -d ' ')"
# Both are UTC YYYY-MM-DDTHH:MM:SSZ once the fraction is dropped, so they compare as strings.
for _ in $(seq 25); do
  HEALTH=$(module_health | sed -n '/^{/,/^}/p')
  jq -e --arg t "$(iso $((T0 - 1)))" '(.newestSpan | type) == "string" and (.newestSpan | sub("\\.[0-9]+"; "")) >= $t' <<<"$HEALTH" >/dev/null 2>&1 && break
  sleep 2
done
check health-store-reachable true "$(jq -r '.storeReachable' <<<"$HEALTH" 2>/dev/null)"
check health-newest-span-recent yes "$(jq -r --arg t "$(iso $((T0 - 1)))" \
  'if (.newestSpan | type) == "string" and (.newestSpan | sub("\\.[0-9]+"; "")) >= $t then "yes" else "no" end' <<<"$HEALTH" 2>/dev/null)"
# The collector sends no heartbeat; Health names it, and the keys' age, from
# the report.
check health-names-collector yes "$(jq -r 'if (."otel-collector" // "" | test("^newest span [0-9]+ (s|min|h) ago$")) then "yes" else "no" end' <<<"$HEALTH" 2>/dev/null)"
check health-keys-recent yes "$(jq -r 'if (.keys // "" | test("^loaded or fetched ([0-9]+ s|[0-9] min) ago$")) then "yes" else "no" end' <<<"$HEALTH" 2>/dev/null)"

# --- Refused keys -------------------------------------------------------------------
NOW=$(date +%s)
check no-key 401 "$(send - "$(openssl rand -hex 16)")"
check user-token-as-agent-key 401 "$(send "$DIR/user.h" "$(openssl rand -hex 16)")"
# The key's claims claiming another organization, with the key's signature.
SIG=$(cut -d. -f3 "$DIR/agent.jwt")
printf 'Authorization: Bearer %s.%s.%s\n' "$(cut -d. -f1 "$DIR/agent.jwt")" \
  "$(jq -c '.org_id = "spoofed-org"' <<<"$CLAIMS" | b64url)" "$SIG" > "$DIR/tampered.h"
check tampered-key 401 "$(send "$DIR/tampered.h" "$(openssl rand -hex 16)")"
mint "$DIR/issuer.h" "$HEADER" "$(jq -c '.iss = "another-issuer"' <<<"$CLAIMS")"
check other-issuer 401 "$(send "$DIR/issuer.h" "$(openssl rand -hex 16)")"
# A workload token's issuer, signed by the same key (workload tokens are).
mint "$DIR/workload.h" "$(jq -c '.typ = "amp-workload+jwt"' <<<"$HEADER")" \
  "$(jq -c '.iss = "agent-manager-service/workload" | .aud = ["amp-module:ai-gateway"]' <<<"$CLAIMS")"
check workload-issuer 401 "$(send "$DIR/workload.h" "$(openssl rand -hex 16)")"
mint "$DIR/expired.h" "$HEADER" "$(jq -c --argjson t "$NOW" '.iat = $t - 7200 | .nbf = $t - 7200 | .exp = $t - 60' <<<"$CLAIMS")"
check expired-key 401 "$(send "$DIR/expired.h" "$(openssl rand -hex 16)")"
openssl genrsa -out "$DIR/other.pem" 2048 2>/dev/null
forge "$DIR/other-key.h" "$HEADER" "$CLAIMS"
check signed-by-another-key 401 "$(send "$DIR/other-key.h" "$(openssl rand -hex 16)")"
# The collector tries each of its keys whatever the kid says, so a made-up kid
# is refused when none of them signed the token.
forge "$DIR/kid.h" "$(jq -c '.kid = "made-up-kid"' <<<"$HEADER")" "$CLAIMS"
check unknown-kid 401 "$(send "$DIR/kid.h" "$(openssl rand -hex 16)")"

# --- Refused user tokens --------------------------------------------------------------
# The user's own claims, signed with amp-api's key, read; each change to them
# is refused.
reads_with() { # HEADER CLAIMS
  mint "$DIR/changed.h" "$1" "$2"
  read_query "$DIR/changed.h" "$LIST"
}
check query-user-claims 200 "$(reads_with "$USER_HEADER" "$USER_CLAIMS")"
check query-other-issuer 401 "$(reads_with "$USER_HEADER" "$(jq -c '.iss = "another-issuer"' <<<"$USER_CLAIMS")")"
check query-other-audience 401 "$(reads_with "$USER_HEADER" "$(jq -c '.aud = "another-audience"' <<<"$USER_CLAIMS")")"
check query-expired 401 "$(reads_with "$USER_HEADER" "$(jq -c --argjson t "$NOW" '.iat = $t - 7200 | .nbf = $t - 7200 | .exp = $t - 60' <<<"$USER_CLAIMS")")"
check query-no-permission 403 "$(reads_with "$USER_HEADER" "$(jq -c '.scope = "amp:agent:read"' <<<"$USER_CLAIMS")")"
check query-workload-token 401 "$(reads_with "$(jq -c '.typ = "amp-workload+jwt"' <<<"$USER_HEADER")" \
  "$(jq -c '.iss = "agent-manager-service/workload" | .aud = ["amp-module:observability"]' <<<"$USER_CLAIMS")")"
check query-other-method 401 "$(reads_with "$(jq -c '.alg = "HS256"' <<<"$USER_HEADER")" "$USER_CLAIMS")"
forge "$DIR/changed.h" "$USER_HEADER" "$USER_CLAIMS"
check query-signed-by-another-key 401 "$(read_query "$DIR/changed.h" "$LIST")"
printf 'Authorization: Bearer %s.%s.\n' "$(jq -cj '.alg = "none"' <<<"$USER_HEADER" | b64url)" "$(printf '%s' "$USER_CLAIMS" | b64url)" > "$DIR/changed.h"
check query-unsigned 401 "$(read_query "$DIR/changed.h" "$LIST")"

# A key with no agent claims: accepted, then dropped, even though the span
# claims the smoke agent.
mint "$DIR/no-agent.h" "$HEADER" "$(jq -c 'del(.component_uid, .agent)' <<<"$CLAIMS")"
NO_AGENT=$(openssl rand -hex 16)
before=$(dropped)
check no-agent-key-accepted 200 "$(send "$DIR/no-agent.h" "$NO_AGENT" "" "$(claim component_uid)")"
LATER=$(openssl rand -hex 16)
check later-span-accepted 200 "$(send "$DIR/agent.h" "$LATER")"
check later-span-stored yes "$(stored "$LATER")"
check no-agent-span-dropped 1 "$(($(dropped) - before))"
check no-agent-span-not-stored-under-claimed-agent no "$(stored "$NO_AGENT" 1)"

# --- amp-api down: reads go on ------------------------------------------------------------
echo "== stopping amp-api"
docker stop "$API_C" >/dev/null && STOPPED=yes
check read-while-api-down yes "$(stored "$LATER" 5)"
docker start "$API_C" >/dev/null && STOPPED=no
healthy "$API_C"
signin

# --- observability-query down: the module is degraded ---------------------------------------
echo "== stopping observability-query"
docker stop "$QUERY_C" >/dev/null && QUERY_STOPPED=yes
check health-degraded-without-query degraded "$(status_becomes degraded)"
docker start "$QUERY_C" >/dev/null && QUERY_STOPPED=no
healthy "$QUERY_C"
check health-ok-with-query-back ok "$(status_becomes ok)"

# --- The module off: the data plane refuses ---------------------------------------------
# amp-api recreated without the module in its list: observability-query hears
# it from its refused heartbeats, so the collector refuses the agent key and
# reads answer 503. Back on, both work again.
echo "== turning the observability module off"
MODULE_OFF=yes
OFF_MODULES=$(tr -d '[:space:]' <<<"$MODULES" | tr ',' '\n' | grep -vx observability | paste -sd, -)
recreate_api "${OFF_MODULES:-none}"
signin
check off-setup-not-served 501 "$(api "$API/api/v1/observability/setup")"
check off-agent-key-refused 401 "$(becomes 401 send "$DIR/agent.h" "$(openssl rand -hex 16)")"
check off-gateway-keys-file-checks-nothing observability-off "$(becomes observability-off gateway_file_kids)"
check off-read-refused 503 "$(becomes 503 read_query "$DIR/user.h" "$LIST")"
echo "== turning the observability module on again"
recreate_api "$MODULES" && MODULE_OFF=no
signin
BACK=$(openssl rand -hex 16)
check on-again-agent-key-accepted 200 "$(becomes 200 send "$DIR/agent.h" "$BACK")"
check on-again-gateway-keys-file "$GATEWAY_KIDS" "$(becomes "$GATEWAY_KIDS" gateway_file_kids)"
check on-again-span-read yes "$(stored "$BACK")"
check on-again-health ok "$(status_becomes ok)"

if [ "$KEY_CHECKS" = yes ]; then
  # --- An unknown kid fetches nothing --------------------------------------------------
  # observability-query fetches the keys every 5 minutes, and no sooner.
  before=$(jwks_fetches)
  keys_before=$(keys_sum)
  refused=0 started=$SECONDS
  for i in $(seq 20); do
    forge "$DIR/kid.h" "$(jq -c --arg k "made-up-$i-$RANDOM" '.kid = $k' <<<"$HEADER")" "$CLAIMS"
    [ "$(send "$DIR/kid.h" "$(openssl rand -hex 16)")" = 401 ] && refused=$((refused + 1))
    forge "$DIR/kid.h" "$(jq -c --arg k "made-up-$i-$RANDOM" '.kid = $k' <<<"$USER_HEADER")" "$USER_CLAIMS"
    [ "$(read_query "$DIR/kid.h" "$LIST")" = 401 ] && refused=$((refused + 1))
  done
  sleep 3
  check unknown-kids-refused 40 "$refused"
  fetched=$(($(jwks_fetches) - before)) most=$(((SECONDS - started) / 300 + 1))
  check unknown-kids-fetch-no-more-keys yes "$(yes_no test "$fetched" -le "$most")"
  check unknown-kids-keep-keys-file "$keys_before" "$(keys_sum)"

  # --- amp-api down: the data plane carries on from the keys file -----------------------
  # Half a minute with amp-api stopped, then observability-query and the
  # collector restarted while it still is: both start from the keys file,
  # accept spans and serve reads. Then amp-api is back and observability-query
  # reconnects.
  echo "== stopping amp-api"
  docker stop "$API_C" >/dev/null && STOPPED=yes
  DOWN=()
  accepted=0
  for _ in 1 2 3; do
    t=$(openssl rand -hex 16)
    DOWN+=("$t")
    [ "$(send "$DIR/agent.h" "$t")" = 200 ] && accepted=$((accepted + 1))
    sleep 10
  done
  check spans-accepted-while-api-down 3 "$accepted"
  echo "== restarting observability-query and the collector with amp-api down"
  docker restart "$QUERY_C" "$COLLECTOR_C" >/dev/null
  check query-healthy-with-api-down ok "$(healthy "$QUERY_C" && echo ok)"
  t=$(openssl rand -hex 16)
  DOWN+=("$t")
  check collector-accepts-with-api-down yes "$(accepts_again "$t")"
  check read-after-restarts-with-api-down yes "$(stored "$LATER" 10)"
  check keys-file-kept-with-api-down "$keys_before" "$(keys_sum)"
  since=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  docker start "$API_C" >/dev/null && STOPPED=no
  healthy "$API_C"
  check query-reconnects yes "$(reconnected "$QUERY_C" "$since")"
  check keys-file-current-after-api-back ok "$(keys_file_current && echo ok)"
  signin
  stored_down=0
  for t in "${DOWN[@]}"; do [ "$(stored "$t")" = yes ] && stored_down=$((stored_down + 1)); done
  check spans-from-downtime-stored 4 "$stored_down"

  # --- Rotating the signing key, in the documented order ---------------------------------
  # 1. Add the new key to the public keys, restart amp-api, and wait for
  #    observability-query to write it to the keys file.
  echo "== rotating the signing key"
  docker exec "$API_C" sh -c "umask 077 && cp $JWT_DIR/public-keys-config.json $JWT_DIR/public-keys-config.json.smoke &&
    openssl genrsa -out $JWT_DIR/private-key-2.pem 2048 2>/dev/null &&
    openssl rsa -in $JWT_DIR/private-key-2.pem -pubout -out $JWT_DIR/public-key-2.pem 2>/dev/null" && ROTATING=yes
  docker exec "$API_C" cat "$JWT_DIR/public-keys-config.json" |
    jq '.keys += [{kid: "key-2", algorithm: "RS256", publicKeyPath: "public-key-2.pem", description: "smoke rotation"}]' |
    docker exec -i "$API_C" sh -c "cat > $JWT_DIR/public-keys-config.json.new && mv -f $JWT_DIR/public-keys-config.json.new $JWT_DIR/public-keys-config.json"
  docker restart "$API_C" >/dev/null
  healthy "$API_C"
  restart_query
  check rotate-jwks-has-new-key yes "$(yes_no grep -q '"key-2"' <(curl -s "$API/auth/external/jwks.json"))"
  check rotate-keys-file-has-new-key ok "$(keys_file_current && echo ok)"
  # 2. Sign new keys with it.
  cat > "$DIR/signing.yml" <<EOF
services:
  amp-api:
    environment:
      JWT_SIGNING_PRIVATE_KEY_PATH: $JWT_DIR/private-key-2.pem
      JWT_SIGNING_ACTIVE_KEY_ID: key-2
EOF
  "${COMPOSE[@]}" -f "$DIR/signing.yml" up -d --no-deps --wait amp-api >/dev/null 2>&1
  API_C=$(container amp-api)
  signin
  agent_key "$DIR/new.jwt"
  check rotate-new-key-signed-by-new-key key-2 "$(header_of "$DIR/new.jwt" | jq -r .kid)"
  bearer "$DIR/new.jwt" "$DIR/new.h"
  NEW=$(openssl rand -hex 16)
  check rotate-new-key-accepted 200 "$(send "$DIR/new.h" "$NEW")"
  check rotate-new-user-token-signed-by-new-key key-2 "$(header_of "$DIR/user.jwt" | jq -r .kid)"
  check rotate-new-key-span-read-with-new-user-token yes "$(stored "$NEW")"
  check rotate-old-key-still-accepted 200 "$(send "$DIR/agent.h" "$(openssl rand -hex 16)")"
  # 3. Remove the old key, restart amp-api and observability-query, and wait for
  #    the keys file to drop it.
  docker exec "$API_C" cat "$JWT_DIR/public-keys-config.json" | jq '.keys |= map(select(.kid != "key-1"))' |
    docker exec -i "$API_C" sh -c "cat > $JWT_DIR/public-keys-config.json.new && mv -f $JWT_DIR/public-keys-config.json.new $JWT_DIR/public-keys-config.json"
  docker restart "$API_C" >/dev/null
  healthy "$API_C"
  restart_query
  check rotate-keys-file-drops-old-key ok "$(keys_file_current && echo ok)"
  check rotate-old-key-refused 401 "$(send "$DIR/agent.h" "$(openssl rand -hex 16)")"
  check rotate-new-key-still-accepted 200 "$(send "$DIR/new.h" "$(openssl rand -hex 16)")"
  signin
fi

# --- Deleting the agent ------------------------------------------------------------
# agent.deleted queues the agent's span delete; observability-query leases it
# and deletes the spans with its cleaner login.
ORG_ID=$(claim org_id)
NO_STORE="no ClickHouse container to read: set STORE_CONTAINER to your own ClickHouse's"
if [ -n "$STORE_C" ]; then
  check agent-spans-in-store yes "$(yes_no test "$(store_spans "$ORG_ID" "$AGENT_ID")" -gt 0 2>/dev/null)"
else
  skip agent-spans-in-store "$NO_STORE"
fi
status=$(api -X DELETE "$API/api/v1/agents/$AG?project=$P")
check agent-delete 204 "$status"
[ "$status" = 204 ] && DELETED=yes
if [ -n "$STORE_C" ]; then
  check agent-spans-deleted-from-store yes "$(spans_gone "$ORG_ID" "$AGENT_ID")"
  check other-org-spans-kept yes "$(yes_no test "$(store_spans "$ORG_B" "$AGENT_ID")" -gt 0 2>/dev/null)"
else
  skip agent-spans-deleted-from-store "$NO_STORE"
  skip other-org-spans-kept "$NO_STORE"
fi

# --- No secret in any log -------------------------------------------------------------
# The store's passwords, observability-query's credential, and every agent key
# and user token, looked for as fixed strings in every container of the project.
{
  in_volumes_of "$OBS_INIT_C" sh -c 'for f in /out/*/*-password; do cat "$f"; echo; done'
  in_volumes_of "$QUERY_C" cat /amp/credential/observability-query
  cat "$DIR/tokens"
  echo
} | sed '/^[[:space:]]*$/d' > "$DIR/secrets"
check secrets-collected yes "$(yes_no test "$(wc -l < "$DIR/secrets")" -ge 5)"
leaks=""
for c in $(docker ps -aq --filter "label=com.docker.compose.project=$PROJECT"); do
  docker logs "$c" 2>&1 | grep -qF -f "$DIR/secrets" &&
    leaks="$leaks $(docker inspect -f '{{index .Config.Labels "com.docker.compose.service"}}' "$c")"
done
check no-secret-in-logs "" "${leaks# }"

echo "== observability: $pass passed, $fail failed, $skipped skipped"
[ "$fail" -eq 0 ]
