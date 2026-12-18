#!/usr/bin/env bash
# smoke-observability.sh — smoke-test the observability data plane (a stack
# started with COMPOSE_PROFILES=observability, with the bundled ClickHouse or
# your own): an agent sends spans straight to the OTel collector with its
# agent key, and they are read back from observability-controller with the
# token of a signed-in user.
#
#   scripts/smoke-observability.sh [--key-checks | --kubernetes]
#
# Signs in as admin, creates a project and an external agent and gets the
# agent's span key from amp-api, which observability-controller signs. Then it
# checks that:
#   - the collector's and observability-controller's ports are published on
#     127.0.0.1 only and the bundled ClickHouse's on no address; the
#     collector shares no network with amp-api, and observability-controller
#     shares one only with amp-api, and, with the ThunderID overlay, none
#     with ThunderID, whose keys it reaches through this machine;
#   - amp-api and amp-init mount no data-plane folder and hold no store
#     setting; observability-controller never mounts amp-api's data, runs as
#     1000 with a read-only root filesystem, and its credential is 0600,
#     owned by 1000, and kept when its step runs again;
#   - observability-controller alone mounts its signing folder,
#     observability-init included, 0700, with its signing key 0600, both
#     owned by 1000; the collector mounts no keys file, and reads
#     observability-controller's keys URL, which serves its signing key
#     first, only ES256 keys, and no private part;
#   - with the bundled gateway, amp-api writes its key 0640 in a 0750
#     folder, both owned by 1000, and gateway-runtime can read it; the key
#     names the gateway key issuer, and the keys URL serves its public key;
#   - observability-controller skips the check of amp-api's self-signed
#     certificate only because its setting says so, logged that warning
#     once, and connected without a restart;
#   - the schema step applied the schema reading only its own folder;
#   - the module shows agents the collector's address and the console
#     observability-controller's, and amp-api serves no trace route;
#   - a raw OTLP/HTTP span sent with the key is stored under the key's
#     organization, project and agent, whatever the span itself claims, and
#     is read back with a user token; a user of another organization reads
#     none of it, and no token, an agent key, a workload token or a bad user
#     token reads nothing;
#   - with the bundled gateway, a call it refuses for want of an API key,
#     carrying that span in traceparent, adds one gateway span under it;
#   - `amp module health observability` shows observability-controller connected,
#     no connected plane, the store answering and a newest span no older
#     than this run, and names the collector and the keys' last fetch from
#     its report; with the evaluation runner's file on, it also says a runner
#     asked for work;
#   - the collector refuses (401) no key, a user token, a tampered key, the
#     key amp-api's own agent key route signs, keys from other issuers or
#     signed by another key, an expired span key and a key with an unknown kid;
#   - with amp-api stopped, the user token still reads; with
#     observability-controller stopped, the channel line says not connected;
#   - with the module off (amp-api recreated without it in AMP_MODULES), the
#     span key route answers 501, the keys URL serves no key, so the
#     collector, restarted to drop the keys it keeps for 5 minutes, refuses
#     the span key, and reads answer 503; all work again once it is back on;
#   - no store password, credential, span key, gateway key or user token, and
#     no private key, is in any container's logs.
# --key-checks also checks the keys (about 3 minutes; it stops and recreates
# amp-api, and restores its signing keys at the end): an unknown kid makes no
# one fetch amp-api's keys sooner; while amp-api is down spans are accepted,
# also after observability-controller and the collector restart, while reads
# wait for amp-api's keys; observability-controller reconnects once amp-api is
# back; and a rotation of amp-api's signing key, which signs user tokens, in
# the documented order reaches observability-controller. Last, it deletes the
# agent and checks in ClickHouse itself that observability-controller deleted
# the agent's spans once their delete was queued. Those store checks run
# clickhouse-client as ClickHouse's default user inside STORE_CONTAINER (your
# own ClickHouse's container), else inside the bundled ClickHouse; with
# neither, they are skipped. They never use a store password.
#
# --kubernetes smokes the Helm charts instead: the data plane's chart
# (deployments/helm/amp-observability) beside the amp chart, both reached
# through port-forwards on the ports below (.github/scripts/
# helm-smoke-observability.sh). It runs the checks that need no Compose: the
# keys URL, the agent and its span read back, two organizations, health, the
# refused keys and user tokens, the deleted agent's spans in the store, and no
# secret in the logs of either namespace's pods. It needs AMP_ADMIN_PASSWORD;
# KUBE_AMP, amp-api's pod as <namespace>/<resource> (amp/deploy/amp), for the
# amp CLI and the key it signs user tokens with; and KUBE_OBS, the data
# plane's namespace. KUBE_STORE, the bundled ClickHouse's pod the same way,
# runs the store checks; without it they are skipped. CLICKHOUSE_DATABASE
# (otel) names the store's database.
#
# Settings come from the environment, else from .env next to the compose
# files: AMP_API_PORT, AMP_OTLP_PORT, AMP_OBSERVABILITY_CONTROLLER_PORT,
# AMP_GATEWAY_OTLP_URL (the collector's gateway port as the module's setup
# names it, http://otel-collector:4319), GATEWAY_HOST, GATEWAY_PORT and
# COMPOSE_PROJECT_NAME. It recreates amp-api with the compose files and the
# module list it was started with. The admin password is AMP_ADMIN_PASSWORD if
# set, else the one amp-init generated. Tokens, keys and the secrets the log
# check looks for stay in 0600 files in a temporary folder removed on exit,
# are sent with curl -H @file or grep -f, and are never printed. Exits
# non-zero if any check fails.
set -uo pipefail

KEY_CHECKS=no KUBERNETES=no
case "${1:-}" in
  "") ;;
  --key-checks) KEY_CHECKS=yes ;;
  --kubernetes) KUBERNETES=yes ;;
  *) echo "usage: $0 [--key-checks | --kubernetes]" >&2; exit 2 ;;
