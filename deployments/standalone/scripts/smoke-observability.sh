#!/usr/bin/env bash
# smoke-observability.sh — smoke-test the observability data plane
# (`make up-observability` or `make dev-up-observability`, with the bundled
# ClickHouse or your own): an agent sends spans straight to the OTel collector
# with its agent key, and they are read back from observability-query with a
# read token the observability module mints.
#
#   scripts/smoke-observability.sh [--key-checks]
#
# Signs in as admin, creates a project and an external agent and issues the
# agent's key, as smoke.sh does. Then it checks that:
#   - the collector's and observability-query's ports are published on
#     127.0.0.1 only and the bundled ClickHouse's and the collector's gateway
#     intake (4319) on no address; the gateway intake's network is internal,
#     and only gateway-runtime joins the collector there;
#     the collector shares no network with amp-api, and the key refresher and
#     observability-query share one only with amp-api;
#   - amp-api and amp-init mount no data-plane folder and hold no store
#     setting; observability-query never mounts amp-api's data, runs as 1000
#     with a read-only root filesystem, and its credential is 0600, owned by
#     1000, and kept when its step runs again;
#   - observability-query skips the check of amp-api's self-signed
#     certificate only because its setting says so, logged that warning
#     once, and connected without a restart;
#   - the schema step applied the schema reading only its own folder;
#   - the module shows agents the collector's address and the console
#     observability-query's, and amp-api serves no trace route;
#   - a raw OTLP/HTTP span sent with the key is stored under the key's
#     organization, project and agent, whatever the span itself claims, and
#     without the gateway mark it claims, and is read back with a read token; a read token for another organization
#     reads none of it, and no token, a sign-in token or an agent key reads
#     nothing;
#   - `amp module health observability` shows observability-query connected,
#     and no other workload, the store answering and a newest span no older
#     than this run, and names the collector and the key refresher from its
#     report;
#   - the collector refuses (401) no key, a sign-in token, a tampered key,
#     keys from other issuers or signed by another key, an expired key and a
#     key with an unknown kid, and drops a span whose key names no agent;
#   - at the gateway intake, sent over OTLP/gRPC from inside the collector's
#     network namespace with tokens signed by amp-api's key: the gateway
#     controller's token with spans.write, alone or with another scope, gets
#     its external_processing.process span stored under the token's
#     organization and the agent the span's annotations name, whatever it
#     claims, marked as the gateway's and with only the allowed attributes;
#     the batch's other spans are dropped; annotations naming another
#     organization's agent store the span under the token's organization;
#     a token for the AI Gateway with no workload, or without spans.write or
#     with spans.writer, is accepted and its span dropped; and a read token,
#     observability-query's heartbeat token, an agent key and no token are
#     refused (gRPC status 16);
#   - with amp-api stopped, the read token still reads; with
#     observability-query stopped, the module is degraded;
#   - no store password, credential or read token is in any container's logs.
# --key-checks also checks the key refresher (about 9 minutes; it stops and
# recreates amp-api, and restores its signing keys at the end): an unknown kid
# makes no one fetch amp-api's keys; spans are accepted while amp-api is down
# for 6 minutes; and a signing key rotation in the documented order works.
# Last, it deletes the agent and checks in ClickHouse itself that
# observability-query deleted the agent's spans once their delete was queued.
# Those store checks run clickhouse-client as ClickHouse's default user inside
# STORE_CONTAINER (your own ClickHouse's container), else inside the bundled
# ClickHouse; with neither, they are skipped. They never use a store password.
#
# Settings come from the environment, else from .env next to the compose
# files: AMP_API_PORT, AMP_OTLP_PORT, AMP_QUERY_PORT and COMPOSE_PROJECT_NAME.
# --key-checks recreates amp-api with the compose files it was started with.
# The admin password is AMP_ADMIN_PASSWORD if set, else the one amp-init
# generated. Tokens, keys and the secrets the log check looks for stay in 0600
# files in a temporary folder removed on exit, are sent with curl -H @file,
# grep -f or on a throwaway container's stdin, and are never printed. Exits
# non-zero if any check fails.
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
PROJECT=$(setting COMPOSE_PROJECT_NAME amp-lite)
container() { # SERVICE [-a]: its running container, or with -a its newest
  docker ps -q ${2:+"$2"} --filter "label=com.docker.compose.project=$PROJECT" \
    --filter "label=com.docker.compose.service=$1" | head -1
}
API_C=$(container amp-api)
INIT_C=$(container amp-init -a)
COLLECTOR_C=$(container otel-collector)
REFRESHER_C=$(container key-refresher)
QUERY_C=$(container observability-query)
MIGRATE_C=$(container observability-migrate -a)
OBS_INIT_C=$(container observability-init -a)
CREDENTIAL_C=$(container observability-credential -a)
BUNDLED_C=$(container clickhouse)
STORE_C=${STORE_CONTAINER:-$BUNDLED_C}
if [ -z "$API_C" ] || [ -z "$COLLECTOR_C" ] || [ -z "$REFRESHER_C" ] || [ -z "$QUERY_C" ] ||
  [ -z "$MIGRATE_C" ] || [ -z "$OBS_INIT_C" ] || [ -z "$CREDENTIAL_C" ]; then
  echo "The observability data plane of Compose project $PROJECT is not running (make up-observability)" >&2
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
CREATED=no DELETED=no ROTATING=no STOPPED=no QUERY_STOPPED=no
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
# Restarts the key refresher and waits for its fetch at start to reach amp-api
# and the collector to reload the keys file.
refresh_keys() {
  local before _
  before=$(jwks_fetches)
  docker restart "$REFRESHER_C" >/dev/null
  for _ in $(seq 30); do
    [ "$(jwks_fetches)" -gt "$before" ] && { sleep 3; return 0; }
    sleep 1
  done
  return 1
}

