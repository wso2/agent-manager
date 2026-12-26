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
# Collect cluster diagnostics into <run-dir>/diag/<label>/ (secrets masked).
# Usage: diagnostics.sh <run-dir> [label] [namespace-filter-regex]
. "$(dirname "$0")/lib.sh"
RUN_DIR="$1"; LABEL="${2:-final}"; NSF="${3:-.}"; need_run_dir "$RUN_DIR"
OUT="$RUN_DIR/diag/$LABEL"; mkdir -p "$OUT"
K() { "$SCRIPTS/kube.sh" "$RUN_DIR" "$@"; }

K kubectl get pods -A -o wide          2>&1 | mask "$RUN_DIR" > "$OUT/pods.txt"
K kubectl get events -A --sort-by=.lastTimestamp 2>&1 | tail -400 | mask "$RUN_DIR" > "$OUT/events.txt"
K helm list -A                         2>&1 | mask "$RUN_DIR" > "$OUT/helm.txt"

# Logs of every pod that is not fully ready, or has restarted, in matching namespaces.
K kubectl get pods -A --no-headers 2>/dev/null | awk -v f="$NSF" '$1 ~ f {
  split($3,a,"/"); if ((a[1]!=a[2] && $4!="Completed") || $5+0>0) print $1" "$2 }' |
while read -r ns pod; do
  K kubectl logs -n "$ns" "$pod" --all-containers --tail=300 2>&1 | mask "$RUN_DIR" > "$OUT/log-$ns-$pod.txt"
  K kubectl logs -n "$ns" "$pod" --all-containers --previous --tail=200 2>/dev/null | mask "$RUN_DIR" > "$OUT/log-$ns-$pod.previous.txt" || true
  K kubectl describe pod -n "$ns" "$pod" 2>&1 | mask "$RUN_DIR" > "$OUT/describe-$ns-$pod.txt"
done

# Core services, always.
for d in amp-api amp-console; do
  K kubectl logs -n wso2-amp "deploy/$d" --tail=400 2>&1 | mask "$RUN_DIR" > "$OUT/log-wso2-amp-$d.txt" || true
done
if [[ "$(in_get "$RUN_DIR" install.mode)" == "source" && -d "$RUN_DIR/src" ]]; then
  (cd "$RUN_DIR/src" && docker compose -f deployments/docker-compose.yml logs --tail=400 2>&1) | mask "$RUN_DIR" > "$OUT/compose.txt" || true
fi
find "$OUT" -empty -delete
echo "diagnostics: $OUT ($(ls "$OUT" | wc -l | tr -d ' ') files)"