esac
RUNTIME=docker
[ "$KUBERNETES" = yes ] && RUNTIME=kubectl
for tool in curl jq openssl "$RUNTIME"; do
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
CONTROLLER_PORT=$(setting AMP_OBSERVABILITY_CONTROLLER_PORT 9098)
CONTROLLER=http://localhost:$CONTROLLER_PORT
GATEWAY_OTLP=$(setting AMP_GATEWAY_OTLP_URL http://otel-collector:4319)
GW=http://$(setting GATEWAY_HOST default-default.gateway.localhost):$(setting GATEWAY_PORT 19080)
PROJECT=$(setting COMPOSE_PROJECT_NAME amp)
if [ "$KUBERNETES" = yes ]; then
  if [ -z "${AMP_ADMIN_PASSWORD:-}" ] || [ -z "${KUBE_AMP:-}" ] || [ -z "${KUBE_OBS:-}" ]; then
    echo "--kubernetes needs AMP_ADMIN_PASSWORD, KUBE_AMP (amp-api's pod, <namespace>/<resource>) and KUBE_OBS (the data plane's namespace)" >&2
    exit 2
  fi
  # Runs a command in amp-api, with -i first to pass stdin: [-i] COMMAND...
  in_api() {
    local i=()
    [ "$1" = -i ] && { i=(-i); shift; }
    kubectl -n "${KUBE_AMP%%/*}" exec ${i[@]+"${i[@]}"} "${KUBE_AMP#*/}" -- "$@"
  }
  # Runs a command in the store: COMMAND...
  in_store() { kubectl -n "${KUBE_STORE%%/*}" exec "${KUBE_STORE#*/}" -- "$@"; }
  STORE_C=${KUBE_STORE:-}
  SPAN_TABLE="${CLICKHOUSE_DATABASE:-otel}.otel_traces"
  GATEWAY_C=
else
  container() { # SERVICE [-a]: its running container, or with -a its newest
    docker ps -q ${2:+"$2"} --filter "label=com.docker.compose.project=$PROJECT" \
      --filter "label=com.docker.compose.service=$1" | head -1
  }
  API_C=$(container amp-api)
  INIT_C=$(container amp-init -a)
  THUNDER_C=$(container thunder)
  COLLECTOR_C=$(container otel-collector)
  CONTROLLER_C=$(container observability-controller)
  MIGRATE_C=$(container observability-migrate -a)
  OBS_INIT_C=$(container observability-init -a)
  CREDENTIAL_C=$(container observability-credential -a)
  BUNDLED_C=$(container clickhouse)
  STORE_C=${STORE_CONTAINER:-$BUNDLED_C}
  if [ -z "$API_C" ] || [ -z "$COLLECTOR_C" ] || [ -z "$CONTROLLER_C" ] ||
    [ -z "$MIGRATE_C" ] || [ -z "$OBS_INIT_C" ] || [ -z "$CREDENTIAL_C" ]; then
    echo "The observability data plane of Compose project $PROJECT is not running (COMPOSE_PROFILES=observability make up)" >&2
    exit 2
  fi
  # Runs a command in amp-api, with -i first to pass stdin: [-i] COMMAND...
  in_api() {
    local i=()
    [ "$1" = -i ] && { i=(-i); shift; }
    docker exec ${i[@]+"${i[@]}"} "$API_C" "$@"
  }
  # Runs a command in the store: COMMAND...
  in_store() { docker exec "$STORE_C" "$@"; }
  OBS_IMAGE=$(docker inspect -f '{{.Config.Image}}' "$CONTROLLER_C")
  # Reads files from CONTAINER's volumes as root, in a throwaway container of
  # the data plane's image: CONTAINER COMMAND...
  in_volumes_of() { local c=$1; shift; docker run --rm --volumes-from "$c" --user 0:0 --network none --entrypoint "$1" "$OBS_IMAGE" "${@:2}"; }
  # A settings file, each setting on a line as its dotted key (clickhouse.url).
  flat_settings() { awk '/^[a-z_]+:$/{sec=substr($0, 1, length($0)-1); next} /^  [^ ]/{sub(/^  /, ""); print sec "." $0; next} {print}'; }
  # The schema step's settings, which observability-init writes.
  MIGRATE_SETTINGS=$(in_volumes_of "$MIGRATE_C" cat /amp/migrate/settings.yaml | flat_settings)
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
fi

umask 077
DIR=$(mktemp -d)
BODY=$DIR/body
JWT_DIR=/var/lib/agent-manager/secrets/jwt
SIGNING_KEY=$JWT_DIR/private.pem
P=obs-smoke-$RANDOM
AG=obs-agent-$RANDOM
LP=obs-smoke-llm-$RANDOM
CREATED=no DELETED=no LP_CREATED=no ROTATING=no STOPPED=no CONTROLLER_STOPPED=no MODULE_OFF=no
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
# observability-controller's keys URL, as the collector reads it.
keys_url() {
  if [ "$KUBERNETES" = yes ]; then curl -s "$CONTROLLER/keys"
  else docker exec "$CONTROLLER_C" wget -qO- http://127.0.0.1:8080/keys; fi
}
keys_count() { keys_url | jq '.keys | length'; }
# Restarts observability-controller, which downloads amp-api's keys as it
# starts.
restart_controller() { docker restart "$CONTROLLER_C" >/dev/null && healthy "$CONTROLLER_C"; }
# Whether CONTAINER logged that it connected to the core since SINCE, waiting
# up to 90 seconds, past observability-controller's retry backoff: CONTAINER
# SINCE.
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

# Gets a span key for the smoke agent from amp-api, which
# observability-controller signs: OUT_JWT [BODY].
agent_key() {
  local body=${2:-'{}'}
  api -X POST "$API/api/v1/observability/agents/$AG/span-key?project=$P" -d "$body" >/dev/null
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
  sig=$(printf '%s' "$input" | in_api -i openssl dgst -sha256 -sign "$SIGNING_KEY" | b64url)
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
# Reads from observability-controller: HEADER_FILE|- PATH.
read_controller() {
  local auth=()
  [ "$1" != - ] && auth=(-H "@$1")
  curl -s -o "$BODY" -w '%{http_code}' ${auth[@]+"${auth[@]}"} "$CONTROLLER/api/v1$2"
}
# Whether the agent's trace list, read with HEADER_FILE (the user token by
# default), holds TRACE, waiting up to WAIT seconds: TRACE [WAIT [HEADER_FILE]].
stored() {
  local _
  for _ in $(seq "${2:-30}"); do
    read_controller "${3:-$DIR/user.h}" "$LIST&limit=1000" >/dev/null
    jq -e --arg t "$1" '.list | any(.traceId == $t)' "$BODY" >/dev/null 2>&1 && { echo yes; return; }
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
    read_controller "$DIR/user.h" "/traces/$1/spans?$SCOPE&$WINDOW" >/dev/null
    got=$(jq -r '[.list[]? | select(.source == "gateway") | .parentSpanId] | join(",")' "$BODY" 2>/dev/null)
    [ -n "$got" ] && break
    sleep 1
  done
  printf '%s' "$got"
}
# The store's count of an agent's spans: ORG AGENT. Read as ClickHouse's
# default user, which its image keeps to the container's own loopback.
store_spans() {
  in_store clickhouse-client --param_org="$1" --param_agent="$2" \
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
[ "$KUBERNETES" = yes ] || in_api sh -c 'command -v amp' >/dev/null 2>&1 || AMP_CLI=(su-exec 1000:1000 ./tmp/agent-manager-service)
module_health() { in_api "${AMP_CLI[@]}" module health observability 2>/dev/null; }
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
# The health report's channel line, waiting up to 60 seconds for one that starts with WANT: WANT.
channel_becomes() {
  local _ got=
  for _ in $(seq 30); do
    got=$(module_health | sed -n '/^{/,/^}/p' | jq -r '.channel // ""' 2>/dev/null)
    case "$got" in "$1"*) break ;; esac
    sleep 2
  done
  printf '%s' "$got"
}

cleanup() {
  if [ "$CONTROLLER_STOPPED" = yes ]; then docker start "$CONTROLLER_C" >/dev/null; healthy "$CONTROLLER_C"; fi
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
    restart_controller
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

# The Compose stack's networks, mounts, users and one-off services: Compose only.
if [ "$KUBERNETES" = no ]; then
  # --- Network ---------------------------------------------------------------------
  check otlp-port-published "127.0.0.1:$OTLP_PORT" "$(docker port "$COLLECTOR_C" 4318/tcp | tr '\n' ' ' | sed 's/ $//')"
  check controller-port-published "127.0.0.1:$CONTROLLER_PORT" "$(docker port "$CONTROLLER_C" 8080/tcp | tr '\n' ' ' | sed 's/ $//')"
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
  SHARED_WITH_API=$(comm -12 <(networks "$CONTROLLER_C") <(networks "$API_C"))
  check controller-shares-internal-network-only-with-api "$API_C " "$(members $SHARED_WITH_API | grep -vx "$CONTROLLER_C" | tr '\n' ' ')"
  # ThunderID runs only with .github/compose/thunder.yml.
  if [ -n "$THUNDER_C" ]; then
    for c in "$CONTROLLER_C" "$COLLECTOR_C"; do
      name=$(docker inspect -f '{{index .Config.Labels "com.docker.compose.service"}}' "$c")
      check "$name-shares-no-network-with-thunder" "" "$(comm -12 <(networks "$c") <(networks "$THUNDER_C") | tr '\n' ' ')"
    done
    # observability-controller reaches ThunderID's keys through this machine, as the docs set.
    THUNDER_OUT=$(docker port "$THUNDER_C" | head -1 | sed 's/.*://')
    check controller-reaches-thunder-keys-through-host yes \
      "$(yes_no docker exec "$CONTROLLER_C" wget -qO /dev/null -T 5 "http://host.docker.internal:$THUNDER_OUT/oauth2/jwks")"
  else
    skip thunder-network-checks "the stack runs no ThunderID"
  fi
  # From inside the collector's network namespace, with a curl image.
  CURL_IMAGE=curlimages/curl:8.23.0
  API_IP=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}' "$API_C" | cut -d' ' -f1)
  in_collector() { docker run --rm --network "container:$COLLECTOR_C" "$CURL_IMAGE" -s -m 3 "$@"; }
  for target in amp-api:8080 "$API_IP:8080"; do
    check "collector-cannot-reach-api ($target)" 000 "$(in_collector -o /dev/null -w '%{http_code}' "http://$target/healthz")"
  done
  # The collector reaches observability-controller's keys URL on a network only the two share.
  check collector-reaches-keys-url 200 "$(in_collector -o /dev/null -w '%{http_code}' http://observability-controller:8080/keys)"
  KEYS_NET=$(comm -12 <(networks "$COLLECTOR_C") <(networks "$CONTROLLER_C"))
  check keys-network-holds-only-controller-and-collector "$(printf '%s\n' "$COLLECTOR_C" "$CONTROLLER_C" | sort | tr '\n' ' ')" \
    "$(members $KEYS_NET | tr '\n' ' ')"

  # --- What amp holds ----------------------------------------------------------------
  # amp-api and amp-init mount no data-plane folder, and hold no store setting
  # or password.
  volumes_of() { docker inspect -f '{{range .Mounts}}{{if .Name}}{{.Name}} {{end}}{{end}}' "$1" | tr ' ' '\n' | sed '/^$/d' | sed "s/^${PROJECT}_//" | sort; }
  for c in "$API_C" "$INIT_C"; do
    name=$(docker inspect -f '{{index .Config.Labels "com.docker.compose.service"}}' "$c")
    check "$name-mounts-no-data-plane-folder" "" "$(volumes_of "$c" | grep -E '^observability-' | tr '\n' ' ')"
    check "$name-holds-no-store-setting" "" "$(docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$c" | grep -E '^MODULE_OBSERVABILITY_CLICKHOUSE_' | cut -d= -f1 | tr '\n' ' ')"
  done
  # observability-controller never mounts amp-api's data or secrets, runs as
  # 1000 with a read-only root filesystem, and reads its credential, 0600 and
  # owned by 1000.
  check controller-mounts-no-amp-data "" "$(volumes_of "$CONTROLLER_C" | grep -E '^amp-(data|secrets|shared-secrets)$' | tr '\n' ' ')"
  check controller-user 1000:1000 "$(docker inspect -f '{{.Config.User}}' "$CONTROLLER_C")"
  check controller-read-only true "$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}}' "$CONTROLLER_C")"
  check credential-file "600 1000:1000" "$(in_volumes_of "$CONTROLLER_C" stat -c '%a %u:%g' /amp/credential/observability-controller)"
  check credential-step-done 0 "$(docker inspect -f '{{.State.ExitCode}}' "$CREDENTIAL_C")"
  # Run again, the credential step keeps the credential.
  credential_sum() { in_volumes_of "$CONTROLLER_C" sha256sum /amp/credential/observability-controller | cut -d' ' -f1; }
  before=$(credential_sum)
  "${COMPOSE[@]}" run --rm --no-deps observability-credential > "$DIR/credential.out" 2>&1
  check credential-rerun-keeps-it yes "$(yes_no grep -q 'kept the credential already in' "$DIR/credential.out")"
  check credential-unchanged "$before" "$(credential_sum)"
  # observability-controller skips the check of amp-api's self-signed certificate
  # only because its setting says so, logged that warning once since it last
  # started, and connected without a restart.
  check controller-skips-core-cert-check-by-setting true "$(in_volumes_of "$CONTROLLER_C" cat /amp/controller/settings.yaml | flat_settings | sed -n 's/^controller.core_insecure_skip_verify: "*\([a-z]*\)"*$/\1/p')"
  check controller-warned-of-skipped-cert-check-once 1 "$(docker logs --since "$(docker inspect -f '{{.State.StartedAt}}' "$CONTROLLER_C")" "$CONTROLLER_C" 2>&1 | grep -c "not checking amp-api's certificate (MODULE_OBSERVABILITY_CONTROLLER_CORE_INSECURE_SKIP_VERIFY)")"
  check controller-restarts 0 "$(docker inspect -f '{{.RestartCount}}' "$CONTROLLER_C")"
  check controller-connected-to-core yes "$(yes_no grep -q 'connected to the core' <(docker logs "$CONTROLLER_C" 2>&1))"
  # observability-controller alone mounts its signing folder, observability-init
  # included, and its key is its user's alone; the collector mounts no keys
  # file.
  check controller-mounts-signing-folder true "$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/amp/signing"}}{{.RW}}{{end}}{{end}}' "$CONTROLLER_C")"
  check obs-init-mounts-no-signing-folder "" "$(volumes_of "$OBS_INIT_C" | grep -x observability-signing || true)"
  check collector-mounts-no-keys "" "$(volumes_of "$COLLECTOR_C" | grep -E '^observability-(keys|signing)$' | tr '\n' ' ')"
  check signing-folder "700 1000:1000" "$(in_volumes_of "$CONTROLLER_C" stat -c '%a %u:%g' /amp/signing)"
  check signing-key-file "600 1000:1000" "$(in_volumes_of "$CONTROLLER_C" stat -c '%a %u:%g' /amp/signing/signing-key.pem)"
  # With the bundled gateway, amp-api writes its key for itself and its group
  # alone, which gateway-runtime joins. observability-controller signed the
  # key and serves its public key at the keys URL under the key's kid.
  GATEWAY_C=$(container gateway-runtime)
  if [ -n "$GATEWAY_C" ]; then
    check gateway-key-folder "750 1000:1000" "$(in_volumes_of "$API_C" stat -c '%a %u:%g' /amp/gateway-key)"
    check gateway-key-file "640 1000:1000" "$(in_volumes_of "$API_C" stat -c '%a %u:%g' /amp/gateway-key/key)"
    check gateway-runtime-reads-gateway-key yes "$(yes_no docker exec "$GATEWAY_C" sh -c 'test -r /amp/gateway-key/key')"
    in_volumes_of "$API_C" cat /amp/gateway-key/key | sed 's/^.*Bearer //' > "$DIR/gateway.jwt"
    check gateway-key-issuer amp-obs-plane "$(claims_of "$DIR/gateway.jwt" | jq -r .iss)"
    GATEWAY_KID=$(header_of "$DIR/gateway.jwt" | jq -r '.kid // empty')
    check keys-url-serves-gateway-key yes "$(keys_url | jq -r --arg k "$GATEWAY_KID" 'if $k != "" and any(.keys[]; .kid == $k) then "yes" else "no" end')"
  else
    for c in gateway-key-folder gateway-key-file gateway-runtime-reads-gateway-key gateway-key-issuer keys-url-serves-gateway-key; do
      skip "$c" "no gateway-runtime"
    done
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
else
  skip compose-checks "the networks, mounts, users and one-off services of the Compose stack"
