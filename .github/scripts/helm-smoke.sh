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
# With REMOTE_GATEWAY=1 (the default) Agent Manager's internal server gets a
# certificate from a test CA (internalTls), the bundled gateway verifies it,
# and two more gateways, gw-a and gw-b, run from the same chart in mode gateway
# in another namespace, with tokens minted through the API: each must connect over
# verified TLS, before and after an upgrade that keeps their Secrets.
#
# Settings: CLUSTER (k3d cluster, amp-helm-smoke; created unless it exists,
# deleted afterwards unless KEEP_CLUSTER=1), NAMESPACE (amp), RELEASE (amp),
# GATEWAY_NAMESPACE (gw), EXTRA_GATEWAY_ARGS (more helm args for the remote
# gateways),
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
# Helm's wait for the release, in seconds: the chart's amp-init Job has the same deadline.
HELM_TIMEOUT=600
# The bundled gateway's base name, read from its controller Deployment once
# installed (a long release name or gateway.fullnameOverride changes it).
GATEWAY=""
SMOKE="deployments/compose/scripts/smoke.sh"
REMOTE_GATEWAY="${REMOTE_GATEWAY:-1}"
GATEWAY_NAMESPACE="${GATEWAY_NAMESPACE:-gw}"
REMOTES=(gw-a gw-b)
for tool in k3d kubectl helm curl jq openssl; do
    command -v "$tool" >/dev/null || { echo "$tool is required" >&2; exit 2; }
done
[ -f "$SMOKE" ] || { echo "run from the repo root" >&2; exit 2; }

created=no
pf_pid=""
certs="$(mktemp -d)"
cleanup() {
    rm -rf "$certs"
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
    --wait --timeout "${HELM_TIMEOUT}s")
[ -n "$VERSION" ] && helm_args+=(--version "$VERSION")
if [ "$REMOTE_GATEWAY" = 1 ]; then
    # Agent Manager serves the test CA's certificate; the bundled gateway
    # verifies it with the CA.
    helm_args+=(--set internalTls.existingSecret=amp-int --set gateway.controlPlane.caSecret=amp-ca)
fi
helm_args+=(${EXTRA[@]+"${EXTRA[@]}"})

dump() {
    local ns pod
    if [ -s "$certs/jobs-before-timeout" ]; then
        echo "== jobs a minute before helm gave up" >&2
        cat "$certs/jobs-before-timeout" >&2
    fi
    for ns in "$NAMESPACE" "$GATEWAY_NAMESPACE"; do
        echo "== pods and jobs in $ns" >&2
        kubectl -n "$ns" get pods,jobs -o wide >&2 || true
        kubectl -n "$ns" describe jobs >&2 || true
        for pod in $(kubectl -n "$ns" get pods -o name 2>/dev/null); do
            echo "== $ns/$pod" >&2
            kubectl -n "$ns" logs "$pod" --all-containers --tail 80 >&2 || true
        done
        echo "== events in $ns" >&2
        kubectl -n "$ns" get events --sort-by=.lastTimestamp >&2 || true
    done
}
# jobs_state: each namespace's Jobs and their pods, described, with the pods' logs.
jobs_state() {
    local ns
    for ns in "$NAMESPACE" "$GATEWAY_NAMESPACE"; do
        echo "== jobs in $ns"
        kubectl -n "$ns" get jobs,pods -o wide || true
        kubectl -n "$ns" describe jobs || true
        kubectl -n "$ns" describe pods -l job-name || true
        kubectl -n "$ns" logs -l job-name --all-containers --prefix --tail 80 || true
    done
}
# helm_release: helm with helm_args. A minute before its timeout it keeps
# jobs_state for dump, because a hook Job's deadline removes its pod first.
helm_release() {
    local watcher rc=0
    rm -f "$certs/jobs-before-timeout"
    (sleep "$((HELM_TIMEOUT - 60))" && jobs_state >"$certs/jobs-before-timeout" 2>&1) 2>/dev/null &
    watcher=$!
    helm "${helm_args[@]}" || rc=$?
    pkill -P "$watcher" 2>/dev/null || true
    kill "$watcher" 2>/dev/null || true
    wait "$watcher" 2>/dev/null || true
    return "$rc"
}

