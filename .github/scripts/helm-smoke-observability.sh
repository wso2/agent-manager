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

# helm-smoke-observability.sh — install the observability data plane's chart
# on k3d beside the amp chart, in a namespace of its own, and smoke-test it,
# twice.
#
# Installs the amp chart with the observability module on, its internal
# server serving a certificate from a test CA. Mints observability-controller's
# workload credential in the amp pod into a Secret in the data plane's
# namespace, then installs deployments/helm/amp-observability with its
# ci/default-values.yaml. Port-forwards the API, the collector and
# observability-controller, and runs deployments/compose/scripts/
# smoke-observability.sh --kubernetes: a span sent through the collector with
# an agent key and read back through observability-controller. Then runs helm
# upgrade on the data plane's chart, which must run the schema Job again and
# keep the Secrets its init Job wrote, and smokes again. With the evaluation
# runner on in the values, it also checks after the install and the upgrade
# that a runner asked observability-controller for work.
#
# Usage: helm-smoke-observability.sh [<amp chart> [<observability chart>]]
# (run from the repo root). The charts default to deployments/helm/amp and
# deployments/helm/amp-observability; the release passes its packaged ones.
#
# Settings: CLUSTER (k3d cluster, amp-obs-smoke; created unless it exists,
# deleted afterwards unless KEEP_CLUSTER=1), IMPORT_IMAGES (local images to
# import into the cluster, space-separated), OBS_VALUES (the data plane's
# values file, ci/default-values.yaml), and the local ends of the
# port-forwards: API_PORT (9000), OTLP_PORT (4318) and CONTROLLER_PORT (9098).
set -euo pipefail

CLUSTER="${CLUSTER:-amp-obs-smoke}"
AMP_NS=amp
AMP_RELEASE=amp
OBS_NS=observability
OBS_RELEASE=amp-observability
AMP_CHART="${1:-deployments/helm/amp}"
OBS_CHART="${2:-deployments/helm/amp-observability}"
OBS_VALUES="${OBS_VALUES:-deployments/helm/amp-observability/ci/default-values.yaml}"
# Helm's wait for each release, in seconds: both charts' init Jobs have the same deadline.
HELM_TIMEOUT=600
API_PORT="${API_PORT:-9000}"
OTLP_PORT="${OTLP_PORT:-4318}"
CONTROLLER_PORT="${CONTROLLER_PORT:-9098}"
SMOKE=deployments/compose/scripts/smoke-observability.sh
# The collector's gateway port, as gateways in the cluster reach it.
GATEWAY_OTLP="http://$OBS_RELEASE-collector.$OBS_NS.svc:4319"
CREDENTIAL=observability-controller-credential
for tool in k3d kubectl helm curl jq openssl; do
    command -v "$tool" >/dev/null || { echo "$tool is required" >&2; exit 2; }
done
[ -f "$SMOKE" ] || { echo "run from the repo root" >&2; exit 2; }

created=no
pf_pids=()
work="$(mktemp -d)"
stop_forwards() {
    local pid
    for pid in ${pf_pids[@]+"${pf_pids[@]}"}; do kill "$pid" 2>/dev/null || true; done
    pf_pids=()
}
cleanup() {
    rm -rf "$work"
    stop_forwards
    if [ "$created" = yes ] && [ "${KEEP_CLUSTER:-0}" != 1 ]; then
        k3d cluster delete "$CLUSTER" >/dev/null 2>&1 || true
    fi
}
trap cleanup EXIT

if ! k3d cluster get "$CLUSTER" >/dev/null 2>&1; then
    k3d cluster create "$CLUSTER" --no-lb --k3s-arg "--disable=traefik@server:0" --wait
    created=yes
fi
kubectl config use-context "k3d-$CLUSTER" >/dev/null
for image in ${IMPORT_IMAGES:-}; do
    k3d image import -c "$CLUSTER" "$image"
done
if [ -d "$AMP_CHART" ]; then
    helm dependency build "$AMP_CHART" >/dev/null
fi

# The module's URLs follow the port-forwards' local ends, which the smoke
# checks the module's setup against.
amp_args=(upgrade --install "$AMP_RELEASE" "$AMP_CHART" -n "$AMP_NS" --create-namespace
    -f deployments/helm/amp/ci/default-values.yaml
    --set "publicUrl=http://localhost:$API_PORT"
    --set internalTls.existingSecret=amp-int --set gateway.controlPlane.caSecret=amp-ca
    --set modules.observability.enabled=true
    --set "modules.observability.otlpEndpoint=http://localhost:$OTLP_PORT"
    --set "modules.observability.controllerUrl=http://localhost:$CONTROLLER_PORT"
    --set "modules.observability.gatewayOtlpEndpoint=$GATEWAY_OTLP"
    --wait --timeout "${HELM_TIMEOUT}s")
