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

# test-acp-chart.sh — renders the product chart (deployments/helm/acp) with
# helm template and checks what it renders: the modules each set of values
# turns on, the bundled gateway's names and settings, and the settings it
# refuses.
#
# Needs helm and network access to the registry that holds the published
# gateway chart. Builds the chart's dependencies (that chart) and changes
# nothing else. Runs from any directory.
set -euo pipefail

REPO_ROOT="$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
chart="$REPO_ROOT/deployments/helm/acp"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
helm dependency update "$chart" >/dev/null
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
	if out="$(helm template acp "$chart" "$@" 2>&1)"; then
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
modules() { helm template acp "$chart" "$@" | grep -A1 'name: ACP_MODULES' | sed -n 's/^ *value: "\(.*\)"$/\1/p'; }

# --- modules ---------------------------------------------------------------
check "modules: default" test "$(modules)" = ai-gateway
check "modules: observability" test "$(modules -f "$chart/ci/observability-values.yaml")" = ai-gateway,observability
check "modules: ai-hub" test "$(modules --set modules.ai-hub.enabled=true)" = ai-gateway,ai-hub
shadow="$(helm template acp "$chart" --set modules.shadow-ai-discovery.enabled=true \
	--set modules.shadow-ai-discovery.scannerImage=example.com/scanner:1.0.0)"
check "modules: shadow-ai-discovery" grep -qx '              value: "ai-gateway,shadow-ai-discovery"' <<<"$shadow"
check "shadow-ai-discovery: its scanner image" grep -q 'scanner_image: example.com/scanner:1.0.0' <<<"$shadow"
none "shadow-ai-discovery: no scanner image by default" "$(helm template acp "$chart")" -q scanner_image
check "modules: none" test "$(modules --set modules.ai-gateway.enabled=false)" = none
refuses "observability needs its URLs" modules.observability --set modules.observability.enabled=true
obs="$(helm template acp "$chart" -f "$chart/ci/observability-values.yaml")"
check "observability: the gateways' collector address" grep -q 'gateway_otlp_endpoint: http://otel-collector.observability:4319' <<<"$obs"
unset_url="$(helm template acp "$chart" -f "$chart/ci/observability-values.yaml" --set modules.observability.gatewayOtlpEndpoint=)"
none "observability: no gateways' collector address unless set" "$unset_url" gateway_otlp_endpoint

# release_values <release> [vhost host]: the settings that name a release's own
# Service (values.yaml has them for the release acp). release_names <release>:
# the four names values.yaml has for the release acp; the gateway chart renders no
# template, so each is a plain string.
release_names() {
	local rel="$1"
	cat <<EOF
aigw:
  gateway:
    controller:
      controlPlane:
        host: "$rel:9243"
        token: {secretName: $rel-gateway-token}
      tls: {secret: {name: $rel-gateway-listener-tls}}
      encryptionKeys: {secretName: $rel-gateway-encryption-key}
EOF
}
release_values() {
	local rel="$1" host="${2:-$1-aigw-gateway-runtime}"
	cat <<EOF
aigw:
  gateway:
    config:
      policy_configurations:
        jwtauth_v1:
          keymanagers:
            - {issuer: acp, name: acp, jwks: {remote: {uri: "http://$rel:8080/auth/external/jwks.json", skipTlsVerify: false}}}
        mcpauth_v1: {gatewayhost: $host}
EOF
}
render() { # render <release> [helm args]: the chart for a release, with its own Service's settings
	local rel="$1"
	shift
	release_values "$rel" >"$work/$rel.yaml"
	release_names "$rel" >"$work/$rel-names.yaml"
	helm template "$rel" "$chart" -f "$work/$rel.yaml" -f "$work/$rel-names.yaml" "$@"
}
gwci="$chart/ci/gateway-values.yaml"
# one_value <file> <yaml>: a values file with the one setting
one_value() { printf '%s\n' "$2" >"$work/$1"; }

# --- the cost tables are the gateway chart's to write -----------------------
one_value cost.yaml 'aigw: {gateway: {config_toml: "[ai_cost.tracking]\nenabled = true\n"}}'
refuses "a cost table in config_toml" aigw.gateway.config.ai_cost -f "$work/cost.yaml"
refuses "a cost table in config_toml, mode gateway" aigw.gateway.config.ai_cost -f "$gwci" -f "$work/cost.yaml"
one_value other.yaml 'aigw: {gateway: {config_toml: "# no [ai_cost.tracking] here\n[my_section]\n"}}'
check "config_toml: other tables render" helm template acp "$chart" -f "$work/other.yaml" >/dev/null

