#!/usr/bin/env bash
# Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
#
# Choreo Labs licenses this file to you under the Apache License,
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
# Host-side fixtures the cases need. Writes <run-dir>/fixtures/fixtures.json with the URLs to use.
# Usage: fixtures.sh <run-dir> up|down|status
#
#   webhook   local receiver :8765 (/ok /fail /flaky)            -> alerting cases
#   mcp       samples/insurance-support-agent/mcp-server :8001   -> MCP proxy upstream (needs PUBLIC url)
#   hotel     samples/hotel-booking-agent/services/hotel_api :9091 -> hotel-booking agent (5.3, N.11)
#
# Reachability rules (verified in code):
#  * MCP upstreams go through an SSRF guard that rejects loopback/private/host addresses, so the
#    local MCP server is only usable through a public tunnel (network.allow_public_tunnels: true).
#  * Quick-start (release) runs events with allowPrivateDestinations=false → webhook must be public
#    too; source (make setup) allows private destinations → http://host.docker.internal:8765 works.
#  * The hotel agent runs in the cluster → Hotel API needs a tunnel (or skip 5.3-hotel / N.11).
. "$(dirname "$0")/lib.sh"
RUN_DIR="$1"; ACT="${2:-status}"; need_run_dir "$RUN_DIR"
F="$RUN_DIR/fixtures"; mkdir -p "$F"
REF="$RUN_DIR/ref"
TUNNELS="$(in_get "$RUN_DIR" network.allow_public_tunnels false)"
MODE="$(in_get "$RUN_DIR" install.mode)"

start_bg() { # name, cmd...
  local name="$1"; shift
  nohup "$@" > "$F/$name.log" 2>&1 & echo $! > "$F/$name.pid"
}
venv() { # name, requirements
  [[ -x "$F/venv-$1/bin/python" ]] || { python3 -m venv "$F/venv-$1" && "$F/venv-$1/bin/pip" -q install -r "$2"; }
}

case "$ACT" in
  up)
    # 1. webhook receiver
    start_bg webhook python3 -I "$SCRIPTS/webhook-receiver.py" 8765 "$RUN_DIR/events.jsonl"
    # 2. insurance MCP server (only useful with a tunnel)
    upkey="$(python3 -I -c 'import secrets;print(secrets.token_hex(16))')"
    echo "$upkey" >> "$RUN_DIR/.secrets"; echo "$upkey" > "$F/mcp.upstream_key"; chmod 600 "$F/mcp.upstream_key"
    if [[ -f "$REF/samples/insurance-support-agent/mcp-server/server.py" ]]; then
      venv mcp "$REF/samples/insurance-support-agent/mcp-server/requirements.txt"
      (cd "$REF/samples/insurance-support-agent" && \
        start_bg mcp env INSURANCE_MCP_UPSTREAM_KEY="$upkey" "$F/venv-mcp/bin/python" mcp-server/server.py)
    fi
    # 3. Hotel API (needs the OpenAI key for policy embeddings)
    oai="$(in_get "$RUN_DIR" llm.openai_key)"
    if [[ -n "$oai" && -d "$REF/samples/hotel-booking-agent/services/hotel_api" ]]; then
      htok="$(python3 -I -c 'import secrets;print(secrets.token_hex(16))')"
      echo "$htok" >> "$RUN_DIR/.secrets"; echo "$htok" > "$F/hotel.token"; chmod 600 "$F/hotel.token"
      venv hotel "$REF/samples/hotel-booking-agent/services/hotel_api/requirements.txt"
      (cd "$REF/samples/hotel-booking-agent/services/hotel_api" && \
        start_bg hotel env OPENAI_API_KEY="$oai" HOTEL_API_TOKEN="$htok" "$F/venv-hotel/bin/python" -m uvicorn service:app --host 0.0.0.0 --port 9091)
    fi
    sleep 5
    # 4. tunnels
    if [[ "$TUNNELS" == "true" ]]; then
      "$SCRIPTS/tunnel.sh" "$RUN_DIR" start webhook 8765
      [[ -f "$F/mcp.pid" ]]   && "$SCRIPTS/tunnel.sh" "$RUN_DIR" start mcp 8001
      [[ -f "$F/hotel.pid" ]] && "$SCRIPTS/tunnel.sh" "$RUN_DIR" start hotel 9091
    fi
    "$0" "$RUN_DIR" status
    ;;
  status)
    python3 -I - "$F" "$MODE" "$(in_get "$RUN_DIR" alerts.webhook_url)" <<'PY'
import json, os, sys, urllib.request
F, mode, given_webhook = sys.argv[1], sys.argv[2], sys.argv[3]
def alive(n):
    p = os.path.join(F, n + ".pid")
    if not os.path.exists(p): return False
    try: os.kill(int(open(p).read()), 0); return True
    except Exception: return False
def turl(n):
    p = os.path.join(F, n + ".url")
    return open(p).read().strip() if os.path.exists(p) else None
out = {}
wh_public = turl("webhook")
out["webhook"] = {
  "running": alive("webhook"),
  # preferred order: user-given public URL, tunnel, private host URL (source mode only)
  "base_url": given_webhook or wh_public or ("http://host.docker.internal:8765" if mode == "source" else None),
}
out["mcp"] = {"running": alive("mcp"), "url": (turl("mcp") + "/mcp") if turl("mcp") else None,
              "header": "X-Insurance-Upstream-Key", "key_file": os.path.join(F, "mcp.upstream_key")}
out["hotel"] = {"running": alive("hotel"), "base_url": turl("hotel"), "token_file": os.path.join(F, "hotel.token")}
json.dump(out, open(os.path.join(F, "fixtures.json"), "w"), indent=2)
print(json.dumps(out, indent=2))
PY
    ;;
  down)
    "$SCRIPTS/tunnel.sh" "$RUN_DIR" stop-all || true
    for p in "$F"/*.pid; do [[ -f "$p" ]] && kill "$(cat "$p")" 2>/dev/null; rm -f "$p"; done
    echo "fixtures down"
    ;;
esac