# The smoke reads spans back from the bundled ClickHouse, which is off by default.
obs_args=(upgrade --install "$OBS_RELEASE" "$OBS_CHART" -n "$OBS_NS" --create-namespace
    -f "$OBS_VALUES" --set clickhouse.bundled=true --wait --timeout "${HELM_TIMEOUT}s")

dump() {
    local ns pod
    if [ -s "$work/jobs-before-timeout" ]; then
        echo "== jobs a minute before helm's timeout" >&2
        cat "$work/jobs-before-timeout" >&2
    fi
    for ns in "$AMP_NS" "$OBS_NS"; do
        echo "== pods and jobs in $ns" >&2
        kubectl -n "$ns" get pods,jobs -o wide >&2 || true
        for pod in $(kubectl -n "$ns" get pods -o name 2>/dev/null); do
            echo "== $ns/$pod" >&2
            kubectl -n "$ns" logs "$pod" --all-containers --tail 80 >&2 || true
        done
    done
    echo "== events in $OBS_NS" >&2
    kubectl -n "$OBS_NS" get events --sort-by=.lastTimestamp >&2 || true
}

# jobs_state: each namespace's Jobs and their pods, described, with the pods' logs.
jobs_state() {
    local ns
    for ns in "$AMP_NS" "$OBS_NS"; do
        echo "== jobs in $ns"
        kubectl -n "$ns" get jobs,pods -o wide || true
        kubectl -n "$ns" describe jobs || true
        kubectl -n "$ns" logs -l job-name --all-containers --prefix --tail 80 || true
    done
}

# helm_release: helm with its arguments; a minute before the timeout it keeps jobs_state, as a hook Job's deadline removes its pod.
helm_release() {
    local watcher rc=0
    rm -f "$work/jobs-before-timeout"
    (sleep "$((HELM_TIMEOUT - 60))" && jobs_state >"$work/jobs-before-timeout" 2>&1) 2>/dev/null &
    watcher=$!
    helm "$@" || rc=$?
    pkill -P "$watcher" 2>/dev/null || true
    kill "$watcher" 2>/dev/null || true
    wait "$watcher" 2>/dev/null || true
    return "$rc"
}

# internal_tls: a test CA, and a certificate it signs for Agent Manager's
# internal server, as the Secrets amp-int (Agent Manager's) and amp-ca (the
# CA, in both namespaces: for the bundled gateway and observability-controller).
internal_tls() {
    local svc="$AMP_RELEASE" ns
    openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=helm-smoke CA" \
        -keyout "$work/ca.key" -out "$work/ca.crt" 2>/dev/null
    openssl req -newkey rsa:2048 -nodes -subj "/CN=$svc.$AMP_NS.svc" \
        -keyout "$work/tls.key" -out "$work/tls.csr" 2>/dev/null
    printf 'subjectAltName=DNS:%s,DNS:%s.%s,DNS:%s.%s.svc,DNS:%s.%s.svc.cluster.local,DNS:localhost\nextendedKeyUsage=serverAuth\n' \
        "$svc" "$svc" "$AMP_NS" "$svc" "$AMP_NS" "$svc" "$AMP_NS" >"$work/ext"
    openssl x509 -req -in "$work/tls.csr" -CA "$work/ca.crt" -CAkey "$work/ca.key" -CAcreateserial \
        -days 2 -extfile "$work/ext" -out "$work/tls.crt" 2>/dev/null
    for ns in "$AMP_NS" "$OBS_NS"; do
        kubectl create namespace "$ns" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
        kubectl -n "$ns" create secret generic amp-ca --from-file=ca.crt="$work/ca.crt" \
            --dry-run=client -o yaml | kubectl apply -f - >/dev/null
    done
    kubectl -n "$AMP_NS" create secret tls amp-int --cert="$work/tls.crt" --key="$work/tls.key" \
        --dry-run=client -o yaml | kubectl apply -f - >/dev/null
}

# credential: observability-controller's workload credential, minted once in the
# amp pod, as the README says, into a Secret in the data plane's namespace.
# The command's own output carries its audit record, so the credential is
# read from the file it writes.
credential() {
    kubectl -n "$OBS_NS" get secret "$CREDENTIAL" >/dev/null 2>&1 && return 0
    # shellcheck disable=SC2016 # expanded in the pod
    kubectl -n "$AMP_NS" exec "deploy/$AMP_RELEASE" -- sh -c 'f=/tmp/credential
        amp module credential observability observability-controller --out "$f" >/dev/null && cat "$f"
        s=$?; rm -f "$f"; exit $s' >"$work/credential"
    [ -s "$work/credential" ] || { echo "no credential from amp module credential" >&2; return 1; }
    kubectl -n "$OBS_NS" create secret generic "$CREDENTIAL" --from-file=credential="$work/credential" >/dev/null
    rm -f "$work/credential"
}