fi

# --- The keys URL ------------------------------------------------------------------
# observability-controller serves its signing key first, then gateway keys'
# public keys, all ES256, and no private part.
check keys-url-signing-key-first "EC ES256" "$(keys_url | jq -r '"\(.keys[0].kty) \(.keys[0].alg)"')"
check keys-url-only-es256-keys yes "$(keys_url | jq -r 'if all(.keys[]; .kty == "EC" and .alg == "ES256" and (.kid // "") != "") then "yes" else "no" end')"
check keys-url-no-private-part false "$(keys_url | jq '[.keys[] | has("d")] | any')"

# --- The agent ---------------------------------------------------------------------
signin
if [ -s "$DIR/user.jwt" ]; then check login ok ok; else check login ok "no token (is AUTH_MODE file?)"; exit 1; fi
check setup 200 "$(api "$API/api/v1/observability/setup")"
check setup-plane shared "$(jq -r '.plane' "$BODY")"
check setup-otlp-endpoint "$OTLP" "$(jq -r '.otlpEndpoint' "$BODY")"
check setup-controller-url "$CONTROLLER" "$(jq -r '.queryUrl' "$BODY")"
check setup-gateway-otlp-endpoint "$GATEWAY_OTLP" "$(jq -r '.gatewayOtlpEndpoint' "$BODY")"
check project-create 202 "$(api -X POST "$API/api/v1/projects" \
  -d "{\"apiVersion\":\"ai-control-plane.choreolabs.com/v1\",\"kind\":\"Project\",\"metadata\":{\"name\":\"$P\"},\"spec\":{\"displayName\":\"Smoke $P\"}}")"
