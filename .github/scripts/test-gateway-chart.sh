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

# test-gateway-chart.sh — renders the AI Gateway chart (deployments/helm/gateway)
# with helm template and checks what it renders: names that follow the release,
# the settings it refuses, how it trusts Agent Manager, and the Secrets hook.
#
# Needs helm. Runs from any directory; changes nothing.
# The patterns below match the rendered scripts literally.
# shellcheck disable=SC2016
set -euo pipefail

REPO_ROOT="$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
chart="$REPO_ROOT/deployments/helm/gateway"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
fail=0
pass=0

ok() { pass=$((pass + 1)); }
bad() {
	echo "FAIL $*" >&2
	fail=$((fail + 1))
}
check() { # check <description> <command...>
	local what="$1"
	shift
	if "$@"; then ok; else bad "$what"; fi
}

# The settings a standalone gateway needs.
base=(
	--set controlPlane.url=https://amp.example.com:9243
	--set amp.jwksUrl=https://amp.example.com/auth/external/jwks.json
	--set listener.host=gw.example.com
)
token=(--set controlPlane.token.existingSecret=gw-token)

render() { # render <release> [helm args]: the rendered manifests, with the token Secret gw-token unless the args set the token
	local release="$1"
	shift
	if [[ "$*" == *controlPlane.token.* ]]; then
		helm template "$release" "$chart" "${base[@]}" "$@"
	else
		helm template "$release" "$chart" "${base[@]}" "${token[@]}" "$@"
	fi
}

# none <description> <text> <grep args...>: the text has no match
none() {
	local what="$1" text="$2"
	shift 2
	# Empty text is a failed render, not an absence.
	if [ -z "$text" ]; then bad "$what: nothing rendered"; elif grep -q "$@" <<<"$text"; then bad "$what"; else ok; fi
}

# refuses <description> <text the error must contain> [helm args]
refuses() {
	local what="$1" want="$2" out
	shift 2
	if out="$(helm template gw "$chart" "$@" 2>&1)"; then
		bad "$what: rendered"
	elif [[ "$out" != *"$want"* ]]; then
		bad "$what: the error does not name $want: $out"
	else
		ok
	fi
}

# doc_of <manifests> <kind> <name>: one object's document
doc_of() {
	awk -v k="kind: $2" -v n="  name: $3" 'BEGIN{RS="\n---\n"} index($0, "\n" k "\n") && index($0, "\n" n "\n")' <<<"$1"
}

# cpskip <manifests or toml>: the [controller.controlplane] insecure_skip_verify value
cpskip() { awk '/^ *\[/{s=($0 ~ /^ *\[controller\.controlplane\]$/)} s && /^ *insecure_skip_verify = /{print $3}' <<<"$1"; }
# names <manifests>: "<kind> <metadata.name>" for each object
names() {
	awk '/^kind:/{k=$2} /^metadata:/{m=1; next} m && /^  name:/{print k, $2; m=0} /^[^ ]/ && !/^metadata:/{m=0}' <<<"$1"
}

# toml <manifests>: the rendered config.toml
toml() {
	awk '/^  config.toml: \|/{p=1; next} p && /^  [^ ]/{p=0} p' <<<"$1"
}

# --- names follow the release ---------------------------------------------
a="$(render gw-a)"
b="$(render gw-b)"
check "names-follow-release: controller" grep -qx 'Deployment gw-a-gateway-controller' <<<"$(names "$a")"
check "names-follow-release: runtime" grep -qx 'Deployment gw-a-gateway-runtime' <<<"$(names "$a")"
none "names-follow-release: no amp-gateway" "$a" amp-gateway
shared="$(comm -12 <(names "$a" | sort -u) <(names "$b" | sort -u))"
check "two-releases-no-shared-names: $shared" test -z "$shared"
check "names-follow-release: a release named like a gateway" grep -qx 'Deployment my-gateway-gateway-controller' <<<"$(names "$(render my-gateway)")"
# The longest release name Helm takes (53): every name fits Kubernetes' 63.
long="$(printf 'g%.0s' $(seq 53))"
toolong="$(names "$(render "$long")" | awk '$1 ~ /^(Deployment|Service|Job)$/ && length($2) > 63' | tr '\n' ' ')"
check "names-fit-63: $toolong" test -z "$toolong"
check "names-follow-release: fullnameOverride" grep -qx 'Deployment edge-controller' <<<"$(names "$(render gw-a --set fullnameOverride=edge)")"