# forward NAMESPACE SERVICE LOCAL:REMOTE URL: a port-forward, waiting for URL
# to answer.
forward() {
    kubectl -n "$1" port-forward "svc/$2" "$3" >/dev/null 2>&1 &
    pf_pids+=($!)
    for _ in $(seq 30); do
        curl -s -o /dev/null "$4" && return 0
        sleep 1
    done
    echo "$2 did not answer on $4" >&2
    return 1
}
port_forwards() {
    stop_forwards
    forward "$AMP_NS" "$AMP_RELEASE" "$API_PORT:http" "http://localhost:$API_PORT/healthz" &&
        forward "$OBS_NS" "$OBS_RELEASE-collector" "$OTLP_PORT:otlp-http" "http://localhost:$OTLP_PORT/" &&
        forward "$OBS_NS" "$OBS_RELEASE-controller" "$CONTROLLER_PORT:http" "http://localhost:$CONTROLLER_PORT/healthz"
}

# migrated: the schema Job of the release's current revision completed.
migrated() {
    local rev
    rev="$(helm -n "$OBS_NS" status "$OBS_RELEASE" -o json | jq -r .version)"
    kubectl -n "$OBS_NS" wait --for=condition=complete "job/$OBS_RELEASE-migrate-$rev" --timeout 10m >/dev/null &&
        echo "PASS the schema Job of revision $rev completed"
}

smoke() {
    local password
    password="$(kubectl -n "$AMP_NS" get secret "$AMP_RELEASE-admin" -o jsonpath='{.data.password}' | base64 -d)"
    AMP_ADMIN_PASSWORD="$password" AMP_API_PORT="$API_PORT" AMP_OTLP_PORT="$OTLP_PORT" AMP_OBSERVABILITY_CONTROLLER_PORT="$CONTROLLER_PORT" \
        AMP_GATEWAY_OTLP_URL="$GATEWAY_OTLP" \
        KUBE_AMP="$AMP_NS/deploy/$AMP_RELEASE" KUBE_OBS="$OBS_NS" \
        KUBE_STORE="$OBS_NS/statefulset/$OBS_RELEASE-clickhouse" \
        bash "$SMOKE" --kubernetes
}

# runner_asked: with the evaluation runner on, a runner reached
# observability-controller's runner port with the runner token; prints the
# runner's own health, which says whether custom code can run.
runner_asked() {
    local runner="deploy/$OBS_RELEASE-runner"
    kubectl -n "$OBS_NS" get "$runner" >/dev/null 2>&1 || return 0
    for _ in $(seq 1 30); do
        if kubectl -n "$AMP_NS" exec "deploy/$AMP_RELEASE" -- amp module health observability 2>/dev/null |
            grep -q 'a runner asked for work'; then
            echo "PASS an evaluation runner asked observability-controller for work"
            kubectl -n "$OBS_NS" exec "$runner" -- python -c \
                "import urllib.request; print(urllib.request.urlopen('http://127.0.0.1:8080/healthz', timeout=5).read().decode())"
            return 0
        fi
        sleep 5
    done
    echo "FAIL no evaluation runner asked for work within 150 seconds" >&2
    return 1
}

# secrets_state: each Secret the init Job writes, with its uid and data.
secrets_state() {
    local s
    for s in controller-files migrate-files store-files collector-files runner-files signing-key; do
        kubectl -n "$OBS_NS" get secret "$OBS_RELEASE-$s" -o json |
            jq -r '"\(.metadata.name) \(.metadata.uid) \(.data | tostring | @base64)"'
    done
}

echo "== helm install amp, with the observability module on"
internal_tls
helm_release "${amp_args[@]}" || { dump; exit 1; }
credential || { dump; exit 1; }

echo "== helm install the observability data plane"
helm_release "${obs_args[@]}" || { dump; exit 1; }
migrated || { dump; exit 1; }
port_forwards || { dump; exit 1; }
smoke || { dump; exit 1; }
runner_asked || { dump; exit 1; }
before="$(secrets_state)"

echo "== helm upgrade the observability data plane"
helm_release "${obs_args[@]}" || { dump; exit 1; }
migrated || { dump; exit 1; }
after="$(secrets_state)"
if [ "$before" != "$after" ]; then
    echo "FAIL the upgrade changed the Secrets" >&2
    diff <(echo "$before" | cut -d' ' -f1-2) <(echo "$after" | cut -d' ' -f1-2) >&2 || true
    exit 1
fi
echo "PASS the upgrade kept the Secrets ($(echo "$after" | wc -l | tr -d ' ') unchanged)"
port_forwards || { dump; exit 1; }
smoke || { dump; exit 1; }
runner_asked || { dump; exit 1; }
echo "== observability helm smoke: install and upgrade passed"