check agent-create 202 "$(api -X POST "$API/api/v1/agents" \
  -d "{\"apiVersion\":\"ai-control-plane.choreolabs.com/v1\",\"kind\":\"Agent\",\"metadata\":{\"name\":\"$AG\",\"annotations\":{\"ai-control-plane.choreolabs.com/project-id\":\"$P\"}},\"spec\":{\"displayName\":\"Smoke $AG\",\"provisioning\":{\"type\":\"external\"},\"agentType\":{\"type\":\"external-agent-api\",\"subType\":\"custom-api\"}}}")"
CREATED=yes
if agent_key "$DIR/agent.jwt"; then check agent-key ok ok; else check agent-key ok none; exit 1; fi
bearer "$DIR/agent.jwt" "$DIR/agent.h"
check agent-key-issuer amp-obs-plane "$(claims_of "$DIR/agent.jwt" | jq -r .iss)"
check agent-key-audience amp-agent-spans "$(claims_of "$DIR/agent.jwt" | jq -r '.aud | join(",")')"
HEADER=$(header_of "$DIR/agent.jwt")
CLAIMS=$(claims_of "$DIR/agent.jwt")
claim() { jq -r --arg c "$1" '.[$c] // empty' <<<"$CLAIMS"; }
# The IDs the console and amctl name the agent by are those in its key.
PROJECT_ID=$(uid "/api/v1/projects/$P") AGENT_ID=$(uid "/api/v1/agents/$AG?project=$P")
check project-id "$(claim project_uid)" "$PROJECT_ID"
check agent-id "$(claim agent_uid)" "$AGENT_ID"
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
check span-read 200 "$(read_controller "$DIR/user.h" "/traces/$TRACE/spans/$SPAN?$SCOPE")"
res() { jq -r --arg k "$1" '.resource[$k] // empty' "$BODY"; }
check span-org-from-key "$(claim org_id)" "$(res agent-manager/org-id)"
check span-project-from-key "$(claim project_uid)" "$(res agent-manager/project-uid)"
check span-agent-from-key "$(claim agent_uid)" "$(res agent-manager/agent-uid)"
check span-environment-from-key "$(claim environment_uid)" "$(res agent-manager/environment-uid)"
check span-agent-version-kept smoke-1.2.3 "$(res agent-manager/agent-version)"
check span-spoofed-org-gone no "$(yes_no grep -q spoofed-org "$BODY")"
# observability-controller reads only with a user token, for one agent.
check controller-no-token 401 "$(read_controller - "$LIST")"
check controller-agent-key 401 "$(read_controller "$DIR/agent.h" "$LIST")"
check controller-no-agent 400 "$(read_controller "$DIR/user.h" "/traces?$WINDOW")"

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
# What amp-api would sign for a user of another organization: the same user
# under another organization's ID. That user reads none of ours.
USER_HEADER=$(header_of "$DIR/user.jwt")
USER_CLAIMS=$(claims_of "$DIR/user.jwt")
check user-org-is-agents "$(claim org_id)" "$(jq -r .ouId <<<"$USER_CLAIMS")"
ORG_B=$(od -An -tx1 -N16 /dev/urandom | tr -d ' \n' | sed -E 's/^(.{8})(.{4}).(.{3}).(.{3})(.{12})$/\1-\2-4\3-8\4-\5/')
mint "$DIR/user-b.h" "$USER_HEADER" "$(jq -c --arg o "$ORG_B" '.ouId = $o' <<<"$USER_CLAIMS")"
check other-org-reads-none-of-ours no "$(stored "$TRACE" 1 "$DIR/user-b.h")"
check other-org-reads-not-our-span 404 "$(read_controller "$DIR/user-b.h" "/traces/$TRACE/spans/$SPAN?$SCOPE")"
check naming-our-org-reads-none-either no "$(LIST="$LIST&organization=$(claim org_id)&orgId=$(claim org_id)" stored "$TRACE" 1 "$DIR/user-b.h")"