# --- the bundled gateway left out ------------------------------------------
off="$(helm template acp "$chart" --set aigw.enabled=false)"
none "gateway off: no gateway workload" "$(names "$off")" -E '^Deployment .*-(controller|runtime)$'
none "gateway off: no gateway hook" "$(names "$off")" -E '^Job .*-gateway-secrets$'
check "gateway off: no default gateway" grep -q 'default_gateway_name: ""' <<<"$off"

# --- the defaults are plain names for the release acp ----------------------
dflt="$(helm template acp "$chart")"
dctl="$(doc "$dflt" Deployment acp-aigw-controller)"
check "release acp: gateway connects to the release's Service" grep -qx '    host = "acp:9243"' <<<"$dflt"
check "release acp: token Secret" grep -q 'secretName: "\?acp-gateway-token"\?' <<<"$dctl"
check "release acp: listener certificate Secret" grep -q 'secretName: "\?acp-gateway-listener-tls"\?' <<<"$dctl"
check "release acp: encryption key Secret" grep -q 'secretName: "\?acp-gateway-encryption-key"\?' <<<"$dctl"
check "release acp: hook writes the key and certificate Secrets" grep -q 'create_missing acp-gateway-encryption-key' <<<"$dflt"
none "release acp: no release-name template text in an object" "$dflt" -F '.Release.Name'

# --- the Secrets hook pulls the controller image the way the gateway chart does ---
# With wso2.subscription.imagePullSecret set the gateway chart pulls its default images from the WSO2 registry,
# with that Secret; the hook runs openssl in the controller image and has to do the same.
first_image() { sed -n 's/^ *image: *"*\([^" ]*\)"*$/\1/p' <<<"$1" | head -n 1; }
hook_image() { first_image "$(doc "$1" Job acp-gateway-secrets)"; }
ctl_image() { first_image "$(doc "$1" Deployment acp-aigw-controller)"; }
check "hook image: the controller's" test "$(hook_image "$dflt")" = "$(ctl_image "$dflt")"
none "hook: no pull Secret without a subscription" "$(doc "$dflt" Job acp-gateway-secrets)" -e imagePullSecrets -e registry.wso2.com
sub="$(helm template acp "$chart" --set aigw.wso2.subscription.imagePullSecret=wso2-creds)"
dimg="$(ctl_image "$dflt")" # <repository>:<tag>, the chart's default
dtag="${dimg##*:}"
drepo="${dimg%:*}"
check "subscription: the controller image is the WSO2 registry's" test "$(ctl_image "$sub")" = "registry.wso2.com/wso2-api-platform/${drepo##*/}:$dtag"
check "subscription: the hook's controller image is the same" test "$(hook_image "$sub")" = "$(ctl_image "$sub")"
check "subscription: the hook pulls with the subscription Secret" grep -q 'name: wso2-creds' <<<"$(doc "$sub" Job acp-gateway-secrets)"
# A repository of your own is used as it is, by the chart and by the hook.
for repo in registry.example.com/gw/controller "$drepo-custom"; do
	own="$(helm template acp "$chart" --set aigw.wso2.subscription.imagePullSecret=wso2-creds --set "aigw.gateway.controller.image.repository=$repo")"
	check "subscription: $repo is used as it is" test "$(ctl_image "$own")" = "$repo:$dtag"
	check "subscription: the hook uses $repo too" test "$(hook_image "$own")" = "$(ctl_image "$own")"
done