# --- controlPlane.url ------------------------------------------------------
refuses "controlplane-url-required" controlPlane.url "${token[@]}" \
	--set amp.jwksUrl=https://amp.example.com/auth/external/jwks.json --set listener.host=gw
for url in amp:9243 http://amp:9243 https://amp:9243/x https://amp; do
	refuses "controlplane-url-rejects $url" controlPlane.url "${token[@]}" \
		--set "controlPlane.url=$url" --set amp.jwksUrl=https://amp.example.com/auth/external/jwks.json --set listener.host=gw
done
check "controlplane-host" grep -qx '    host = "amp.example.com:9243"' <<<"$(toml "$a")"
check "controlplane-url-tpl" grep -qx '    host = "gw-a.ns.svc:9243"' \
	<<<"$(toml "$(render gw-a --namespace ns --set 'controlPlane.url=https://{{ .Release.Name }}.{{ .Release.Namespace }}.svc:9243')")"

# --- trust -----------------------------------------------------------------
check "trust-default-system-store: verify" test "$(cpskip "$(toml "$a")")" = false
none "trust-default-system-store: no CA" "$a" -e SSL_CERT_DIR -e controlplane-ca
ca="$(render gw-a --set controlPlane.caSecret=amp-ca)"
check "trust-ca-secret: volume" grep -q 'secretName: "amp-ca"' <<<"$ca"
check "trust-ca-secret: mounted" grep -q 'mountPath: /etc/gateway/controlplane-ca' <<<"$ca"
check "trust-ca-secret: trusted" grep -q 'value: "/etc/ssl/certs:/etc/gateway/controlplane-ca"' <<<"$ca"
check "trust-ca-secret: still verifies" test "$(cpskip "$(toml "$ca")")" = false
skip="$(render gw-a --set controlPlane.insecureSkipVerify=true)"
check "trust-skip-explicit" test "$(cpskip "$(toml "$skip")")" = true
check "trust-ca-wins-over-skip" test "$(cpskip "$(toml "$(render gw-a --set controlPlane.insecureSkipVerify=true --set controlPlane.caSecret=amp-ca)")")" = false
check "trust-skip-explicit: jwks" grep -q 'skipTlsVerify = true' <<<"$(toml "$skip")"
check "trust-default: jwks verified" grep -q 'skipTlsVerify = false' <<<"$(toml "$a")"