# --- Health ------------------------------------------------------------------------
# observability-controller reports every 30 seconds; waits for a report with the
# span sent above.
check health-controller-connected yes "$(yes_no grep -Eq '^observability +ok +observability-controller +[^- ]' <(module_health))"
check health-no-connected-plane yes "$(yes_no grep -Eq '^observability +ok +observability-plane +- ' <(module_health))"
# Both are UTC YYYY-MM-DDTHH:MM:SSZ once the fraction is dropped, so they compare as strings.
for _ in $(seq 25); do
  HEALTH=$(module_health | sed -n '/^{/,/^}/p')
  jq -e --arg t "$(iso $((T0 - 1)))" '(.newestSpan | type) == "string" and (.newestSpan | sub("\\.[0-9]+"; "")) >= $t' <<<"$HEALTH" >/dev/null 2>&1 && break
  sleep 2
done
check health-store-reachable true "$(jq -r '.storeReachable' <<<"$HEALTH" 2>/dev/null)"
check health-newest-span-recent yes "$(jq -r --arg t "$(iso $((T0 - 1)))" \
  'if (.newestSpan | type) == "string" and (.newestSpan | sub("\\.[0-9]+"; "")) >= $t then "yes" else "no" end' <<<"$HEALTH" 2>/dev/null)"