# --- names follow the release ----------------------------------------------
other="$(render other --namespace ns)"
none "names: no acp-aigw" "$other" acp-aigw
check "names: ACP" grep -qx 'Deployment other' <<<"$(names "$other")"
check "names: gateway controller" grep -qx 'Deployment other-aigw-controller' <<<"$(names "$other")"
check "names: gateway runtime" grep -qx 'Deployment other-aigw-gateway-runtime' <<<"$(names "$other")"
check "gateway connects to the release's Service" grep -qx '    host = "other:9243"' <<<"$other"
check "gateway skips verifying the self-signed certificate" test "$(cpskip "$other")" = true
check "gateway key set" grep -q 'uri = "http://other:8080/auth/external/jwks.json"' <<<"$other"
check "gateway token from the init Job's Secret" grep -q 'secretName: "\?other-gateway-token"\?' <<<"$(doc "$other" Deployment other-aigw-controller)"
check "gateway hook checks the init Job's Secret" grep -q 'exists other-gateway-token' <<<"$other"
check "gateway hook writes the key and certificate Secrets" grep -q 'create_missing other-gateway-encryption-key' <<<"$other"
check "gateway listener certificate Secret follows the release" grep -q 'secretName: "\?other-gateway-listener-tls"\?' <<<"$(doc "$other" Deployment other-aigw-controller)"
check "gateway encryption key Secret follows the release" grep -q 'secretName: "\?other-gateway-encryption-key"\?' <<<"$(doc "$other" Deployment other-aigw-controller)"
none "another release: no Secret named for release acp" "$other" -E 'acp-gateway-(token|listener-tls|encryption-key)'
none "another release: not connected to release acp's Service" "$other" -F 'host = "acp:9243"'

check "default vhost follows the release" grep -q 'default_gateway_vhost: http://other-aigw-gateway-runtime:8080' <<<"$other"
check "a2a dial address follows the release" grep -q 'a2a_card_fetch_dial_addr: other-aigw-gateway-runtime:8080' <<<"$other"
check "listener host follows the release" grep -q 'gatewayhost = "other-aigw-gateway-runtime"' <<<"$other"
check "listener certificate host" grep -q 'value: "other-aigw-gateway-runtime"' <<<"$(grep -A1 'name: GATEWAY_HOST' <<<"$other")"
check "the controller's data volume is not shared: it is replaced, not rolled" grep -q 'type: Recreate' <<<"$(doc "$other" Deployment other-aigw-controller)"
check "ACP's cost tracking and budgets are on in the gateway" test "$(grep -cE '^    enabled = true$' <(awk '/^ *\[ai_cost\./{p=1;print;next} /^ *\[/{p=0} p' <<<"$other"))" = 2

# A release this chart cannot name apart from its gateway is refused.
out="$(helm template acp-aigw "$chart" 2>&1 || true)"
check "release containing the gateway name is refused" grep -q 'aigw.nameOverride' <<<"$out"
# A release named like a gateway: no name twice.
aig="$(render ai-gateway)"
dups="$(names "$aig" | sort | uniq -d)"
check "release named like a gateway: rendered" test -n "$aig"
check "release named like a gateway: unique names: $dups" test -z "$dups"
# A gateway release beside the product release: no shared names.
beside="$(helm template acp-gateway "$chart" -f "$gwci")"
product="$(helm template acp "$chart")"
check "product and gateway rendered" test -n "$product" -a -n "$beside"
shared="$(comm -12 <(names "$product" | sort -u) <(names "$beside" | sort -u))"
check "product acp beside gateway acp-gateway: no shared names: $shared" test -z "$shared"
# The longest release name every object name fits 63 characters for.
long="$(printf 'a%.0s' $(seq 42))"
toolong="$(names "$(render "$long")" | awk '$1 ~ /^(Deployment|Service|Job)$/ && length($2) > 63' | tr '\n' ' ')"
check "names fit 63 for a release of 42 characters: $toolong" test -z "$toolong"
lr="$(render "$long")"
svc="$(names "$lr" | awk '$1 == "Service" && $2 ~ /-gateway-runtime$/ {print $2}')"
check "long release: vhost names the runtime Service ($svc)" grep -q "default_gateway_vhost: http://$svc:8080" <<<"$lr"
# One character more and the runtime Service's name is over 63: refused, not rendered.
toolong43="$(printf 'a%.0s' $(seq 43))"
out="$(render "$toolong43" 2>&1 || true)"
check "a release of 43 characters is refused for the Service name limit" grep -q 'over the 63 characters' <<<"$out"
# An empty aigw.nameOverride leaves the gateway chart its own name, gateway: ACP's host follows it. The
# listener host in values.yaml names aigw, so it is set to the Service the refusal names.
empty="$(helm template acp "$chart" --set aigw.nameOverride= --set aigw.gateway.config.policy_configurations.mcpauth_v1.gatewayhost=acp-gateway-gateway-runtime 2>&1 || true)"
svc="$(names "$empty" | awk '$1 == "Service" && $2 ~ /-gateway-runtime$/ {print $2}')"
check "empty aigw.nameOverride: vhost names the runtime Service ($svc)" grep -q "default_gateway_vhost: http://$svc:8080" <<<"$empty"
refuses "internal port drift" service.internalPort --set service.internalPort=9443
refuses "API port drift" service.port --set service.port=8000
one_value ports.yaml 'aigw:
  gateway:
    controller:
      controlPlane:
        host: "acp:9443"
    config:
      policy_configurations:
        jwtauth_v1:
          keymanagers:
            - {issuer: acp, name: acp, jwks: {remote: {uri: "http://acp:8000/auth/external/jwks.json", skipTlsVerify: false}}}'