# --- key managers ----------------------------------------------------------
refuses "jwks-required" amp.jwksUrl "${token[@]}" --set controlPlane.url=https://amp:9243 --set listener.host=gw
check "jwks-keymanager issuer" grep -q 'issuer = "agent-manager-service"' <<<"$(toml "$a")"
check "jwks-keymanager uri" grep -q 'uri = "https://amp.example.com/auth/external/jwks.json"' <<<"$(toml "$a")"
none "thunder-optional: absent" "$(toml "$a")" ThunderKeyManager
th="$(toml "$(render gw-a --set thunder.issuer=https://thunder.example.com/oauth2/token --set thunder.jwksUrl=https://thunder.example.com/oauth2/jwks)")"
check "thunder-optional: present" grep -q 'name = "ThunderKeyManager"' <<<"$th"
check "thunder-optional: issuer" grep -q 'issuer = "https://thunder.example.com/oauth2/token"' <<<"$th"
check "thunder-optional: jwks" grep -q 'uri = "https://thunder.example.com/oauth2/jwks"' <<<"$th"
refuses "thunder-optional: issuer alone" thunder.jwksUrl "${base[@]}" "${token[@]}" --set thunder.issuer=https://thunder.example.com/oauth2/token
refuses "thunder-optional: jwks alone" thunder.issuer "${base[@]}" "${token[@]}" --set thunder.jwksUrl=https://thunder.example.com/oauth2/jwks
refuses "listener-host-required" listener.host "${token[@]}" --set controlPlane.url=https://amp:9243 --set amp.jwksUrl=http://amp:8080/j
km="$(mktemp)"
printf 'config:\n  policy_configurations:\n    jwtauth_v1:\n      keymanagers:\n        - name: mine\n          issuer: https://idp.example.com\n          jwks:\n            remote:\n              uri: https://idp.example.com/jwks\n' >"$km"
own_km="$(toml "$(render gw-a -f "$km")")"
rm -f "$km"
check "own key managers kept" grep -q 'name = "mine"' <<<"$own_km"
check "own key managers kept beside Agent Manager's" grep -q 'issuer = "agent-manager-service"' <<<"$own_km"
check "mcpauth gatewayhost" grep -q 'gatewayhost = "gw.example.com"' <<<"$(toml "$a")"

# --- trimmed ---------------------------------------------------------------
none "no-openshift: no Route" "$a" -x "kind: Route"
none "no-subscription: no registry.wso2.com" "$(cat "$chart/values.yaml" "$chart"/templates/*.* "$chart"/templates/*/*)" registry.wso2.com
none "no-openshift: no values" "$(cat "$chart/values.yaml")" -e '^openshift:' -e '^wso2:'

# --- cert-manager ----------------------------------------------------------
none "cert-manager-off-by-default" "$a" -x -e "kind: Certificate" -e "kind: Issuer"
cm="$(render gw-a --set certManager.enabled=true)"
check "cert-manager: Certificate" grep -qx 'kind: Certificate' <<<"$cm"
check "cert-manager: Issuer" grep -qx 'kind: Issuer' <<<"$cm"
check "cert-manager: listener host" grep -q -- '- "gw.example.com"' <<<"$cm"
check "cert-manager: into the listener Secret" grep -q 'secretName: gw-a-gateway-listener-tls' <<<"$cm"

# --- images ----------------------------------------------------------------
img="$(render gw-a --set controller.image.tag=c1 --set runtime.image.tag=r1)"
check "image-tags: controller" grep -q 'image: "ghcr.io/wso2/api-platform/gateway-controller:c1"' <<<"$img"
check "image-tags: runtime" grep -q 'image: "ghcr.io/wso2/api-platform/gateway-runtime:r1"' <<<"$img"
none "image-tags: pull policy" "$(grep imagePullPolicy: <<<"$a")" -v IfNotPresent

# --- the Secrets hook ------------------------------------------------------
# job <manifests>: the hook Job's document
job() {
	awk 'BEGIN{RS="\n---\n"} /\nkind: Job\n/' <<<"$1"
}
# role <manifests>: the hook Role's document
role() {
	awk 'BEGIN{RS="\n---\n"} /\nkind: Role\n/' <<<"$1"
}
inline="$(render gw-a --set controlPlane.token.value=t1)"
existing="$(render gw-a --set controlPlane.token.existingSecret=mytok)"
check "secrets-hook-rendered: one Job" test "$(grep -cx 'kind: Job' <<<"$inline")" -eq 1
check "secrets-hook-rendered: hook" grep -q 'helm.sh/hook: pre-install,pre-upgrade' <<<"$(job "$inline")"
check "secrets-hook-rendered: weight" grep -q 'helm.sh/hook-weight: "5"' <<<"$(job "$inline")"
check "secrets-hook-rendered: delete policy" grep -q 'helm.sh/hook-delete-policy: before-hook-creation,hook-succeeded' <<<"$(job "$inline")"
check "secrets-hook-rendered: Role names" grep -qF 'resourceNames: ["gw-a-gateway-encryption-key", "gw-a-gateway-listener-tls", "gw-a-gateway-token"]' <<<"$(role "$inline")"
check "secrets-hook-rendered: Role names, existing token" grep -qF 'resourceNames: ["gw-a-gateway-encryption-key", "gw-a-gateway-listener-tls", "mytok"]' <<<"$(role "$existing")"
check "secrets-hook-rendered: Role create" grep -q 'verbs: \[create\]' <<<"$(role "$inline")"
check "hook-skips-existing: key" grep -q 'create_missing gw-a-gateway-encryption-key generic' <<<"$(job "$inline")"
check "hook-skips-existing: listener" grep -q 'create_missing gw-a-gateway-listener-tls tls' <<<"$(job "$inline")"
check "hook-skips-existing: guard" grep -q 'if exists "$name"; then' <<<"$(job "$inline")"
check "token-overwritten-only-when-inline: applied" grep -q 'kubectl apply -f -' <<<"$(job "$inline")"
check "token-overwritten-only-when-inline: from the value" grep -q 'secret generic gw-a-gateway-token --from-literal=token="$TOKEN"' <<<"$(job "$inline")"
none "token-overwritten-only-when-inline: not with a Secret" "$(job "$existing")" -e 'kubectl apply' -e 'TOKEN'
check "existing-secret-checked: looked up" grep -q 'exists mytok' <<<"$(job "$existing")"
check "existing-secret-checked: named in the error" grep -q 'Secret mytok' <<<"$(job "$existing")"
refuses "token-required" controlPlane.token "${base[@]}"
refuses "token-one-way" controlPlane.token "${base[@]}" --set controlPlane.token.value=t1 --set controlPlane.token.existingSecret=mytok
check "listener-cert-sans" grep -q 'subjectAltName=DNS:$GATEWAY_HOST,DNS:localhost' <<<"$(job "$inline")"
check "listener-cert-host" grep -q 'value: "gw.example.com"' <<<"$(grep -A1 'name: GATEWAY_HOST' <<<"$(job "$inline")")"
r1="$(render gw-a --set controlPlane.token.value=t1 --set listener.tls.existingSecret=mine)" # a failed render stops the test (set -e)
none "listener-cert: own Secret" "$(job "$r1")" -e 'listener-tls tls' -e 'openssl req'
r2="$(render gw-a --set controlPlane.token.value=t1 --set certManager.enabled=true)" # a failed render stops the test (set -e)
none "listener-cert: cert-manager" "$(job "$r2")" -e 'listener-tls tls' -e 'openssl req'
r3="$(render gw-a --set controlPlane.token.value=t1 --set listener.host=10.0.0.5)" # a failed render stops the test (set -e)
check "listener-cert: IP host" grep -q 'subjectAltName=IP:$GATEWAY_HOST' <<<"$(job "$r3")"
r4="$(render gw-a --set controlPlane.token.value=t1 --set controlPlane.token.key=)" # a failed render stops the test (set -e)
check "token key defaults" grep -q -- '--from-literal=token="$TOKEN"' <<<"$(job "$r4")"
sum() { grep 'checksum/token:' <<<"$1" | awk '{print $2}'; }
t1sum="$(sum "$inline")"
r5="$(render gw-a --set controlPlane.token.value=t2)" # a failed render stops the test (set -e)
t2sum="$(sum "$r5")"
check "checksum-token: both rendered" test -n "$t1sum" -a -n "$t2sum"
check "checksum-token" test "$t1sum" != "$t2sum"
check "secrets-hook: restricted" grep -q 'readOnlyRootFilesystem: true' <<<"$(job "$inline")"

# --- review fixes ----------------------------------------------------------
# Two long releases that share their first 47 characters keep distinct names.
la="$(printf 'q%.0s' $(seq 50))a"; lb="$(printf 'q%.0s' $(seq 50))b"
check "long-names-distinct" test "$(names "$(render "$la")" | grep '^Deployment' | sort)" != "$(names "$(render "$lb")" | grep '^Deployment' | sort)"
check "short-names-unchanged" grep -qx 'Deployment amp-gateway-controller' <<<"$(names "$(render amp)")"
# A port out of range is refused.
refuses "controlplane-url-port-range" controlPlane.url "${token[@]}" \
	--set controlPlane.url=https://amp.example.com:70000 --set amp.jwksUrl=http://a/j --set listener.host=gw
# cert-manager: localhost only for the chart's self-signed Issuer.
none "cert-manager: no localhost for your issuer" "$(render gw-a --set certManager.enabled=true --set certManager.issuerRef.name=letsencrypt --set certManager.issuerRef.kind=ClusterIssuer)" -- '- "localhost"'
check "cert-manager: localhost for the self-signed issuer" grep -q -- '- "localhost"' <<<"$cm"
# The SQLite controller with its volume is replaced, not surged.
check "controller-recreate type" grep -q 'type: Recreate' <<<"$(doc_of "$a" Deployment gw-a-gateway-controller)"
# A listener Secret template that renders empty still gets the self-signed one.
printf 'listener:\n  tls:\n    existingSecret: "{{ \\"\\" }}"\n' >"$work/review.yaml"
printf 'nameOverride: "123"\n' >"$work/name.yaml"
r6="$(render gw-a --set controlPlane.token.value=t1 -f "$work/review.yaml")" # a failed render stops the test (set -e)
check "listener-tls template empty" grep -q 'create_missing gw-a-gateway-listener-tls tls' <<<"$(job "$r6")"
# The bundled price catalog rolls both workloads when it changes.
check "pricing checksum: controller" grep -q 'checksum/llm-pricing:' <<<"$(doc_of "$a" Deployment gw-a-gateway-controller)"
check "pricing checksum: runtime" grep -q 'checksum/llm-pricing:' <<<"$(doc_of "$a" Deployment gw-a-gateway-runtime)"
# An llm_cost_v1 override is written once.
check "llm_cost_v1 once" test "$(grep -c 'policy_configurations.llm_cost_v1\]' <<<"$(toml "$(render gw-a --set config.policy_configurations.llm_cost_v1.pricing_file=/x.json)")")" = 1
check "llm_cost_v1 override kept" grep -q 'pricing_file = "/x.json"' <<<"$(toml "$(render gw-a --set config.policy_configurations.llm_cost_v1.pricing_file=/x.json)")"
# ThunderID's key set is verified even when Agent Manager's certificate is not.
thi="$(toml "$(render gw-a --set controlPlane.insecureSkipVerify=true --set thunder.issuer=https://t.example.com --set thunder.jwksUrl=https://t.example.com/jwks)")"
check "thunder verified" test "$(grep -c 'skipTlsVerify = true' <<<"$thi")" = 1
# Selector values stay strings.
check "selector quoted" grep -q 'app.kubernetes.io/name: "123"' <<<"$(render gw-a -f "$work/name.yaml")"

# --- second review ---------------------------------------------------------
check "admin Secret apart from the product's" grep -qx 'Secret gw-a-gateway-admin-credentials' <<<"$(names "$a")"
refuses "file credential path with .." ".." "${base[@]}" "${token[@]}" --set config.redis.enabled=true \
	--set controller.redis.passwordSecretRef.name=r --set controller.redis.passwordSecretRef.source=file \
	--set controller.redis.passwordSecretRef.key=db..password
check "reserved admin-mode annotation once" test "$(grep -c 'gateway.api-platform.wso2.com/admin-credentials:' <<<"$(doc_of "$(render gw-a --set 'configMap.annotations.gateway\.api-platform\.wso2\.com/admin-credentials=x')" ConfigMap gw-a-gateway-config)")" = 1
check "chart checksums once" test "$(grep -c '^        checksum/llm-pricing:' <<<"$(doc_of "$(render gw-a --set 'commonAnnotations.checksum/llm-pricing=fixed')" Deployment gw-a-gateway-controller)")" = 1
check "runtime off: no traffic-log check" render gw-a --set runtime.deployment.enabled=false \
	--set 'config.traffic_logging.outputs={file}' --set config.traffic_logging.file.path=/data/x.log
refuses "traffic-log file path required" "config.traffic_logging.file.path is required" "${base[@]}" "${token[@]}" \
	--set 'config.traffic_logging.outputs={file}'
refuses "sqlite: one controller" "replicaCount" "${base[@]}" "${token[@]}" --set controller.deployment.replicaCount=2
check "pdb: maxUnavailable alone" grep -q 'maxUnavailable: 1' <<<"$(render gw-a --set controller.podDisruptionBudget.enabled=true --set controller.podDisruptionBudget.maxUnavailable=1)"
check "pdb: maxUnavailable 0" grep -q 'maxUnavailable: 0' <<<"$(render gw-a --set runtime.podDisruptionBudget.enabled=true --set runtime.podDisruptionBudget.maxUnavailable=0)"
check "pdb: default minAvailable" grep -q 'minAvailable: 1' <<<"$(render gw-a --set runtime.podDisruptionBudget.enabled=true)"

echo "test-gateway-chart: $pass passed, $fail failed"
test "$fail" -eq 0