# The admin's session, kept for the API calls.
signin() {
  if [ -n "${AMP_ADMIN_PASSWORD:-}" ]; then printf '%s' "$AMP_ADMIN_PASSWORD"
  else docker exec "$API_C" cat /var/lib/agent-manager/secrets/admin-password; fi |
    jq -Rn '{username: "admin", password: input}' |
    curl -s -X POST "$API/auth/login" -H 'Content-Type: application/json' -d @- |
    jq -r '.access_token // empty | "Authorization: Bearer " + .' > "$DIR/signin.h"
}
api() { curl -s -o "$BODY" -w '%{http_code}' -H "@$DIR/signin.h" -H 'Content-Type: application/json' "$@"; }

# Issues an agent key for the smoke agent: OUT_JWT.
agent_key() {
  api -X POST "$API/api/v1/agents/$AG/token?project=$P" -d '{}' >/dev/null
  jq -r '.token // empty' "$BODY" > "$1"
  : > "$BODY"
  [ -s "$1" ]
}
# Mints a read token for the smoke agent: OUT_JWT. Its queryUrl goes to
# $DIR/query-url.
read_token() {
  api -X POST "$API/m/observability/read-token" -d "{\"project\":\"$P\",\"agent\":\"$AG\"}" >/dev/null
  jq -r '.token // empty' "$BODY" > "$1"
  jq -r '.queryUrl // empty' "$BODY" > "$DIR/query-url"
  : > "$BODY"
  [ -s "$1" ]
}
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
# organization and the gateway mark on its resource and on itself: TRACE SPAN
# [CLAIMED_AGENT_UID].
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
        attr("agent-manager/agent-version"; "smoke-1.2.3"),
        attr("amp.span.source"; "gateway")
      ] + (if $agent == "" then [] else [attr("agent-manager/agent-uid"; $agent)] end))},
      scopeSpans: [{scope: {name: "smoke"}, spans: [{
        traceId: $trace, spanId: $span, name: "invoke_agent smoke", kind: 2,
        startTimeUnixNano: $start, endTimeUnixNano: $end,
        attributes: [attr("agent-manager/org-id"; "spoofed-org"), attr("amp.span.source"; "gateway"),
          attr("gen_ai.operation.name"; "invoke_agent")],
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
# OTLP/gRPC for the gateway intake, built as protobuf in hex: a varint, a
# length-delimited field (FIELD HEX), a string field (FIELD STRING), a fixed64
# field (FIELD N) and string attributes (FIELD KEY VALUE...).
hex() { printf '%s' "$1" | od -An -tx1 | tr -d ' \n'; }
pb_varint() {
  local n=$1 out=
  while [ "$n" -ge 128 ]; do out+=$(printf '%02x' $(((n & 127) | 128))); n=$((n >> 7)); done
  printf '%s%02x' "$out" "$n"
}
pb_len() { printf '%s%s%s' "$(pb_varint $((($1 << 3) | 2)))" "$(pb_varint $((${#2} / 2)))" "$2"; }
pb_str() { pb_len "$1" "$(hex "$2")"; }
pb_fixed64() {
  local h i
  h=$(printf '%016x' "$2")
  printf '%02x' $((($1 << 3) | 1))
  for i in 14 12 10 8 6 4 2 0; do printf '%s' "${h:$i:2}"; done
}
pb_attrs() {
  local f=$1
  shift
  while [ $# -ge 2 ]; do pb_len "$f" "$(pb_str 1 "$1")$(pb_len 2 "$(pb_str 1 "$2")")"; shift 2; done
}
# A server span as the gateway's policy engine sends it: TRACE SPAN NAME
# [KEY VALUE]...
gw_span() {
  local now
  now=$(date +%s)
  pb_len 2 "$(pb_len 1 "$1")$(pb_len 2 "$2")$(pb_str 5 "$3")3002$(pb_fixed64 7 $(((now - 1) * 1000000000)))$(pb_fixed64 8 $((now * 1000000000)))$(pb_attrs 9 "${@:4}")"
}
# A gateway call's spans, with the smoke agent's annotations: its
# external_processing.process span SPAN, a phase's and a policy's. They and
# the resource claim CLAIMED_ORG, another agent, the agent mark and a token
# with spans.write, and carry a header and a body: TRACE SPAN CLAIMED_ORG.
gw_request() {
  local spans
  spans=$(gw_span "$1" "$2" external_processing.process \
    agent-manager/project-uid "$(claim project_uid)" agent-manager/agent-uid "$(claim component_uid)" \
    agent-manager/environment-uid "$(claim environment_uid)" agent-manager/org-id "$3" amp.span.source agent \
    route_name smoke-route api_name smoke-api api_version v1 api_context /smoke operation_path /chat/completions \
    http.response.status_code 200 http.request.header.authorization smoke-secret-header request.body smoke-secret-body)
  spans+=$(gw_span "$1" "$(openssl rand -hex 8)" external_processing.process_request_headers \
    agent-manager/project-uid "$(claim project_uid)" agent-manager/agent-uid "$(claim component_uid)")
  spans+=$(gw_span "$1" "$(openssl rand -hex 8)" policy.request.smoke \
    agent-manager/project-uid "$(claim project_uid)" agent-manager/agent-uid "$(claim component_uid)")
  pb_len 1 "$(pb_len 1 "$(pb_attrs 1 service.name policy-engine agent-manager/org-id "$3" \
    agent-manager/agent-uid other-agent amp.span.source agent amp.gateway.wl gateway-controller \
    amp.gateway.scope spans.write)")$(pb_len 2 "$(pb_len 1 "$(pb_str 1 policy-engine)")$spans")"
}
# Sends gw_request's spans to the gateway intake from inside the collector's
# network namespace, the token read from stdin there; prints the gRPC status:
# HEADER_FILE|- TRACE SPAN CLAIMED_ORG.
send_gateway() {
  local msg
  msg=$(gw_request "$2" "$3" "$4")
  { if [ "$1" != - ]; then cat "$1"; else echo; fi
    # shellcheck disable=SC2059 # the format is only \xHH escapes
    printf "$(printf '00%08x%s' $((${#msg} / 2)) "$msg" | sed 's/../\\x&/g')"
  } | docker run -i --rm --network "container:$COLLECTOR_C" --entrypoint sh "$CURL_IMAGE" -c '
    IFS= read -r auth
    set -- -H "Content-Type: application/grpc" -H "TE: trailers"
    [ -n "$auth" ] && set -- "$@" -H "$auth"
    curl -s -m 10 --http2-prior-knowledge "$@" --data-binary @- -o /dev/null -D - \
      http://127.0.0.1:4319/opentelemetry.proto.collector.trace.v1.TraceService/Export' |
    tr -d '\r' | sed -n 's/^grpc-status: *//p' | tail -1
}
# Whether the agent's trace list, read with HEADER_FILE (the read token by
# default), holds TRACE, waiting up to WAIT seconds: TRACE [WAIT [HEADER_FILE]].
stored() {
  local _
  for _ in $(seq "${2:-30}"); do
    read_query "${3:-$DIR/read.h}" "/traces?project=$P&agent=$AG&$WINDOW&limit=1000" >/dev/null
    jq -e --arg t "$1" '.traces | any(.traceId == $t)' "$BODY" >/dev/null 2>&1 && { echo yes; return; }
    sleep 1
  done
  echo no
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
  if [ "$ROTATING" = yes ]; then
    echo "== restoring amp-api's signing keys"
    docker exec "$API_C" sh -c "mv -f $JWT_DIR/public-keys-config.json.smoke $JWT_DIR/public-keys-config.json &&
      rm -f $JWT_DIR/private-key-2.pem $JWT_DIR/public-key-2.pem"
    "${COMPOSE[@]}" up -d --no-deps --wait amp-api >/dev/null 2>&1 || echo "WARN amp-api did not come back up" >&2
    API_C=$(container amp-api)
    refresh_keys || echo "WARN the key refresher did not fetch the restored keys" >&2
  fi
  if [ "$CREATED" = yes ]; then
    signin
    [ "$DELETED" = yes ] || api -X DELETE "$API/api/v1/agents/$AG?project=$P" >/dev/null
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
# The gateway intake is on no address, only on its internal network.
GATEWAY_NET=${PROJECT}_observability-gateway
check gateway-port-not-published "" "$(docker port "$COLLECTOR_C" 4319/tcp 2>/dev/null)"
check collector-on-gateway-network yes "$(yes_no grep -qx "$GATEWAY_NET" <(networks "$COLLECTOR_C"))"
check gateway-network-internal true "$(docker network inspect -f '{{.Internal}}' "$GATEWAY_NET" 2>/dev/null)"
members() { # NETWORK...: the containers on them
  docker network inspect -f '{{range $id, $_ := .Containers}}{{$id}} {{end}}' "$@" | tr ' ' '\n' | sed '/^$/d' | cut -c1-12 | sort -u
}
check gateway-network-members-collector-and-runtime \
  "$(printf '%s\n' "$COLLECTOR_C" "$(container gateway-runtime)" | sort | tr '\n' ' ' | sed 's/ $//')" \
  "$(members "$GATEWAY_NET" | tr '\n' ' ' | sed 's/ $//')"
REFRESHER_NETS=$(networks "$REFRESHER_C")
check refresher-shares-networks-only-with-api "$API_C" "$(members $REFRESHER_NETS | grep -vx "$REFRESHER_C" | tr '\n' ' ' | sed 's/ $//')"
SHARED_WITH_API=$(comm -12 <(networks "$QUERY_C") <(networks "$API_C"))
check query-shares-internal-network-only-with-api "$API_C" "$(members $SHARED_WITH_API | grep -vx "$QUERY_C" | tr '\n' ' ' | sed 's/ $//')"
# From inside the collector's network namespace, with the key refresher's image.
CURL_IMAGE=$(docker inspect -f '{{.Config.Image}}' "$REFRESHER_C")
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
# only because its setting says so, logged that warning once, and connected
# without a restart.
check query-skips-core-cert-check-by-setting true "$(docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$QUERY_C" | sed -n 's/^MODULE_OBSERVABILITY_QUERY_CORE_INSECURE_SKIP_VERIFY=//p')"
check query-warned-of-skipped-cert-check-once 1 "$(docker logs "$QUERY_C" 2>&1 | grep -c "not checking amp-api's certificate (MODULE_OBSERVABILITY_QUERY_CORE_INSECURE_SKIP_VERIFY)")"
check query-restarts 0 "$(docker inspect -f '{{.RestartCount}}' "$QUERY_C")"
check query-connected-to-core yes "$(yes_no grep -q 'connected to the core' <(docker logs "$QUERY_C" 2>&1))"

# --- The schema step ------------------------------------------------------------------
# It applied the schema, reading only its own folder: no core volume, a
# read-only root filesystem, and no password in its environment or settings.
check schema-step-applied 0 "$(docker inspect -f '{{.State.ExitCode}}' "$MIGRATE_C")"
check schema-step-mounts-only-its-folder "/amp/migrate:false" "$(docker inspect -f '{{range .Mounts}}{{.Destination}}:{{.RW}} {{end}}' "$MIGRATE_C" | sed 's/ $//')"
check schema-step-read-only true "$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}}' "$MIGRATE_C")"
check schema-step-env-holds-no-password "" "$(docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$MIGRATE_C" | grep -iE '^[^=]*(PASSWORD|SECRET|TOKEN)=' | cut -d= -f1 | tr '\n' ' ')"
check schema-step-settings-hold-no-password "" "$(grep -v '^#' <<<"$MIGRATE_SETTINGS" | cut -d: -f1 | grep -iE '(PASSWORD|SECRET|TOKEN)' | tr '\n' ' ')"
check schema-step-settings-name-store yes "$(yes_no grep -q '^clickhouse.url: ' <<<"$MIGRATE_SETTINGS")"

# Spans filter/FILTER dropped, from the collector's own metrics: [FILTER], by
# default no-identity, which drops spans with no org, project or agent.
dropped() {
  in_collector http://127.0.0.1:8888/metrics |
    awk -v f="filter/${1:-no-identity}" '$1 == "otelcol_processor_filter_spans_filtered{filter=\"" f "\"}" { n = $2 } END { printf "%d", n }'
}

# --- The agent ---------------------------------------------------------------------
signin
if [ -s "$DIR/signin.h" ]; then check login ok ok; else check login ok "no token (is AUTH_MODE file?)"; exit 1; fi
check setup 200 "$(api "$API/m/observability/setup")"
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
if read_token "$DIR/read.jwt"; then check read-token ok ok; else check read-token ok none; exit 1; fi
check read-token-query-url "$QUERY" "$(cat "$DIR/query-url")"
bearer "$DIR/read.jwt" "$DIR/read.h"
T0=$(date +%s)
WINDOW="startTime=$(iso $((T0 - 600)))&endTime=$(iso $((T0 + 3600)))"
check no-trace-routes-on-amp 404 "$(api "$API/m/observability/traces?project=$P&agent=$AG&$WINDOW")"

# --- A span from the agent's own SDK, read with a read token ---------------------------
TRACE=$(openssl rand -hex 16)
SPAN=$(openssl rand -hex 8)
check span-accepted 200 "$(send "$DIR/agent.h" "$TRACE" "$SPAN")"
check span-stored-under-agent yes "$(stored "$TRACE")"
check span-read 200 "$(read_query "$DIR/read.h" "/traces/$TRACE/spans/$SPAN")"
res() { jq -r --arg k "$1" '.resource[$k] // empty' "$BODY"; }
check span-org-from-key "$(claim org_id)" "$(res agent-manager/org-id)"
check span-project-from-key "$(claim project_uid)" "$(res agent-manager/project-uid)"
check span-agent-from-key "$(claim component_uid)" "$(res agent-manager/agent-uid)"
check span-environment-from-key "$(claim environment_uid)" "$(res agent-manager/environment-uid)"
check span-agent-version-kept smoke-1.2.3 "$(res agent-manager/agent-version)"
check span-spoofed-org-gone no "$(yes_no grep -q spoofed-org "$BODY")"
check span-gateway-mark-gone no "$(yes_no grep -q amp.span.source "$BODY")"
# observability-query reads only with a read token.
LIST="/traces?project=$P&agent=$AG&$WINDOW"
check query-no-token 401 "$(read_query - "$LIST")"
check query-signin-token 401 "$(read_query "$DIR/signin.h" "$LIST")"
check query-agent-key 401 "$(read_query "$DIR/agent.h" "$LIST")"
check query-other-agent 403 "$(read_query "$DIR/read.h" "/traces?project=$P&agent=other-agent&$WINDOW")"

# --- Two organizations ------------------------------------------------------------------
# What amp-api would mint for another organization: the same agent IDs and
# names under another organization's ID, signed with amp-api's key. An agent
# key for it sends a span there; neither organization's read token reads the
# other's.
READ_HEADER=$(header_of "$DIR/read.jwt")
READ_CLAIMS=$(claims_of "$DIR/read.jwt")
ORG_B=$(od -An -tx1 -N16 /dev/urandom | tr -d ' \n' | sed -E 's/^(.{8})(.{4}).(.{3}).(.{3})(.{12})$/\1-\2-4\3-8\4-\5/')
mint "$DIR/read-b.h" "$READ_HEADER" "$(jq -c --arg o "$ORG_B" '.org_id = $o' <<<"$READ_CLAIMS")"
mint "$DIR/agent-b.h" "$HEADER" "$(jq -c --arg o "$ORG_B" '.org_id = $o' <<<"$CLAIMS")"
TRACE_B=$(openssl rand -hex 16)
check other-org-span-accepted 200 "$(send "$DIR/agent-b.h" "$TRACE_B")"
check other-org-reads-its-span yes "$(stored "$TRACE_B" 30 "$DIR/read-b.h")"
check other-org-reads-none-of-ours no "$(stored "$TRACE" 1 "$DIR/read-b.h")"
check ours-reads-none-of-other-org no "$(stored "$TRACE_B" 1)"
check other-org-reads-not-our-span 404 "$(read_query "$DIR/read-b.h" "/traces/$TRACE/spans/$SPAN")"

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
# The collector and the key refresher send no heartbeat; Health names them from the report.
check health-names-collector yes "$(jq -r 'if (."otel-collector" // "" | test("^newest span [0-9]+ (s|min|h) ago$")) then "yes" else "no" end' <<<"$HEALTH" 2>/dev/null)"
check health-names-key-refresher yes "$(jq -r 'if (."key-refresher" // "" | test("^keys file [0-9]+ (s|min) old$")) then "yes" else "no" end' <<<"$HEALTH" 2>/dev/null)"

# --- Refused keys -------------------------------------------------------------------
NOW=$(date +%s)
check no-key 401 "$(send - "$(openssl rand -hex 16)")"
check signin-token 401 "$(send "$DIR/signin.h" "$(openssl rand -hex 16)")"
check read-token-as-agent-key 401 "$(send "$DIR/read.h" "$(openssl rand -hex 16)")"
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

# --- The gateway intake -------------------------------------------------------------
# Workload tokens as the core signs them, with amp-api's key: the gateway
# controller's for ORG with SCOPE, edited by JQ: OUT ORG SCOPE [JQ].
gateway_token() {
  mint "$1" "$READ_HEADER" "$(jq -cn --arg org "$2" --arg scope "$3" --argjson t "$(date +%s)" '{
    iss: "agent-manager-service/workload", sub: "smoke-gateway", aud: ["amp-module:ai-gateway"],
    jti: "smoke-gateway", iat: $t, nbf: $t, exp: ($t + 900),
    mod: "ai-gateway", wl: "gateway-controller", inst: "smoke", org_id: $org, scope: $scope}' | jq -c "${4:-.}")"
}
span_attr() { jq -r --arg k "$1" '.attributes[$k] // empty' "$BODY"; }
# Our gateway's call span, claiming the other organization: stored under the
# token's organization and the agent its annotations name, marked, with only
# the allowed attributes, and without the batch's phase and policy spans.
gateway_token "$DIR/gateway.h" "$(claim org_id)" spans.write
GT=$(openssl rand -hex 16)
GS=$(openssl rand -hex 8)
check gateway-span-accepted 0 "$(send_gateway "$DIR/gateway.h" "$GT" "$GS" "$ORG_B")"
check gateway-span-stored-under-annotated-agent yes "$(stored "$GT")"
check gateway-span-read 200 "$(read_query "$DIR/read.h" "/traces/$GT/spans/$GS")"
check gateway-span-org-from-token "$(claim org_id)" "$(res agent-manager/org-id)"
check gateway-span-project-from-annotation "$(claim project_uid)" "$(res agent-manager/project-uid)"
check gateway-span-agent-from-annotation "$(claim component_uid)" "$(res agent-manager/agent-uid)"
check gateway-span-environment-from-annotation "$(claim environment_uid)" "$(res agent-manager/environment-uid)"
check gateway-span-marked gateway "$(span_attr amp.span.source)"
check gateway-span-keeps-route smoke-route "$(span_attr route_name)"
check gateway-span-allowed-attributes-only \
  "amp.span.source api_context api_name api_version http.response.status_code operation_path route_name" \
  "$(jq -r '.attributes | keys | join(" ")' "$BODY")"
check gateway-span-holds-no-header-body-or-claim no "$(yes_no grep -Eq "smoke-secret|amp\.gateway\.|other-agent|$ORG_B" "$BODY")"
check gateway-span-list 200 "$(read_query "$DIR/read.h" "/traces/$GT/spans?$WINDOW")"
check gateway-only-call-span-stored external_processing.process "$(jq -r '[.spans[].spanName] | join(" ")' "$BODY")"
gateway_token "$DIR/gateway-2.h" "$(claim org_id)" "gateways.connect spans.write"
T=$(openssl rand -hex 16)
check gateway-second-scope-accepted 0 "$(send_gateway "$DIR/gateway-2.h" "$T" "$(openssl rand -hex 8)" "$ORG_B")"
check gateway-second-scope-stored yes "$(stored "$T")"
# Another organization's gateway whose route names our agent, claiming our
# organization: the span is that organization's.
gateway_token "$DIR/gateway-b.h" "$ORG_B" spans.write
T=$(openssl rand -hex 16)
check gateway-other-org-accepted 0 "$(send_gateway "$DIR/gateway-b.h" "$T" "$(openssl rand -hex 8)" "$(claim org_id)")"
check gateway-other-org-stored-under-token-org yes "$(stored "$T" 30 "$DIR/read-b.h")"
check gateway-other-org-not-ours no "$(stored "$T" 1)"
# Tokens for the AI Gateway that aren't the controller's with spans.write:
# accepted, and their three spans each dropped. The spans claim a workload
# and scope that would pass.
before=$(dropped gateway-token)
for tc in 'no-workload:del(.wl)' 'no-spans-write:.scope = "gateways.connect"' 'spans-writer:.scope = "gateways.connect spans.writer"'; do
  gateway_token "$DIR/gateway-x.h" "$(claim org_id)" spans.write "${tc#*:}"
  T=$(openssl rand -hex 16)
  check "gateway-${tc%%:*}-accepted" 0 "$(send_gateway "$DIR/gateway-x.h" "$T" "$(openssl rand -hex 8)" "$ORG_B")"
  check "gateway-${tc%%:*}-not-stored" no "$(stored "$T" 1)"
done
check gateway-token-gate-dropped 9 "$(($(dropped gateway-token) - before))"
# Refused: a read token, observability-query's heartbeat token, an agent key and no token.
mint "$DIR/heartbeat.h" "$READ_HEADER" "$(jq -cn --argjson t "$(date +%s)" '{
  iss: "agent-manager-service/workload", sub: "observability-query", aud: ["amp-module:observability"],
  jti: "smoke-heartbeat", iat: $t, nbf: $t, exp: ($t + 900),
  mod: "observability", wl: "observability-query", inst: "smoke", scope: "traces.delete health.report"}')"
for tc in read-token:read.h heartbeat-token:heartbeat.h agent-key:agent.h no-token:-; do
  h=${tc#*:}
  [ "$h" != - ] && h=$DIR/$h
  check "gateway-${tc%%:*}-refused" 16 "$(send_gateway "$h" "$(openssl rand -hex 16)" "$(openssl rand -hex 8)" "$(claim org_id)")"
done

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

if [ "$KEY_CHECKS" = yes ]; then
  # --- An unknown kid fetches nothing --------------------------------------------------
  # Right after a refresher fetch, the next is 5 minutes away.
  check refresher-fetches-at-start ok "$(refresh_keys && echo ok)"
  before=$(jwks_fetches)
  refused=0
  for i in $(seq 20); do
    forge "$DIR/kid.h" "$(jq -c --arg k "made-up-$i-$RANDOM" '.kid = $k' <<<"$HEADER")" "$CLAIMS"
    [ "$(send "$DIR/kid.h" "$(openssl rand -hex 16)")" = 401 ] && refused=$((refused + 1))
  done
  sleep 3
  check unknown-kids-refused 20 "$refused"
  check unknown-kids-fetch-no-keys 0 "$(($(jwks_fetches) - before))"

  # --- amp-api down for 6 minutes --------------------------------------------------------
  echo "== stopping amp-api for 6 minutes"
  since=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  docker stop "$API_C" >/dev/null && STOPPED=yes
  DOWN=()
  accepted=0
  for minute in 0 1 2 3 4 5 6; do
    [ "$minute" -gt 0 ] && sleep 60
    t=$(openssl rand -hex 16)
    DOWN+=("$t")
    [ "$(send "$DIR/agent.h" "$t")" = 200 ] && accepted=$((accepted + 1))
  done
  check spans-accepted-while-api-down 7 "$accepted"
  check refresher-kept-last-keys yes "$(yes_no grep -q 'kept the last keys file' <(docker logs --since "$since" "$REFRESHER_C" 2>&1))"
  docker start "$API_C" >/dev/null && STOPPED=no
  healthy "$API_C"
  signin
  # The read token minted at the start may be near its end by now.
  read_token "$DIR/read.jwt" && bearer "$DIR/read.jwt" "$DIR/read.h"
  stored_down=0
  for t in "${DOWN[@]}"; do [ "$(stored "$t")" = yes ] && stored_down=$((stored_down + 1)); done
  check spans-from-downtime-stored 7 "$stored_down"

  # --- Rotating the signing key, in the documented order ---------------------------------
  # 1. Add the new key to the public keys, restart amp-api, and let the
  #    refresher fetch (instead of waiting up to 5 minutes).
  echo "== rotating the signing key"
  docker exec "$API_C" sh -c "umask 077 && cp $JWT_DIR/public-keys-config.json $JWT_DIR/public-keys-config.json.smoke &&
    openssl genrsa -out $JWT_DIR/private-key-2.pem 2048 2>/dev/null &&
    openssl rsa -in $JWT_DIR/private-key-2.pem -pubout -out $JWT_DIR/public-key-2.pem 2>/dev/null" && ROTATING=yes
  docker exec "$API_C" cat "$JWT_DIR/public-keys-config.json" |
    jq '.keys += [{kid: "key-2", algorithm: "RS256", publicKeyPath: "public-key-2.pem", description: "smoke rotation"}]' |
    docker exec -i "$API_C" sh -c "cat > $JWT_DIR/public-keys-config.json.new && mv -f $JWT_DIR/public-keys-config.json.new $JWT_DIR/public-keys-config.json"
  docker restart "$API_C" >/dev/null
  healthy "$API_C"
  check rotate-jwks-has-new-key yes "$(yes_no grep -q '"key-2"' <(curl -s "$API/auth/external/jwks.json"))"
  check rotate-refresher-fetched ok "$(refresh_keys && echo ok)"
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
  read_token "$DIR/read.jwt" && bearer "$DIR/read.jwt" "$DIR/read.h"
  check rotate-new-read-token-signed-by-new-key key-2 "$(header_of "$DIR/read.jwt" | jq -r .kid)"
  check rotate-new-key-span-read-with-new-read-token yes "$(stored "$NEW")"
  check rotate-old-key-still-accepted 200 "$(send "$DIR/agent.h" "$(openssl rand -hex 16)")"
  # 3. Remove the old key, restart amp-api and let the refresher fetch.
  docker exec "$API_C" cat "$JWT_DIR/public-keys-config.json" | jq '.keys |= map(select(.kid != "key-1"))' |
    docker exec -i "$API_C" sh -c "cat > $JWT_DIR/public-keys-config.json.new && mv -f $JWT_DIR/public-keys-config.json.new $JWT_DIR/public-keys-config.json"
  docker restart "$API_C" >/dev/null
  healthy "$API_C"
  check rotate-refresher-fetched-again ok "$(refresh_keys && echo ok)"
  check rotate-old-key-refused 401 "$(send "$DIR/agent.h" "$(openssl rand -hex 16)")"
  check rotate-new-key-still-accepted 200 "$(send "$DIR/new.h" "$(openssl rand -hex 16)")"
  signin
fi

# --- Deleting the agent ------------------------------------------------------------
# agent.deleted queues the agent's span delete; observability-query leases it
# and deletes the spans with its cleaner login.
ORG_ID=$(claim org_id) AGENT_ID=$(claim component_uid)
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
# The store's passwords, observability-query's credential and the read token,
# looked for as fixed strings in every container of the project.
{
  in_volumes_of "$OBS_INIT_C" sh -c 'for f in /out/*/*-password; do cat "$f"; echo; done'
  in_volumes_of "$QUERY_C" cat /amp/credential/observability-query
  cat "$DIR/read.jwt"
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