check "ports moved together" helm template acp "$chart" --set service.internalPort=9443 --set service.port=8000 -f "$work/ports.yaml" >/dev/null
out="$(helm template other "$chart" 2>&1 || true)"
check "another release without its key set is refused" grep -q 'jwks.remote.uri' <<<"$out"
# A list replaces the default, so the refusal asks for ACP's whole entry: the uri alone drops its issuer and name.
check "another release: the refusal gives the whole entry" grep -q -F 'issuer: acp, name: acp' <<<"$out"
check "another release: the refusal says a list replaces the default" grep -q -F 'list replaces the default' <<<"$out"
# One refusal gives every setting the release name needs, so that it is not found one install at a time.
for want in 'aigw.gateway.controller.controlPlane.host: other:9243' 'controlPlane.token.secretName: other-gateway-token' \
	'tls.secret.name: other-gateway-listener-tls' 'encryptionKeys.secretName: other-gateway-encryption-key' \
	'uri: http://other:8080/auth/external/jwks.json' 'mcpauth_v1.gatewayhost: other-aigw-gateway-runtime'; do
	check "another release: the first refusal gives $want" grep -q -F "$want" <<<"$out"
done
refuses "API port drift: the refusal says a list replaces the default" 'list replaces the default' --set service.port=8000
keymanager="$(awk '/^ *\[\[policy_configurations\.jwtauth_v1\.keymanagers\]\]/{s=1;next} /^ *\[/{s=0} s' <<<"$other")"
check "another release: ACP's key manager keeps its issuer" grep -q 'issuer = "acp"' <<<"$keymanager"
check "another release: ACP's key manager keeps its name" grep -q 'name = "acp"' <<<"$keymanager"

# The other two settings alone are not enough: the four names are for the release acp.
two="$(mktemp -p "$work")"
release_values other >"$two"
out="$(helm template other "$chart" -f "$two" 2>&1 || true)"
if helm template other "$chart" -f "$two" >/dev/null 2>&1; then bad "another release without the four names: rendered"; else ok; fi
check "another release: the refusal names the host setting" grep -q -F 'aigw.gateway.controller.controlPlane.host' <<<"$out"
for want in 'other:9243' 'other-gateway-token' 'other-gateway-listener-tls' 'other-gateway-encryption-key'; do
	check "another release: the refusal gives $want" grep -q -F "$want" <<<"$out"
done
# One name still the default for acp is refused as well, and only that one is named.
one="$(helm template other "$chart" -f "$two" -f "$work/other-names.yaml" --set aigw.gateway.controller.encryptionKeys.secretName=acp-gateway-encryption-key 2>&1 || true)"
check "another release: a name still acp's is refused" grep -q -F 'the defaults in values.yaml are release acp' <<<"$one"
check "another release: the refusal names that setting" grep -q -F 'other-gateway-encryption-key' <<<"$one"
none "another release: the names already set are not listed" "$one" -F 'other-gateway-token'
# A listener certificate Secret of your own is not asked for; the rest still is.
mine="$(helm template other "$chart" -f "$two" --set aigw.gateway.controller.tls.secret.name=my-tls 2>&1 || true)"
check "another release: an own listener Secret is fine, the rest is not" grep -q -F 'the defaults in values.yaml are release acp' <<<"$mine"
none "another release: an own listener Secret is not listed" "$mine" -F 'other-gateway-listener-tls'

