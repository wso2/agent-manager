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

# smoke-gateway-standalone.sh — runs gateway-standalone/ against a running
# Compose stack (`make up`) and checks that the gateway connects.
#
#   scripts/smoke-gateway-standalone.sh [<bundle folder>]
#
# Registers a gateway of its own (docker-remote-<time>-<pid>) through the API, mints its token, and
# starts a copy of gateway-standalone/ (from the bundle folder given, by
# default the deployments/compose beside this script) as its own Compose
# project, reaching the stack through this machine's published ports. The
# gateway must show as ACTIVE within 60 seconds. Then it removes that project
# and the gateway.
#
# Settings: the environment, else .env next to the compose files (as
# smoke.sh reads them): AMP_API_PORT (9000), AMP_INTERNAL_PORT (9243). The
# gateway listens on STANDALONE_GATEWAY_PORT (19180); SMOKE_WORK_DIR is where
# its copy goes (a temporary folder). The admin password as
# smoke.sh finds it. Exits non-zero if the gateway does not connect.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
SRC="${1:-$SCRIPT_DIR/..}"
SRC="$(cd "$SRC" && pwd)"
[ -d "$SRC/gateway-standalone" ] && [ -d "$SRC/gateway" ] ||
	{ echo "$SRC has no gateway-standalone/ and gateway/" >&2; exit 2; }
for tool in curl jq docker; do
	command -v "$tool" >/dev/null || { echo "$tool is required" >&2; exit 2; }
done

ENV_FILE="$SCRIPT_DIR/../.env"
setting() { # NAME DEFAULT: the environment, else .env, else DEFAULT
	local v="${!1:-}"
	if [ -z "$v" ] && [ -f "$ENV_FILE" ]; then
		v=$(grep -E "^$1=" "$ENV_FILE" | tail -1 | cut -d= -f2-)
	fi
	printf '%s' "${v:-$2}"
}
API="http://localhost:$(setting AMP_API_PORT 9000)"
INTERNAL_PORT="$(setting AMP_INTERNAL_PORT 9243)"
API_PORT="$(setting AMP_API_PORT 9000)"
# A name of its own each run, so the cleanup never removes a gateway it did not create.
NAME="docker-remote-$(date +%s)-$$"
# Its own Compose project too, so two runs never share containers or volumes.
PROJECT="$NAME"
registered=

PASSWORD="${AMP_ADMIN_PASSWORD:-}"
if [ -z "$PASSWORD" ]; then
	for project in $(setting COMPOSE_PROJECT_NAME "") amp; do
		api=$(docker ps -q --filter "label=com.docker.compose.project=$project" \
			--filter "label=com.docker.compose.service=amp-api" | head -1)
		[ -n "$api" ] && PASSWORD=$(docker exec "$api" amp secret show admin-password 2>/dev/null ||
			docker exec "$api" cat /var/lib/agent-manager/secrets/admin-password 2>/dev/null)
		[ -n "$PASSWORD" ] && break
	done
fi
[ -n "$PASSWORD" ] || { echo "AMP_ADMIN_PASSWORD is not set and the generated one could not be read" >&2; exit 2; }
TOKEN=$(jq -n --arg p "$PASSWORD" '{username: "admin", password: $p}' |
	curl -fsS -X POST "$API/auth/login" -H 'Content-Type: application/json' -d @- | jq -r .access_token)
A=(-H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json')

# The copy is bind-mounted, so it must be where Docker can see it: on macOS
# with Colima, under your home folder (SMOKE_WORK_DIR, a parent folder).
work="$(mktemp -d "${SMOKE_WORK_DIR:-${TMPDIR:-/tmp}}/gateway-standalone-smoke.XXXXXX")"
cleanup() {
	(cd "$work/bundle/gateway-standalone" 2>/dev/null && docker compose -p "$PROJECT" down -v >/dev/null 2>&1) || true
	if [ -n "$registered" ]; then
		curl -s -o /dev/null -X DELETE "${A[@]}" "$API/api/v1/gateways/$NAME" || true
	fi
	rm -rf "$work"
}
trap cleanup EXIT

code=$(jq -n --arg n "$NAME" --arg e "http://localhost:$(setting STANDALONE_GATEWAY_PORT 19180)" \
	'{apiVersion: "ai-control-plane.choreolabs.com/v1", kind: "Gateway", metadata: {name: $n}, spec: {displayName: $n, endpoint: $e}}' |
	curl -s -o /dev/null -w '%{http_code}' -X POST "${A[@]}" "$API/api/v1/gateways" -d @-)
[ "$code" = 201 ] || { echo "FAIL registering gateway $NAME: HTTP $code" >&2; exit 1; }
registered=yes
GW_TOKEN=$(curl -fsS -X POST "${A[@]}" "$API/api/v1/gateways/$NAME/tokens" -d '{}' | jq -r .token)
[ -n "$GW_TOKEN" ] && [ "$GW_TOKEN" != null ] || { echo "FAIL no token for gateway $NAME" >&2; exit 1; }

# The folder as a bundle ships it: gateway-standalone/ beside gateway/.
mkdir -p "$work/bundle"
cp -R "$SRC/gateway" "$SRC/gateway-standalone" "$work/bundle/"
cd "$work/bundle/gateway-standalone"
# The stack's self-signed internal certificate names localhost only.
cat >.env <<EOF
GATEWAY_CONTROLPLANE_URL=https://host.docker.internal:$INTERNAL_PORT
GATEWAY_TOKEN=$GW_TOKEN
GATEWAY_AMP_JWKS_URL=http://host.docker.internal:$API_PORT/auth/external/jwks.json
GATEWAY_HOST=localhost
GATEWAY_PORT=$(setting STANDALONE_GATEWAY_PORT 19180)
GATEWAY_CONTROLPLANE_INSECURE=true
EOF
# host.docker.internal on Linux too.
cat >docker-compose.override.yml <<'EOF'
services:
  gateway-controller:
    extra_hosts: ["host.docker.internal:host-gateway"]
  gateway-runtime:
    extra_hosts: ["host.docker.internal:host-gateway"]
EOF
docker compose -p "$PROJECT" up -d --wait || {
	docker compose -p "$PROJECT" logs --tail 80 >&2
	exit 1
}

state=none
for _ in $(seq 30); do
	state=$(curl -fsS "${A[@]}" "$API/api/v1/gateways" |
		jq -r --arg n "$NAME" '[.list[]? | select(.metadata.name == $n) | .status.state] | first // "none"')
	[ "$state" = ACTIVE ] && break
	sleep 2
done
if [ "$state" != ACTIVE ]; then
	echo "FAIL gateway $NAME is $state, not ACTIVE" >&2
	docker compose -p "$PROJECT" logs --tail 80 >&2
	exit 1
fi
echo "PASS the standalone gateway $NAME is ACTIVE"
