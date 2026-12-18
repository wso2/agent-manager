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

# test-amp-chart.sh — renders the product chart (deployments/helm/amp) with
# helm template and checks what it renders: the modules each set of values
# turns on, the bundled gateway's names and settings, and the settings it
# refuses.
#
# Needs helm. Builds the chart's dependencies (the gateway chart beside it)
# and changes nothing else. Runs from any directory.
set -euo pipefail

REPO_ROOT="$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
chart="$REPO_ROOT/deployments/helm/amp"
helm dependency build "$chart" >/dev/null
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
none() { # none <description> <text> <grep args...>: the text has no match
	local what="$1" text="$2"
	shift 2
	if grep -q "$@" <<<"$text"; then bad "$what"; else ok; fi
}
refuses() { # refuses <description> <text the error must contain> [helm args]
	local what="$1" want="$2" out
	shift 2
	if out="$(helm template amp "$chart" "$@" 2>&1)"; then
		bad "$what: rendered"
	elif [[ "$out" != *"$want"* ]]; then
		bad "$what: the error does not name $want: $out"
	else
		ok
	fi
}
# cpskip <manifests>: the [controller.controlplane] insecure_skip_verify value
cpskip() { awk '/^ *\[/{s=($0 ~ /^ *\[controller\.controlplane\]$/)} s && /^ *insecure_skip_verify = /{print $3}' <<<"$1"; }
names() { # names <manifests>: "<kind> <metadata.name>" for each object
	awk '/^kind:/{k=$2} /^metadata:/{m=1; next} m && /^  name:/{print k, $2; m=0} /^[^ ]/ && !/^metadata:/{m=0}' <<<"$1"
}
doc() { # doc <manifests> <kind> <name>: one object's document
	awk -v k="kind: $2" -v n="  name: $3" 'BEGIN{RS="\n---\n"} index($0, "\n" k "\n") && index($0, "\n" n "\n")' <<<"$1"
}
modules() { helm template amp "$chart" "$@" | grep -A1 'name: AMP_MODULES' | sed -n 's/^ *value: "\(.*\)"$/\1/p'; }

# --- modules ---------------------------------------------------------------
check "modules: default" test "$(modules)" = ai-gateway
check "modules: observability" test "$(modules -f "$chart/ci/observability-values.yaml")" = ai-gateway,observability
check "modules: ai-hub" test "$(modules --set modules.ai-hub.enabled=true)" = ai-gateway,ai-hub
shadow="$(helm template amp "$chart" --set modules.shadow-ai-discovery.enabled=true \
	--set modules.shadow-ai-discovery.scannerImage=example.com/scanner:1.0.0)"
check "modules: shadow-ai-discovery" grep -qx '              value: "ai-gateway,shadow-ai-discovery"' <<<"$shadow"
check "shadow-ai-discovery: its scanner image" grep -q 'scanner_image: example.com/scanner:1.0.0' <<<"$shadow"
none "shadow-ai-discovery: no scanner image by default" "$(helm template amp "$chart")" -q scanner_image
check "modules: none" test "$(modules --set modules.ai-gateway.enabled=false)" = none
refuses "observability needs its URLs" modules.observability --set modules.observability.enabled=true
obs="$(helm template amp "$chart" -f "$chart/ci/observability-values.yaml")"
check "observability: the gateways' collector address" grep -q 'gateway_otlp_endpoint: http://otel-collector.observability:4319' <<<"$obs"
unset_url="$(helm template amp "$chart" -f "$chart/ci/observability-values.yaml" --set modules.observability.gatewayOtlpEndpoint=)"
none "observability: no gateways' collector address unless set" "$unset_url" gateway_otlp_endpoint

# --- the bundled gateway left out ------------------------------------------
off="$(helm template amp "$chart" --set gateway.enabled=false)"
none "gateway off: no gateway workload" "$(names "$off")" -E '^Deployment .*-(controller|runtime)$'
none "gateway off: no gateway hook" "$(names "$off")" -E '^Job .*-gateway-secrets$'
check "gateway off: no default gateway" grep -q 'default_gateway_name: ""' <<<"$off"