# --- the init Job writes only ACP's Secrets and the token --------
init="$(doc "$other" Job other-init)"
check "init: token" grep -q 'create other-gateway-token generic' <<<"$init"
none "init: no gateway key or certificate" "$init" -e encryption-key -e listener-tls -e 'openssl req'
check "init: admin" grep -q 'create other-admin generic' <<<"$init"
check "init: secrets" grep -q 'create other-secrets generic' <<<"$init"

# --- an own vhost needs the listener host ----------------------------------
refuses "own vhost without the listener host" gatewayhost --set aiGateway.defaultGateway.vhost=https://gw.example.com
one_value vhost.yaml 'aigw:
  gateway:
    config:
      policy_configurations:
        mcpauth_v1: {gatewayhost: gw.example.com}'
own="$(helm template acp "$chart" --set aiGateway.defaultGateway.vhost=https://gw.example.com -f "$work/vhost.yaml")"
check "own vhost" grep -q 'default_gateway_vhost: https://gw.example.com' <<<"$own"
check "own vhost: listener host" grep -q 'gatewayhost = "gw.example.com"' <<<"$own"

# --- ACP's internal certificate ----------------------------------
tls="$(helm template acp "$chart" --set internalTls.existingSecret=acp-int -f "$chart/ci/internal-ca-values.yaml")"
dep="$(doc "$tls" Deployment acp)"
check "internalTls: mounted" grep -q 'secretName: acp-int' <<<"$dep"
check "internalTls: cert dir" grep -q 'value: /etc/acp-internal-tls' <<<"$(grep -A1 'name: INTERNAL_SERVER_CERT_DIR' <<<"$dep")"
check "internalTls: cert.pem" grep -q 'path: cert.pem' <<<"$dep"
check "internalTls: gateway verifies" test "$(cpskip "$tls")" = false
check "internalTls: gateway trusts the CA" grep -q 'secretName: acp-ca' <<<"$(doc "$tls" Deployment acp-aigw-controller)"
check "internalTls: the runtime trusts the CA too" grep -q 'secretName: acp-ca' <<<"$(doc "$tls" Deployment acp-aigw-gateway-runtime)"
none "internalTls off: no cert dir" "$(doc "$other" Deployment other)" INTERNAL_SERVER_CERT_DIR

# --- the internal server behind an Ingress ---------------------------------
ing="$(helm template acp "$chart" --set ingress.internal.enabled=true --set ingress.internal.host=acp-internal.example.com)"
check "ingress.internal: rule" grep -q 'host: "acp-internal.example.com"' <<<"$(doc "$ing" Ingress acp-internal)"
check "ingress.internal: backend" grep -q 'name: internal' <<<"$(doc "$ing" Ingress acp-internal)"
refuses "ingress.internal needs a host" ingress.internal.host --set ingress.internal.enabled=true