# The collector opens no channel; Health names it, and the keys' age, from
# the report.
check health-names-collector yes "$(jq -r 'if (."otel-collector" // "" | test("^newest span [0-9]+ (s|min|h) ago$")) then "yes" else "no" end' <<<"$HEALTH" 2>/dev/null)"
check health-keys-recent yes "$(jq -r 'if (.keys // "" | test("^fetched, or observability-controller started, ([0-9]+ s|[0-9] min) ago$")) then "yes" else "no" end' <<<"$HEALTH" 2>/dev/null)"
# With docker-compose.evaluation.yml on, a runner asks observability-controller
# for work, and the next report says so.
if [ "$KUBERNETES" = no ] && [ -n "$(container evaluation-runner)" ]; then
  runner_line() { module_health | sed -n '/^{/,/^}/p' | jq -r '."evaluation-runner" // ""' 2>/dev/null; }
  for _ in $(seq 25); do
    grep -Eq '^a runner asked for work [0-9]+ s ago$' <<<"$(runner_line)" && break
    sleep 3
  done
  check health-runner-asked yes "$(yes_no grep -Eq '^a runner asked for work [0-9]+ s ago$' <<<"$(runner_line)")"
else
  skip health-runner-asked "no evaluation runner in this stack"
fi

# --- Refused keys -------------------------------------------------------------------
NOW=$(date +%s)
check no-key 401 "$(send - "$(openssl rand -hex 16)")"
check user-token-as-agent-key 401 "$(send "$DIR/user.h" "$(openssl rand -hex 16)")"
# The key's claims claiming another organization, with the key's signature.
SIG=$(cut -d. -f3 "$DIR/agent.jwt")
printf 'Authorization: Bearer %s.%s.%s\n' "$(cut -d. -f1 "$DIR/agent.jwt")" \
  "$(jq -c '.org_id = "spoofed-org"' <<<"$CLAIMS" | b64url)" "$SIG" > "$DIR/tampered.h"
check tampered-key 401 "$(send "$DIR/tampered.h" "$(openssl rand -hex 16)")"
# The span key's claims, signed by amp-api (the user token's header names its
# key), not observability-controller.
mint "$DIR/issuer.h" "$(header_of "$DIR/user.jwt")" "$CLAIMS"
check plane-issuer-signed-by-api 401 "$(send "$DIR/issuer.h" "$(openssl rand -hex 16)")"
# A workload token's issuer, signed by the same key (workload tokens are).
mint "$DIR/workload.h" "$(jq -c '.typ = "amp-workload+jwt"' <<<"$(header_of "$DIR/user.jwt")")" \
  "$(jq -c '.iss = "agent-manager-service/workload" | .aud = ["amp-module:ai-gateway"]' <<<"$CLAIMS")"
check workload-issuer 401 "$(send "$DIR/workload.h" "$(openssl rand -hex 16)")"
# A 3-second span key, sent once it expired; a 1-second one can run out on the way.
if agent_key "$DIR/short.jwt" '{"expires_in":"3s"}'; then
  sleep 4
  bearer "$DIR/short.jwt" "$DIR/expired.h"
  check expired-key 401 "$(send "$DIR/expired.h" "$(openssl rand -hex 16)")"
else
  check expired-key 401 "no short-lived span key"
fi
openssl genrsa -out "$DIR/other.pem" 2048 2>/dev/null
forge "$DIR/other-key.h" "$(jq -c '.alg = "RS256"' <<<"$HEADER")" "$CLAIMS"
check signed-by-another-key 401 "$(send "$DIR/other-key.h" "$(openssl rand -hex 16)")"
# The collector tries each of its keys whatever the kid says, so a made-up kid
# is refused when none of them signed the token.
forge "$DIR/kid.h" "$(jq -c '.alg = "RS256" | .kid = "made-up-kid"' <<<"$HEADER")" "$CLAIMS"
check unknown-kid 401 "$(send "$DIR/kid.h" "$(openssl rand -hex 16)")"

# --- Refused user tokens --------------------------------------------------------------
# The user's own claims, signed with amp-api's key, read; each change to them
# is refused.
reads_with() { # HEADER CLAIMS
  mint "$DIR/changed.h" "$1" "$2"
  read_controller "$DIR/changed.h" "$LIST"
}
check controller-user-claims 200 "$(reads_with "$USER_HEADER" "$USER_CLAIMS")"
check controller-other-issuer 401 "$(reads_with "$USER_HEADER" "$(jq -c '.iss = "another-issuer"' <<<"$USER_CLAIMS")")"
check controller-other-audience 401 "$(reads_with "$USER_HEADER" "$(jq -c '.aud = "another-audience"' <<<"$USER_CLAIMS")")"
check controller-expired 401 "$(reads_with "$USER_HEADER" "$(jq -c --argjson t "$NOW" '.iat = $t - 7200 | .nbf = $t - 7200 | .exp = $t - 60' <<<"$USER_CLAIMS")")"
check controller-no-permission 403 "$(reads_with "$USER_HEADER" "$(jq -c '.scope = "amp:agent:read"' <<<"$USER_CLAIMS")")"
check controller-workload-token 401 "$(reads_with "$(jq -c '.typ = "amp-workload+jwt"' <<<"$USER_HEADER")" \
  "$(jq -c '.iss = "agent-manager-service/workload" | .aud = ["amp-module:observability"]' <<<"$USER_CLAIMS")")"
check controller-other-method 401 "$(reads_with "$(jq -c '.alg = "HS256"' <<<"$USER_HEADER")" "$USER_CLAIMS")"
forge "$DIR/changed.h" "$USER_HEADER" "$USER_CLAIMS"
check controller-signed-by-another-key 401 "$(read_controller "$DIR/changed.h" "$LIST")"
printf 'Authorization: Bearer %s.%s.\n' "$(jq -cj '.alg = "none"' <<<"$USER_HEADER" | b64url)" "$(printf '%s' "$USER_CLAIMS" | b64url)" > "$DIR/changed.h"
check controller-unsigned 401 "$(read_controller "$DIR/changed.h" "$LIST")"

# A span that claims another agent is stored under the key's agent.
LATER=$(openssl rand -hex 16)
check later-span-accepted 200 "$(send "$DIR/agent.h" "$LATER" "" "spoofed-agent")"
check later-span-stored yes "$(stored "$LATER")"