# internal_tls: a test CA, and a certificate it signs for the internal
# server's in-cluster names, as the Secrets amp-int (Agent Manager's) and
# amp-ca (the CA, in both namespaces, for the gateways).
internal_tls() {
    local svc="$RELEASE" ns
    openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=helm-smoke CA" \
        -keyout "$certs/ca.key" -out "$certs/ca.crt" 2>/dev/null
    openssl req -newkey rsa:2048 -nodes -subj "/CN=$svc.$NAMESPACE.svc" \
        -keyout "$certs/tls.key" -out "$certs/tls.csr" 2>/dev/null
    printf 'subjectAltName=DNS:%s,DNS:%s.%s,DNS:%s.%s.svc,DNS:%s.%s.svc.cluster.local,DNS:localhost\nextendedKeyUsage=serverAuth\n' \
        "$svc" "$svc" "$NAMESPACE" "$svc" "$NAMESPACE" "$svc" "$NAMESPACE" >"$certs/ext"
    openssl x509 -req -in "$certs/tls.csr" -CA "$certs/ca.crt" -CAkey "$certs/ca.key" -CAcreateserial \
        -days 2 -extfile "$certs/ext" -out "$certs/tls.crt" 2>/dev/null
    for ns in "$NAMESPACE" "$GATEWAY_NAMESPACE"; do
        kubectl create namespace "$ns" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
        kubectl -n "$ns" create secret generic amp-ca --from-file=ca.crt="$certs/ca.crt" \
            --dry-run=client -o yaml | kubectl apply -f - >/dev/null
    done
    kubectl -n "$NAMESPACE" create secret tls amp-int --cert="$certs/tls.crt" --key="$certs/tls.key" \
        --dry-run=client -o yaml | kubectl apply -f - >/dev/null
}

# api_token: an admin token for the API on its port-forward.
api_token() {
    local password
    password="$(kubectl -n "$NAMESPACE" get secret "$RELEASE-admin" -o jsonpath='{.data.password}' | base64 -d)"
    jq -n --arg p "$password" '{username: "admin", password: $p}' |
        curl -fsS -X POST "http://localhost:$API_PORT/auth/login" -H 'Content-Type: application/json' -d @- |
        jq -r .access_token
}

# remote_gateways: registers gw-a and gw-b (once), mints each a token into a
# Secret in GATEWAY_NAMESPACE (on install only), and installs or upgrades
# them from the chart in mode gateway, trusting Agent Manager's test CA.
remote_gateways() {
    local token gw code
    token="$(api_token)"
    for gw in "${REMOTES[@]}"; do
        if ! kubectl -n "$GATEWAY_NAMESPACE" get secret "$gw-token" >/dev/null 2>&1; then
            code="$(jq -n --arg n "$gw" --arg e "http://$gw-gateway-runtime.$GATEWAY_NAMESPACE.svc:8080" \
                '{apiVersion: "ai-control-plane.choreolabs.com/v1", kind: "Gateway", metadata: {name: $n}, spec: {displayName: $n, endpoint: $e}}' |
                curl -s -o /dev/null -w '%{http_code}' -X POST "http://localhost:$API_PORT/api/v2/gateways" \
                    -H "Authorization: Bearer $token" -H 'Content-Type: application/json' -d @-)"
            case "$code" in 201 | 409) ;; *) echo "registering gateway $gw: HTTP $code" >&2; return 1 ;; esac
            curl -fsS -X POST "http://localhost:$API_PORT/api/v2/gateways/$gw/tokens" \
                -H "Authorization: Bearer $token" -H 'Content-Type: application/json' -d '{}' |
                jq -r .token >"$certs/$gw-token"
            [ -s "$certs/$gw-token" ] || { echo "no token for gateway $gw" >&2; return 1; }
            kubectl -n "$GATEWAY_NAMESPACE" create secret generic "$gw-token" --from-file=token="$certs/$gw-token" >/dev/null
        fi
        # shellcheck disable=SC2086 # EXTRA_GATEWAY_ARGS is a list of arguments
        helm upgrade --install "$gw" "$CHART" -n "$GATEWAY_NAMESPACE" ${VERSION:+--version "$VERSION"} \
            --set mode=gateway \
            --set "gateway.controlPlane.url=https://$RELEASE.$NAMESPACE.svc:9243" \
            --set "gateway.controlPlane.token.existingSecret=$gw-token" \
            --set gateway.controlPlane.caSecret=amp-ca \
            --set "gateway.amp.jwksUrl=http://$RELEASE.$NAMESPACE.svc:8080/auth/external/jwks.json" \
            --set "gateway.listener.host=$gw-gateway-runtime.$GATEWAY_NAMESPACE.svc" \
            ${EXTRA_GATEWAY_ARGS:-} --wait --timeout 5m
    done
}