# --- mode=gateway: the same chart runs one gateway for an ACP elsewhere ----
edge="$(helm template gw "$chart" -n gw -f "$gwci")"
check "gateway mode: rendered" test -n "$edge"
none "gateway mode: no ACP" "$(names "$edge")" -E '^(Deployment|Service|ConfigMap|PersistentVolumeClaim|Job) gw(-config|-data|-init)?$'
none "gateway mode: no init Job" "$(names "$edge")" -x 'Job gw-init'
check "gateway mode: controller" grep -qx 'Deployment gw-aigw-controller' <<<"$(names "$edge")"
check "gateway mode: runtime" grep -qx 'Deployment gw-aigw-gateway-runtime' <<<"$(names "$edge")"
check "gateway mode: Secrets hook" grep -qx 'Job gw-gateway-secrets' <<<"$(names "$edge")"
check "gateway mode: connects to the remote ACP" grep -qx '    host = "acp.acp.svc:9243"' <<<"$edge"
check "gateway mode: verifies it" test "$(cpskip "$edge")" = false
check "gateway mode: trusts the CA" grep -q 'secretName: acp-ca' <<<"$(doc "$edge" Deployment gw-aigw-controller)"
check "full mode: the bundled hop skips verification" test "$(cpskip "$other")" = true
one_value host.yaml 'aigw: {gateway: {controller: {controlPlane: {host: "acp:9243"}}}}'
one_value jwks.yaml 'aigw: {gateway: {config: {policy_configurations: {jwtauth_v1: {keymanagers: [{issuer: acp, name: acp, jwks: {remote: {uri: "http://acp:8080/auth/external/jwks.json", skipTlsVerify: false}}}]}}}}}'
one_value token.yaml 'aigw: {gateway: {controller: {controlPlane: {token: {secretName: acp-gateway-token}}}}}'
one_value gwhost.yaml 'aigw: {gateway: {config: {policy_configurations: {mcpauth_v1: {gatewayhost: acp-aigw-gateway-runtime}}}}}'
refuses_gw() { # refuses_gw <description> <text> <extra values file or --set args...>
	local what="$1" want="$2" out
	shift 2
	if out="$(helm template gw "$chart" -n gw -f "$gwci" "$@" 2>&1)"; then
		bad "$what: rendered"
	elif [[ "$out" != *"$want"* ]]; then
		bad "$what: the error does not name $want: $out"
	else
		ok
	fi
}
refuses_gw "gateway mode: needs the control plane host" controlPlane.host -f "$work/host.yaml"
refuses_gw "gateway mode: needs the key set" keymanagers -f "$work/jwks.yaml"
refuses_gw "gateway mode: needs a token" controlPlane.token -f "$work/token.yaml"
refuses_gw "gateway mode: needs the listener host" gatewayhost -f "$work/gwhost.yaml"
refuses_gw "gateway mode: the listener certificate Secret is named for the release" gw-gateway-listener-tls --set aigw.gateway.controller.tls.secret.name=acp-gateway-listener-tls
refuses_gw "gateway mode: the encryption key Secret is named for the release" gw-gateway-encryption-key --set aigw.gateway.controller.encryptionKeys.secretName=acp-gateway-encryption-key
refuses_gw "gateway mode: the default listener host is refused under another aigw.nameOverride" gatewayhost -f "$work/gwhost.yaml" --set aigw.nameOverride=edgegw
refuses_gw "gateway mode: verifies ACP's certificate" insecure_skip_verify --set aigw.gateway.config.controller.controlplane.insecure_skip_verify=true
refuses_gw "gateway mode: needs the gateway" aigw.enabled --set aigw.enabled=false
refuses_gw "gateway mode: no console Ingress" ingress.enabled --set ingress.enabled=true
# The token Secret is yours: nothing takes a token and writes it into a Job, where anyone who can read the Job sees it.
# The hook only checks that the Secret is there.
tok="$(helm template gw "$chart" -n gw -f "$gwci" --set aigw.registrationToken=tok-123-abc)"
none "gateway mode: a token value is not rendered into any object" "$tok" -F tok-123-abc
none "gateway mode: the hook does not write the token Secret" "$(doc "$tok" Job gw-gateway-secrets)" -e 'kubectl apply' -e 'dry-run' -e 'name: TOKEN'
check "gateway mode: the hook checks the token Secret is there" grep -q 'if ! exists gw-token' <<<"$(doc "$tok" Job gw-gateway-secrets)"
check "gateway mode: the hook reads the token under the key token" grep -q -F "jsonpath=\"{.data['token']}\"" <<<"$(doc "$tok" Job gw-gateway-secrets)"
keyed="$(helm template gw "$chart" -n gw -f "$gwci" --set aigw.gateway.controller.controlPlane.token.key=my.key)"
check "gateway mode: the hook reads the token under the key it is given, a dot escaped" grep -q -F "jsonpath=\"{.data['my\\.key']}\"" <<<"$(doc "$keyed" Job gw-gateway-secrets)"
check "gateway mode: the hook names the key when it is missing" grep -q -F -e 'has no value under the key my.key' <<<"$(doc "$keyed" Job gw-gateway-secrets)"
check "gateway mode: an explicit <release>-gateway-token Secret is fine" helm template gw "$chart" -n gw -f "$gwci" \
	--set 'aigw.gateway.controller.controlPlane.token.secretName=gw-gateway-token' >/dev/null