# --- names follow the release ----------------------------------------------
other="$(helm template other "$chart" --namespace ns)"
none "names: no amp-gateway" "$other" amp-gateway
check "names: Agent Manager" grep -qx 'Deployment other' <<<"$(names "$other")"
check "names: gateway controller" grep -qx 'Deployment other-gateway-controller' <<<"$(names "$other")"
check "names: gateway runtime" grep -qx 'Deployment other-gateway-runtime' <<<"$(names "$other")"
check "gateway connects to the release's Service" grep -qx '    host = "other:9243"' <<<"$other"
check "gateway skips verifying the self-signed certificate" test "$(cpskip "$other")" = true
check "gateway key set" grep -q 'uri = "http://other:8080/auth/external/jwks.json"' <<<"$other"
check "gateway token from the init Job's Secret" grep -q 'secretName: "other-gateway-token"' <<<"$(doc "$other" Deployment other-gateway-controller)"
check "gateway hook checks the init Job's Secret" grep -q 'exists other-gateway-token' <<<"$other"
check "default vhost follows the release" grep -q 'default_gateway_vhost: http://other-gateway-runtime:8080' <<<"$other"
check "a2a dial address follows the release" grep -q 'a2a_card_fetch_dial_addr: other-gateway-runtime:8080' <<<"$other"
check "listener host follows the release" grep -q 'gatewayhost = "other-gateway-runtime"' <<<"$other"
check "listener certificate host" grep -q 'value: "other-gateway-runtime"' <<<"$(grep -A1 'name: GATEWAY_HOST' <<<"$other")"

# A release named like a gateway: no name twice, and none shared with a
# gateway release beside it.
aig="$(helm template ai-gateway "$chart")"
dups="$(names "$aig" | sort | uniq -d)"
check "release named like a gateway: rendered" test -n "$aig"
check "release named like a gateway: unique names: $dups" test -z "$dups"
gwchart="$REPO_ROOT/deployments/helm/gateway"
beside="$(helm template amp-gateway "$gwchart" --set controlPlane.url=https://amp:9243 \
	--set controlPlane.token.existingSecret=t --set amp.jwksUrl=http://amp:8080/j --set listener.host=h)"
product="$(helm template amp "$chart")"
check "product and gateway rendered" test -n "$product" -a -n "$beside"
shared="$(comm -12 <(names "$product" | sort -u) <(names "$beside" | sort -u))"
check "product amp beside gateway amp-gateway: no shared names: $shared" test -z "$shared"
long="$(printf 'a%.0s' $(seq 53))"
toolong="$(names "$(helm template "$long" "$chart")" | awk '$1 ~ /^(Deployment|Service|Job)$/ && length($2) > 63' | tr '\n' ' ')"
check "names fit 63 for the longest release: $toolong" test -z "$toolong"
# The default vhost names the bundled runtime's Service, also for a long release.
lr="$(helm template "$long" "$chart")"
svc="$(names "$lr" | awk '$1 == "Service" && $2 ~ /-runtime$/ {print $2}')"
check "long release: vhost names the runtime Service ($svc)" grep -q "default_gateway_vhost: http://$svc:8080" <<<"$lr"
refuses "internal port drift" service.internalPort --set service.internalPort=9443
refuses "API port drift" service.port --set service.port=8000
check "ports moved together" helm template amp "$chart" --set service.internalPort=9443 --set service.port=8000 \
	--set 'gateway.controlPlane.url=https://{{ .Release.Name }}:9443' \
	--set 'gateway.amp.jwksUrl=http://{{ .Release.Name }}:8000/auth/external/jwks.json' >/dev/null

# --- the init Job writes only Agent Manager's Secrets and the token --------
init="$(doc "$other" Job other-init)"
check "init: token" grep -q 'create other-gateway-token generic' <<<"$init"
none "init: no gateway key or certificate" "$init" -e encryption-key -e listener-tls -e 'openssl req'
check "init: admin" grep -q 'create other-admin generic' <<<"$init"
check "init: secrets" grep -q 'create other-secrets generic' <<<"$init"

# --- an own vhost needs the listener host ----------------------------------
refuses "own vhost without the listener host" gateway.listener.host --set aiGateway.defaultGateway.vhost=https://gw.example.com
own="$(helm template amp "$chart" --set aiGateway.defaultGateway.vhost=https://gw.example.com --set gateway.listener.host=gw.example.com)"
check "own vhost" grep -q 'default_gateway_vhost: https://gw.example.com' <<<"$own"
check "own vhost: listener host" grep -q 'gatewayhost = "gw.example.com"' <<<"$own"

