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
# Colima profile control.
# Usage:
#   colima.sh running-others <profile>          -> names of OTHER running profiles, one per line
#   colima.sh exists <profile>                  -> exit 0 if the profile exists
#   colima.sh stop <profile>                    -> stop (reversible)
#   colima.sh delete <profile>                  -> delete (only when the inputs/user said so)
#   colima.sh start <profile> <cpu> <mem_gb> <disk_gb>
#       Uses the flags the Agent Manager docs give: vz, rosetta, network-address.
#   colima.sh use <profile>                     -> switch docker context to the profile
#   colima.sh ports-free                        -> exit 1 and list holders if install ports are taken
. "$(dirname "$0")/lib.sh"
cmd="${1:-}"; shift || true

case "$cmd" in
  running-others)
    colima list -j 2>/dev/null | python3 -I -c '
import sys,json
me=sys.argv[1]
for l in sys.stdin:
    l=l.strip()
    if not l: continue
    p=json.loads(l)
    if p.get("status")=="Running" and p.get("name")!=me: print(p["name"])' "$1"
    ;;
  exists)
    colima list -j 2>/dev/null | grep -q "\"name\":\"$1\""
    ;;
  stop)
    colima stop --profile "$1"
    ;;
  delete)
    colima delete --profile "$1" --force
    ;;
  start)
    prof="$1"; cpu="${2:-8}"; mem="${3:-14}"; disk="${4:-80}"
    args=(start --profile "$prof" --cpu "$cpu" --memory "$mem" --disk "$disk" --vm-type vz --network-address)
    [[ "$(uname -m)" == "arm64" ]] && args+=(--vz-rosetta)
    colima "${args[@]}"
    docker context use "colima-$prof" >/dev/null
    docker info --format 'docker ok: {{.Name}} {{.NCPU}}cpu {{.MemTotal}}'
    ;;
  use)
    docker context use "colima-$1" >/dev/null && docker context show
    ;;
  ports-free)
    busy=0
    for p in 3000 6550 8080 8443 9000 10082 11080 11082 11085 19080 19443; do
      who=$(lsof -nP -iTCP:"$p" -sTCP:LISTEN 2>/dev/null | awk 'NR==2 {print $1"/"$2}')
      [[ -n "$who" ]] && { echo "port $p held by $who"; busy=1; }
    done
    exit $busy
    ;;
  *) die "unknown command: $cmd" ;;
esac
