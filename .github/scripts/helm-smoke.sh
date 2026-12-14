#!/usr/bin/env bash
# helm-smoke.sh — install the Helm chart on k3d and smoke-test it, twice.
#
# Installs the chart with deployments/helm/amp/ci/default-values.yaml,
# port-forwards the API and the internal server, and runs
# deployments/compose/scripts/smoke.sh amp against them with the admin
# password from the <release>-admin Secret. Then runs helm upgrade with the
# same values and smokes again: the upgrade must keep the Secrets the init Job
# and the gateway chart's hook wrote (the gateway's registration token and
# encryption key above all) as they were.
#
# Usage: helm-smoke.sh <chart> [<version>] [-- <helm args>...]   (run from the repo root)
#   <chart>     a chart folder (deployments/helm/amp) or an OCI reference
#   <version>   the chart version, for an OCI reference
#   helm args   added to install and upgrade, e.g. --set image.tag=dev
#
# Settings: CLUSTER (k3d cluster, amp-helm-smoke; created unless it exists,
# deleted afterwards unless KEEP_CLUSTER=1), NAMESPACE (amp), RELEASE (amp),
# IMPORT_IMAGES (local images to import into the cluster, space-separated),
# SMOKE_ARGS (passed to smoke.sh, e.g. --no-console), API_PORT (9000) and
# INTERNAL_PORT (9243), the local ends of the port-forwards.
set -euo pipefail

CHART="${1:?usage: helm-smoke.sh <chart> [<version>] [-- <helm args>...]}"
shift
VERSION=""
if [ $# -gt 0 ] && [ "$1" != "--" ]; then
    VERSION="$1"
    shift
fi
[ "${1:-}" = "--" ] && shift
EXTRA=("$@")

CLUSTER="${CLUSTER:-amp-helm-smoke}"
NAMESPACE="${NAMESPACE:-amp}"
RELEASE="${RELEASE:-amp}"
API_PORT="${API_PORT:-9000}"
INTERNAL_PORT="${INTERNAL_PORT:-9243}"
VALUES="deployments/helm/amp/ci/default-values.yaml"
# The bundled gateway's names, as its chart makes them.
case "$RELEASE" in *gateway*) GATEWAY="$RELEASE" ;; *) GATEWAY="$RELEASE-gateway" ;; esac
SMOKE="deployments/compose/scripts/smoke.sh"
for tool in k3d kubectl helm curl jq; do
    command -v "$tool" >/dev/null || { echo "$tool is required" >&2; exit 2; }
done
[ -f "$SMOKE" ] || { echo "run from the repo root" >&2; exit 2; }

created=no
pf_pid=""
cleanup() {
    [ -n "$pf_pid" ] && kill "$pf_pid" 2>/dev/null || true
    if [ "$created" = yes ] && [ "${KEEP_CLUSTER:-0}" != 1 ]; then
        k3d cluster delete "$CLUSTER" >/dev/null 2>&1 || true
    fi
}
trap cleanup EXIT

if ! k3d cluster get "$CLUSTER" >/dev/null 2>&1; then
    # No ingress controller or load balancer: the smoke reaches the platform
    # through port-forwards.
    k3d cluster create "$CLUSTER" --no-lb --k3s-arg "--disable=traefik@server:0" --wait
    created=yes
fi
kubectl config use-context "k3d-$CLUSTER" >/dev/null
# One at a time: an image saved with more than one platform fails the whole
# import.
for image in ${IMPORT_IMAGES:-}; do
    k3d image import -c "$CLUSTER" "$image"
done
if [ -d "$CHART" ]; then
    helm dependency build "$CHART" >/dev/null
fi

# The URLs follow the port-forwards' local ends, which smoke.sh checks the
# console's settings against; ci/default-values.yaml has the defaults.
helm_args=(upgrade --install "$RELEASE" "$CHART" -n "$NAMESPACE" --create-namespace
    -f "$VALUES" --set "publicUrl=http://localhost:$API_PORT" --set "internalUrl=https://localhost:$INTERNAL_PORT"
    --wait --timeout 10m)
[ -n "$VERSION" ] && helm_args+=(--version "$VERSION")
helm_args+=(${EXTRA[@]+"${EXTRA[@]}"})

dump() {
    echo "== pods" >&2
    kubectl -n "$NAMESPACE" get pods -o wide >&2 || true
    for pod in $(kubectl -n "$NAMESPACE" get pods -o name 2>/dev/null); do
        echo "== $pod" >&2
        kubectl -n "$NAMESPACE" logs "$pod" --all-containers --tail 80 >&2 || true
    done
}

# port_forward: the API and the internal server on localhost, for smoke.sh.
port_forward() {
    [ -n "$pf_pid" ] && kill "$pf_pid" 2>/dev/null || true
    kubectl -n "$NAMESPACE" port-forward "svc/$RELEASE" "$API_PORT:http" "$INTERNAL_PORT:internal" >/dev/null 2>&1 &
    pf_pid=$!
    for _ in $(seq 30); do
        curl -fs -o /dev/null "http://localhost:$API_PORT/healthz" && return 0
        sleep 1
    done
    echo "the API did not answer on localhost:$API_PORT" >&2
    return 1
}

smoke() {
    local password vhost host port
    password="$(kubectl -n "$NAMESPACE" get secret "$RELEASE-admin" -o jsonpath='{.data.password}' | base64 -d)"
    # The vhost amp registers the bundled gateway at, as smoke.sh builds it.
    vhost="$(kubectl -n "$NAMESPACE" get configmap "$RELEASE-config" -o jsonpath='{.data.amp\.yaml}' |
        sed -n 's/^ *default_gateway_vhost: *//p')"
    host="${vhost#http://}"
    port="${host##*:}"
    host="${host%:*}"
    # shellcheck disable=SC2086
    AMP_ADMIN_PASSWORD="$password" AMP_API_PORT="$API_PORT" AMP_INTERNAL_PORT="$INTERNAL_PORT" \
        GATEWAY_HOST="$host" GATEWAY_PORT="$port" bash "$SMOKE" amp ${SMOKE_ARGS:-}
}

# secrets_state: each Secret the init Job and the gateway's hook write, with
# its uid, version and data.
secrets_state() {
    kubectl -n "$NAMESPACE" get secret "$RELEASE-secrets" "$RELEASE-admin" "$RELEASE-gateway-token" \
        "$GATEWAY-encryption-key" "$GATEWAY-listener-tls" -o json |
        jq -r '.items[] | "\(.metadata.name) \(.metadata.uid) \(.metadata.resourceVersion) \(.data | tostring | @base64)"'
}

echo "== helm install"
helm "${helm_args[@]}" || { dump; exit 1; }
port_forward || { dump; exit 1; }
smoke || { dump; exit 1; }
before="$(secrets_state)"

echo "== helm upgrade"
helm "${helm_args[@]}" || { dump; exit 1; }
kubectl -n "$NAMESPACE" rollout status "deployment/$RELEASE" --timeout 5m
port_forward || { dump; exit 1; }
smoke || { dump; exit 1; }
after="$(secrets_state)"
if [ "$before" != "$after" ]; then
    echo "FAIL the upgrade changed the Secrets" >&2
    diff <(echo "$before" | cut -d' ' -f1-3) <(echo "$after" | cut -d' ' -f1-3) >&2 || true
    exit 1
fi
echo "PASS the upgrade kept the Secrets ($(echo "$after" | wc -l | tr -d ' ') unchanged)"
echo "== helm smoke: install and upgrade passed"