# --- Agent Manager's internal certificate ----------------------------------
tls="$(helm template amp "$chart" --set internalTls.existingSecret=amp-int --set gateway.controlPlane.caSecret=amp-ca)"
dep="$(doc "$tls" Deployment amp)"
check "internalTls: mounted" grep -q 'secretName: amp-int' <<<"$dep"
check "internalTls: cert dir" grep -q 'value: /etc/amp-internal-tls' <<<"$(grep -A1 'name: INTERNAL_SERVER_CERT_DIR' <<<"$dep")"
check "internalTls: cert.pem" grep -q 'path: cert.pem' <<<"$dep"
check "internalTls: gateway verifies" test "$(cpskip "$tls")" = false
check "internalTls: gateway trusts the CA" grep -q 'secretName: "amp-ca"' <<<"$(doc "$tls" Deployment amp-gateway-controller)"
none "internalTls off: no cert dir" "$(doc "$other" Deployment other)" INTERNAL_SERVER_CERT_DIR

# --- the internal server behind an Ingress ---------------------------------
ing="$(helm template amp "$chart" --set ingress.internal.enabled=true --set ingress.internal.host=amp-internal.example.com)"
check "ingress.internal: rule" grep -q 'host: "amp-internal.example.com"' <<<"$(doc "$ing" Ingress amp-internal)"
check "ingress.internal: backend" grep -q 'name: internal' <<<"$(doc "$ing" Ingress amp-internal)"
refuses "ingress.internal needs a host" ingress.internal.host --set ingress.internal.enabled=true

# --- mode=gateway: the same chart runs one gateway for an AMP elsewhere ----
gwmode=(--set mode=gateway
	--set gateway.controlPlane.url=https://amp.example.com:9243
	--set gateway.controlPlane.token.existingSecret=edge-token
	--set gateway.amp.jwksUrl=https://amp.example.com/auth/external/jwks.json
	--set gateway.listener.host=gw.example.com)
edge="$(helm template edge "$chart" -n gateways "${gwmode[@]}")"
check "gateway mode: rendered" test -n "$edge"
none "gateway mode: no Agent Manager" "$(names "$edge")" -E '^(Deployment|Service|ConfigMap|PersistentVolumeClaim|Job) edge(-config|-data|-init)?$'
none "gateway mode: no init Job" "$(names "$edge")" -x 'Job edge-init'
check "gateway mode: controller" grep -qx 'Deployment edge-gateway-controller' <<<"$(names "$edge")"
check "gateway mode: runtime" grep -qx 'Deployment edge-gateway-runtime' <<<"$(names "$edge")"
check "gateway mode: Secrets hook" grep -qx 'Job edge-gateway-secrets' <<<"$(names "$edge")"
check "gateway mode: connects to the remote AMP" grep -qx '    host = "amp.example.com:9243"' <<<"$edge"
check "gateway mode: verifies it" test "$(cpskip "$edge")" = false
check "full mode: the bundled hop skips verification" test "$(cpskip "$other")" = true
refuses "gateway mode: needs the control plane URL" gateway.controlPlane.url --set mode=gateway \
	--set gateway.controlPlane.token.existingSecret=t --set gateway.amp.jwksUrl=https://a/j
refuses "gateway mode: needs the key set" gateway.amp.jwksUrl --set mode=gateway \
	--set gateway.controlPlane.url=https://amp.example.com:9243 --set gateway.controlPlane.token.existingSecret=t
refuses "gateway mode: needs a token" gateway.controlPlane.token --set mode=gateway \
	--set gateway.controlPlane.url=https://amp.example.com:9243 --set gateway.amp.jwksUrl=https://a/j
check "gateway mode: an explicit <release>-gateway-token Secret is fine" helm template edge "$chart" -n gateways \
	--set mode=gateway --set gateway.controlPlane.url=https://amp.example.com:9243 \
	--set gateway.controlPlane.token.existingSecret=edge-gateway-token --set gateway.amp.jwksUrl=https://a/j \
	--set gateway.listener.host=gw.example.com
refuses "gateway mode: needs the gateway" gateway.enabled "${gwmode[@]:2}" --set mode=gateway --set gateway.enabled=false
refuses "unknown mode" mode --set mode=nope

echo "test-amp-chart: $pass passed, $fail failed"
test "$fail" -eq 0
