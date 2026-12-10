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
# Run kubectl / helm / k3d against the installed cluster, whichever install mode was used.
# Usage: kube.sh <run-dir> kubectl get pods -A
#        kube.sh <run-dir> helm list -A
#        kube.sh <run-dir> --stop-toolbox
# Release mode: the host usually has no kubectl/helm/k3d, so the commands run inside a
# long-lived toolbox container made from the same amp-quick-start image (it bundles the
# pinned CLIs) with the kubeconfig merged from k3d. Source mode: host tools are used.
. "$(dirname "$0")/lib.sh"
RUN_DIR="$1"; shift; need_run_dir "$RUN_DIR"
MODE="$(in_get "$RUN_DIR" install.mode)"
CLUSTER="$(in_get "$RUN_DIR" install.cluster amp-local)"
IMAGE="$(in_get "$RUN_DIR" install.quickstart_image)"
TB=amp-e2e-toolbox

if [[ "${1:-}" == "--stop-toolbox" ]]; then docker rm -f "$TB" >/dev/null 2>&1; exit 0; fi

if [[ "$MODE" == "source" ]] || { command -v kubectl >/dev/null && kubectl config get-contexts "k3d-$CLUSTER" >/dev/null 2>&1; }; then
  kubectl config use-context "k3d-$CLUSTER" >/dev/null 2>&1 || true
  exec "$@"
fi

# Toolbox container for release mode.
if ! docker ps --format '{{.Names}}' | grep -qx "$TB"; then
  gid=$(docker run --rm --mount type=bind,source=/var/run/docker.sock,target=/var/run/docker.sock \
        --entrypoint stat "$IMAGE" -c '%g' /var/run/docker.sock)
  docker run -d --name "$TB" --group-add "$gid" -v /var/run/docker.sock:/var/run/docker.sock \
    --network=host --entrypoint sleep "$IMAGE" infinity >/dev/null
fi
# Merge the cluster's kubeconfig once it exists (a guided install runs here before the cluster is created).
docker exec "$TB" bash -lc "kubectl config get-contexts k3d-$CLUSTER >/dev/null 2>&1 || \
  k3d kubeconfig merge $CLUSTER --kubeconfig-switch-context >/dev/null 2>&1 || true"
quoted=$(printf '%q ' "$@")
exec docker exec -i "$TB" bash -lc "$quoted"
