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
# Readiness check for either install topology. Exit 0 only if everything required is up.
# Usage: health.sh <run-dir> [--wait <seconds>]
. "$(dirname "$0")/lib.sh"
RUN_DIR="$1"; shift; need_run_dir "$RUN_DIR"
WAIT=0; [[ "${1:-}" == "--wait" ]] && WAIT="${2:-600}"
API="$(in_get "$RUN_DIR" urls.api)"
CONSOLE="$(in_get "$RUN_DIR" urls.console)"
IDP="$(in_get "$RUN_DIR" urls.idp)"
OBS="$(in_get "$RUN_DIR" urls.observer)"

check() {
  local ok=0
  printf '%-28s' "api /healthz";       curl -sf -m 10 "$API/healthz" >/dev/null && echo OK || { echo FAIL; ok=1; }
  printf '%-28s' "console";            curl -sf -m 10 -o /dev/null "$CONSOLE" && echo OK || { echo FAIL; ok=1; }
  printf '%-28s' "idp openid-config";  curl -sf -m 10 "$IDP/.well-known/openid-configuration" | grep -q '"issuer"' && echo OK || { echo FAIL; ok=1; }
  if [[ -n "$OBS" ]]; then
    printf '%-28s' "observer /health (soft)"; curl -sf -m 10 "$OBS/health" >/dev/null && echo OK || echo "WARN (observability cases may fail)"
  fi
  # Source mode runs the API in docker compose, not in the wso2-amp namespace.
  [[ "$(in_get "$RUN_DIR" install.mode)" == "source" ]] && return $ok
  printf '%-28s' "wso2-amp pods ready"
  if "$SCRIPTS/kube.sh" "$RUN_DIR" kubectl get pods -n wso2-amp --no-headers 2>/dev/null \
      | awk '{split($2,a,"/"); if (a[1]!=a[2] && $3!="Completed") bad=1} END {exit bad}'; then echo OK; else echo FAIL; ok=1; fi
  return $ok
}

deadline=$(( $(date +%s) + WAIT ))
until check; do
  [[ $(date +%s) -ge $deadline ]] && { echo "health: NOT READY"; exit 1; }
  echo "…retrying in 20s"; sleep 20
done
echo "health: READY"