# remotes_active <seconds>: each remote gateway shows as ACTIVE in the API
# within that time, and verifies Agent Manager's certificate. After an upgrade
# restarts Agent Manager, the gateways reconnect with backoff, and Agent
# Manager limits how often one gateway may connect, so that takes longer.
remotes_active() {
    local token gw state toml code
    token="$(api_token)"
    for gw in "${REMOTES[@]}"; do
        state=""
        for _ in $(seq $(($1 / 2))); do
            state="$(curl -fsS "http://localhost:$API_PORT/api/v2/gateways" -H "Authorization: Bearer $token" |
                jq -r --arg n "$gw" '[.list[]? | select(.metadata.name == $n) | .status.state] | first // "none"')"
            [ "$state" = ACTIVE ] && break
            sleep 2
        done
        if [ "$state" != ACTIVE ]; then
            echo "FAIL gateway $gw is $state, not ACTIVE" >&2
            return 1
        fi
        toml="$(kubectl -n "$GATEWAY_NAMESPACE" get configmap "$gw-gateway-config" -o jsonpath='{.data.config\.toml}')"
        # [controller.controlplane]'s own setting, and every key set fetch.
        if [ "$(awk '/^ *\[/{s=($0 ~ /^ *\[controller\.controlplane\]$/)} s && /^ *insecure_skip_verify = /{print $3}' <<<"$toml")" != false ] ||
            grep -q 'skipTlsVerify = true' <<<"$toml"; then
            echo "FAIL gateway $gw does not verify Agent Manager's certificate" >&2
            return 1
        fi
        echo "PASS gateway $gw is ACTIVE over verified TLS"
        # Its runtime answers a request (an unknown route: the router's 404).
        code="$(kubectl -n "$GATEWAY_NAMESPACE" run "probe-$gw" --rm -i --restart=Never --quiet \
            --image=docker.io/alpine/k8s:1.33.4 --command -- \
            curl -s -o /dev/null -w '%{http_code}' "http://$gw-gateway-runtime:8080/helm-smoke-unknown" 2>/dev/null || true)"
        # kubectl run -i may print the pod's output twice: the first status counts.
        code="${code:0:3}"
        case "$code" in
            [1-5][0-9][0-9]) echo "PASS gateway $gw serves requests (HTTP $code)" ;;
            *) echo "FAIL gateway $gw's runtime did not answer: '$code'" >&2; return 1 ;;
        esac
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

# secrets_state: each Secret the init Job and the gateways' hooks write, with
# its uid, version and data.
secrets_state() {
    local gw
    [ -n "$GATEWAY" ] || GATEWAY="$(kubectl -n "$NAMESPACE" get deployment \
        -l "app.kubernetes.io/instance=$RELEASE,app.kubernetes.io/component=controller" \
        -o jsonpath='{.items[0].metadata.name}')"
    GATEWAY="${GATEWAY%-controller}"
    kubectl -n "$NAMESPACE" get secret "$RELEASE-secrets" "$RELEASE-admin" "$RELEASE-gateway-token" \
        "$GATEWAY-encryption-key" "$GATEWAY-listener-tls" -o json |
        jq -r '.items[] | "\(.metadata.name) \(.metadata.uid) \(.metadata.resourceVersion) \(.data | tostring | @base64)"'
    if [ "$REMOTE_GATEWAY" = 1 ]; then
        for gw in "${REMOTES[@]}"; do
            kubectl -n "$GATEWAY_NAMESPACE" get secret "$gw-gateway-encryption-key" "$gw-gateway-listener-tls" -o json |
                jq -r '.items[] | "\(.metadata.namespace)/\(.metadata.name) \(.metadata.uid) \(.metadata.resourceVersion) \(.data | tostring | @base64)"'
        done
    fi
}

echo "== helm install"
if [ "$REMOTE_GATEWAY" = 1 ]; then internal_tls; fi
helm_release || { dump; exit 1; }
port_forward || { dump; exit 1; }
smoke || { dump; exit 1; }
if [ "$REMOTE_GATEWAY" = 1 ]; then
    echo "== remote gateways"
    remote_gateways || { dump; exit 1; }
    remotes_active 60 || { dump; exit 1; }
fi
before="$(secrets_state)"

echo "== helm upgrade"
helm_release || { dump; exit 1; }
kubectl -n "$NAMESPACE" rollout status "deployment/$RELEASE" --timeout 5m
port_forward || { dump; exit 1; }
smoke || { dump; exit 1; }
if [ "$REMOTE_GATEWAY" = 1 ]; then
    remote_gateways || { dump; exit 1; }
    remotes_active 300 || { dump; exit 1; }
fi
after="$(secrets_state)"
if [ "$before" != "$after" ]; then
    echo "FAIL the upgrade changed the Secrets" >&2
    diff <(echo "$before" | cut -d' ' -f1-3) <(echo "$after" | cut -d' ' -f1-3) >&2 || true
    exit 1
fi
echo "PASS the upgrade kept the Secrets ($(echo "$after" | wc -l | tr -d ' ') unchanged)"
echo "== helm smoke: install and upgrade passed"