# Stopping amp-api and observability-controller, and the module off: Compose
# only.
if [ "$KUBERNETES" = no ]; then
  # --- amp-api down: reads go on ------------------------------------------------------------
  echo "== stopping amp-api"
  docker stop "$API_C" >/dev/null && STOPPED=yes
  check read-while-api-down yes "$(stored "$LATER" 5)"
  docker start "$API_C" >/dev/null && STOPPED=no
  healthy "$API_C"
  signin

  # --- observability-controller down: the channel line says so; no workload is required --------------
  echo "== stopping observability-controller"
  docker stop "$CONTROLLER_C" >/dev/null && CONTROLLER_STOPPED=yes
  check health-channel-down-without-controller "not connected" "$(channel_becomes "not connected" | cut -c1-13)"
  check health-status-stays-ok ok "$(status_becomes ok)"
  docker start "$CONTROLLER_C" >/dev/null && CONTROLLER_STOPPED=no
  healthy "$CONTROLLER_C"
  check health-channel-back-with-controller connected "$(channel_becomes connected)"

  # --- The module off: the data plane refuses ---------------------------------------------
  # amp-api recreated without the module in its list:
  # observability-controller hears it from its refused channel, so the
  # collector refuses the agent key and reads answer 503. Back on, both work
  # again.
  echo "== turning the observability module off"
  MODULE_OFF=yes
  OFF_MODULES=$(tr -d '[:space:]' <<<"$MODULES" | tr ',' '\n' | grep -vx observability | paste -sd, -)
  recreate_api "${OFF_MODULES:-none}"
  signin
  check off-setup-not-served 501 "$(api "$API/api/v1/observability/setup")"
  check off-span-key-not-served 501 "$(api -X POST "$API/api/v1/observability/agents/$AG/span-key?project=$P" -d '{}')"
  check off-keys-url-empty 0 "$(becomes 0 keys_count)"
  # The collector keeps the keys it read for 5 minutes; restarted, it reads none.
  docker restart "$COLLECTOR_C" >/dev/null
  check off-agent-key-refused 401 "$(becomes 401 send "$DIR/agent.h" "$(openssl rand -hex 16)")"
  check off-read-refused 503 "$(becomes 503 read_controller "$DIR/user.h" "$LIST")"
  echo "== turning the observability module on again"
  recreate_api "$MODULES" && MODULE_OFF=no
  signin
  BACK=$(openssl rand -hex 16)
  check on-again-agent-key-accepted 200 "$(becomes 200 send "$DIR/agent.h" "$BACK")"
  check on-again-span-read yes "$(stored "$BACK")"
  check on-again-health ok "$(status_becomes ok)"

  if [ "$KEY_CHECKS" = yes ]; then
    # --- An unknown kid fetches nothing from amp-api ----------------------------------------
    # observability-controller fetches amp-api's keys every 5 minutes, and
    # no sooner; the collector asks observability-controller's keys URL,
    # never amp-api.
    before=$(jwks_fetches)
    refused=0 started=$SECONDS
    for i in $(seq 20); do
      forge "$DIR/kid.h" "$(jq -c --arg k "made-up-$i-$RANDOM" '.alg = "RS256" | .kid = $k' <<<"$HEADER")" "$CLAIMS"
      [ "$(send "$DIR/kid.h" "$(openssl rand -hex 16)")" = 401 ] && refused=$((refused + 1))
      forge "$DIR/kid.h" "$(jq -c --arg k "made-up-$i-$RANDOM" '.kid = $k' <<<"$USER_HEADER")" "$USER_CLAIMS"
      [ "$(read_controller "$DIR/kid.h" "$LIST")" = 401 ] && refused=$((refused + 1))
    done
    sleep 3
    check unknown-kids-refused 40 "$refused"
    fetched=$(($(jwks_fetches) - before)) most=$(((SECONDS - started) / 300 + 1))
    check unknown-kids-fetch-no-more-keys yes "$(yes_no test "$fetched" -le "$most")"

    # --- amp-api down: spans go on -------------------------------------------------------
    # Half a minute with amp-api stopped, then observability-controller and the
    # collector restarted while it still is: span keys are
    # observability-controller's, so spans are accepted throughout. Reads wait
    # for amp-api's keys, which observability-controller downloads once amp-api
    # is back, and it reconnects.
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
    echo "== restarting observability-controller and the collector with amp-api down"
    docker restart "$CONTROLLER_C" "$COLLECTOR_C" >/dev/null
    check controller-healthy-with-api-down ok "$(healthy "$CONTROLLER_C" && echo ok)"
    t=$(openssl rand -hex 16)
    DOWN+=("$t")
    check collector-accepts-with-api-down yes "$(accepts_again "$t")"
    check read-waits-for-api-keys 503 "$(read_controller "$DIR/user.h" "$LIST")"
    since=$(date -u +%Y-%m-%dT%H:%M:%SZ)
    docker start "$API_C" >/dev/null && STOPPED=no
    healthy "$API_C"
    check controller-reconnects yes "$(reconnected "$CONTROLLER_C" "$since")"
    check read-after-api-back 200 "$(becomes 200 read_controller "$DIR/user.h" "$LIST")"
    signin
    stored_down=0
    for t in "${DOWN[@]}"; do [ "$(stored "$t")" = yes ] && stored_down=$((stored_down + 1)); done
    check spans-from-downtime-stored 4 "$stored_down"

    # --- Rotating amp-api's signing key, in the documented order -------------------------
    # It signs user tokens with file login. 1. Add the new key to the public
    # keys, restart amp-api, then observability-controller, which downloads it.
    echo "== rotating amp-api's signing key"
    cp "$DIR/user.h" "$DIR/old-user.h"
    docker exec "$API_C" sh -c "umask 077 && cp $JWT_DIR/public-keys-config.json $JWT_DIR/public-keys-config.json.smoke &&
      openssl genrsa -out $JWT_DIR/private-key-2.pem 2048 2>/dev/null &&
      openssl rsa -in $JWT_DIR/private-key-2.pem -pubout -out $JWT_DIR/public-key-2.pem 2>/dev/null" && ROTATING=yes
    docker exec "$API_C" cat "$JWT_DIR/public-keys-config.json" |
      jq '.keys += [{kid: "key-2", algorithm: "RS256", publicKeyPath: "public-key-2.pem", description: "smoke rotation"}]' |
      docker exec -i "$API_C" sh -c "cat > $JWT_DIR/public-keys-config.json.new && mv -f $JWT_DIR/public-keys-config.json.new $JWT_DIR/public-keys-config.json"
    docker restart "$API_C" >/dev/null
    healthy "$API_C"
    restart_controller
    check rotate-jwks-has-new-key yes "$(yes_no grep -q '"key-2"' <(curl -s "$API/auth/external/jwks.json"))"
    # 2. Sign new user tokens with it.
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
    check rotate-new-user-token-signed-by-new-key key-2 "$(header_of "$DIR/user.jwt" | jq -r .kid)"
    check rotate-new-user-token-reads 200 "$(becomes 200 read_controller "$DIR/user.h" "$LIST")"
    check rotate-old-user-token-still-reads 200 "$(read_controller "$DIR/old-user.h" "$LIST")"
    check rotate-span-key-unchanged 200 "$(send "$DIR/agent.h" "$(openssl rand -hex 16)")"
    # 3. Remove the old key, restart amp-api and observability-controller: user
    #    tokens signed with it are refused.
    docker exec "$API_C" cat "$JWT_DIR/public-keys-config.json" | jq '.keys |= map(select(.kid != "key-1"))' |
      docker exec -i "$API_C" sh -c "cat > $JWT_DIR/public-keys-config.json.new && mv -f $JWT_DIR/public-keys-config.json.new $JWT_DIR/public-keys-config.json"
    docker restart "$API_C" >/dev/null
    healthy "$API_C"
    restart_controller
    check rotate-new-user-token-reads-after 200 "$(becomes 200 read_controller "$DIR/user.h" "$LIST")"
    check rotate-old-user-token-refused 401 "$(read_controller "$DIR/old-user.h" "$LIST")"
    signin
  fi