# The Service name limit holds in mode gateway too: the runtime Service is <release>-aigw-gateway-runtime.
check "gateway mode: a release of 42 characters renders" helm template "$long" "$chart" -n gw -f "$gwci" >/dev/null
out="$(helm template "$toolong43" "$chart" -n gw -f "$gwci" 2>&1 || true)"
check "gateway mode: a release of 43 characters is refused for the Service name limit" grep -q 'over the 63 characters' <<<"$out"
# In mode full the unverified hop is for this release's own Service only: any other host is verified.
refuses "mode full: a control plane elsewhere is verified" insecure_skip_verify --set aigw.gateway.controller.controlPlane.host=other.example.com:9243
check "mode full: a control plane elsewhere renders once it is verified" helm template acp "$chart" \
	--set aigw.gateway.controller.controlPlane.host=other.example.com:9243 \
	--set aigw.gateway.config.controller.controlplane.insecure_skip_verify=false >/dev/null
check "mode full: this release's Service by its full name is still unverified" helm template acp "$chart" -n acp \
	--set aigw.gateway.controller.controlPlane.host=acp.acp.svc:9243 >/dev/null
refuses "mode full: a host that only starts with this release's Service name is verified" insecure_skip_verify \
	--set aigw.gateway.controller.controlPlane.host=acp.example.com:9243
check "mode full: this release's Service by its cluster.local name is still unverified" helm template acp "$chart" -n acp \
	--set aigw.gateway.controller.controlPlane.host=acp.acp.svc.cluster.local:9243 >/dev/null
refuses "mode full: a host that only starts with this release's full Service name is verified" insecure_skip_verify -n acp \
	--set aigw.gateway.controller.controlPlane.host=acp.acp.svc.example.com:9243
# In mode full the init Job writes <release>-gateway-token and the hook looks for the name the gateway reads: any other name
# would leave the hook waiting for a Secret nobody writes. (The default of release acp is named with the other defaults.)
refuses "mode full: a token Secret the init Job does not write is refused" acp-gateway-token \
	--set aigw.gateway.controller.controlPlane.token.secretName=mine
if out="$(render other --namespace ns --set aigw.gateway.controller.controlPlane.token.secretName=mine 2>&1)"; then
	bad "mode full: another release: a token Secret the init Job does not write: rendered"
else
	ok
fi
check "mode full: another release: the refusal names the Secret the init Job writes" grep -q -F 'other-gateway-token' <<<"$out"
check "mode full: the bundled gateway off: the token Secret name is not checked" helm template acp "$chart" \
	--set aigw.enabled=false --set aigw.gateway.controller.controlPlane.token.secretName=mine >/dev/null
check "gateway mode: any token Secret name is fine" helm template gw "$chart" -n gw -f "$gwci" \
	--set aigw.gateway.controller.controlPlane.token.secretName=edge-token >/dev/null
# The init Job writes the gateway's token under the key token, and the gateway reads the key it is given.
refuses "mode full: a token key the init Job does not write is refused" controlPlane.token.key \
	--set aigw.gateway.controller.controlPlane.token.key=my-key
check "mode full: the key token is fine" helm template acp "$chart" --set aigw.gateway.controller.controlPlane.token.key=token >/dev/null
check "mode full: the bundled gateway off: the token key is not checked" helm template acp "$chart" \
	--set aigw.enabled=false --set aigw.gateway.controller.controlPlane.token.key=my-key >/dev/null
check "gateway mode: any token key is fine" helm template gw "$chart" -n gw -f "$gwci" \
	--set aigw.gateway.controller.controlPlane.token.key=my-key >/dev/null
refuses "unknown mode" mode --set mode=nope
# NOTES.txt is not part of helm template; a client-side dry run prints it without a cluster.
notes="$(KUBECONFIG=/nonexistent helm install gw "$chart" -n gw -f "$gwci" --dry-run=client 2>&1)"
check "gateway mode: the notes name the Secrets the hook keeps" grep -q -F -- "The gw-gateway-encryption-key and gw-gateway-listener-tls Secrets stay after helm uninstall" <<<"$notes"

# The release notes send readers to a README section by name: it has to exist.
section="$(sed -n 's/.*has the full file under \\"\([^\\]*\)\\".*/\1/p' "$REPO_ROOT/.github/scripts/release-body.sh")"
check "release notes: cite a README section" test -n "$section"
check "release notes: the README section they cite exists" grep -q -x -F "## $section" "$chart/README.md"

echo "test-acp-chart: $pass passed, $fail failed"
test "$fail" -eq 0