else
  skip stop-and-module-off "stopping amp-api or observability-controller, and the module off, need Compose"
fi

# --- Deleting the agent ------------------------------------------------------------
# agent.deleted sends observability-controller a message on its channel; it
# deletes the spans with its cleaner login.
ORG_ID=$(claim org_id)
NO_STORE="no ClickHouse container to read: set STORE_CONTAINER to your own ClickHouse's (KUBE_STORE with --kubernetes)"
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
else
  skip agent-spans-deleted-from-store "$NO_STORE"
fi

# --- No secret in any log -------------------------------------------------------------
# The store's passwords, observability-controller's credential, every agent key
# and user token, and the bundled gateway's key, looked for as fixed strings
# in every container's logs.
# Adds name to leaks when the logs COMMAND prints hold a secret, and to unread
# when it fails; the logs are read in full before the search. COMMAND...
logs_have_secret() {
  if ! "$@" > "$DIR/logs" 2>&1; then unread="$unread $name"; return; fi
  if grep -qF -f "$DIR/secrets" "$DIR/logs"; then leaks="$leaks $name"; fi
}
# FILE's lines that are not blank.
nonblank() { sed '/^[[:space:]]*$/d' "$1" | wc -l | tr -d ' '; }
# Each source's secrets, in a file of its own: emptied when the source fails.
if [ "$KUBERNETES" = no ]; then
  in_volumes_of "$OBS_INIT_C" sh -c 'for f in /out/*/*-password; do cat "$f"; echo; done' > "$DIR/passwords" ||
    : > "$DIR/passwords"
  in_volumes_of "$CONTROLLER_C" cat /amp/credential/observability-controller > "$DIR/credential" || : > "$DIR/credential"
else
  kubectl -n "$KUBE_OBS" get secrets -l app.kubernetes.io/name=amp-observability -o json |
    jq -r '.items[].data // {} | to_entries[] | select(.key | endswith("-password")) | .value | @base64d' > "$DIR/passwords" ||
    : > "$DIR/passwords"
  controller_pod=$(kubectl -n "$KUBE_OBS" get pods -o name -l app.kubernetes.io/name=amp-observability,app.kubernetes.io/component=controller | head -1)
  kubectl -n "$KUBE_OBS" exec "$controller_pod" -- cat /amp/credential/credential > "$DIR/credential" || : > "$DIR/credential"
fi
check secrets-store-passwords yes "$(yes_no test "$(nonblank "$DIR/passwords")" -ge 4)"
check secrets-credential 1 "$(nonblank "$DIR/credential")"
check secrets-tokens yes "$(yes_no test "$(nonblank "$DIR/tokens")" -gt 0)"
cat "$DIR/passwords" "$DIR/credential" "$DIR/tokens" | sed '/^[[:space:]]*$/d' > "$DIR/secrets"
[ ! -s "$DIR/gateway.jwt" ] || cat "$DIR/gateway.jwt" >> "$DIR/secrets"
leaks="" unread=""
if [ "$KUBERNETES" = no ]; then
  if containers=$(docker ps -aq --filter "label=com.docker.compose.project=$PROJECT"); then
    for c in $containers; do
      name=$(docker inspect -f '{{index .Config.Labels "com.docker.compose.service"}}' "$c")
      logs_have_secret docker logs "$c"
    done
  else
    unread="$unread containers"
  fi
else
  for ns in "${KUBE_AMP%%/*}" "$KUBE_OBS"; do
    if ! pods=$(kubectl -n "$ns" get pods -o name); then unread="$unread $ns"; continue; fi
    for pod in $pods; do
      name="$ns/${pod#pod/}"
      logs_have_secret kubectl -n "$ns" logs "$pod" --all-containers
    done
  done
fi
rm -f "$DIR/logs" "$DIR/passwords" "$DIR/credential"
check logs-read "" "${unread# }"
check no-secret-in-logs "" "${leaks# }"

echo "== observability: $pass passed, $fail failed, $skipped skipped"
[ "$fail" -eq 0 ]
