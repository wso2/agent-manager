#!/usr/bin/env bash
# test-gateway-chart.sh — renders the AI Gateway chart (deployments/helm/gateway)
# with helm template and checks what it renders: names that follow the release,
# the settings it refuses, how it trusts Agent Manager, and the Secrets hook.
#
# Needs helm. Runs from any directory; changes nothing.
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

render() { # render <release> [helm args]: the rendered manifests
	local release="$1"
	shift
	helm template "$release" "$chart" "${base[@]}" "$@"
}

# none <description> <text> <grep args...>: the text has no match
none() {
	local what="$1" text="$2"
	shift 2
	if grep -q "$@" <<<"$text"; then bad "$what"; else ok; fi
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
check "names-follow-release: fullnameOverride" grep -qx 'Deployment edge-controller' <<<"$(names "$(render gw-a --set fullnameOverride=edge)")"

# --- controlPlane.url ------------------------------------------------------
refuses "controlplane-url-required" controlPlane.url \
	--set amp.jwksUrl=https://amp.example.com/auth/external/jwks.json --set listener.host=gw
for url in amp:9243 http://amp:9243 https://amp:9243/x https://amp; do
	refuses "controlplane-url-rejects $url" controlPlane.url \
		--set "controlPlane.url=$url" --set amp.jwksUrl=https://amp.example.com/auth/external/jwks.json --set listener.host=gw
done
check "controlplane-host" grep -qx '    host = "amp.example.com:9243"' <<<"$(toml "$a")"
check "controlplane-url-tpl" grep -qx '    host = "gw-a.ns.svc:9243"' \
	<<<"$(toml "$(render gw-a --namespace ns --set 'controlPlane.url=https://{{ .Release.Name }}.{{ .Release.Namespace }}.svc:9243')")"

# --- trust -----------------------------------------------------------------
check "trust-default-system-store: verify" grep -qx '    insecure_skip_verify = false' <<<"$(toml "$a")"
none "trust-default-system-store: no CA" "$a" -e SSL_CERT_DIR -e controlplane-ca
ca="$(render gw-a --set controlPlane.caSecret=amp-ca)"
check "trust-ca-secret: volume" grep -q 'secretName: "amp-ca"' <<<"$ca"
check "trust-ca-secret: mounted" grep -q 'mountPath: /etc/gateway/controlplane-ca' <<<"$ca"
check "trust-ca-secret: trusted" grep -q 'value: "/etc/ssl/certs:/etc/gateway/controlplane-ca"' <<<"$ca"
check "trust-ca-secret: still verifies" grep -qx '    insecure_skip_verify = false' <<<"$(toml "$ca")"
skip="$(render gw-a --set controlPlane.insecureSkipVerify=true)"
check "trust-skip-explicit" grep -qx '    insecure_skip_verify = true' <<<"$(toml "$skip")"
check "trust-skip-explicit: jwks" grep -q 'skipTlsVerify = true' <<<"$(toml "$skip")"
check "trust-default: jwks verified" grep -q 'skipTlsVerify = false' <<<"$(toml "$a")"

# --- key managers ----------------------------------------------------------
refuses "jwks-required" amp.jwksUrl --set controlPlane.url=https://amp:9243 --set listener.host=gw
check "jwks-keymanager issuer" grep -q 'issuer = "agent-manager-service"' <<<"$(toml "$a")"
check "jwks-keymanager uri" grep -q 'uri = "https://amp.example.com/auth/external/jwks.json"' <<<"$(toml "$a")"
none "thunder-optional: absent" "$(toml "$a")" ThunderKeyManager
th="$(toml "$(render gw-a --set thunder.issuer=https://thunder.example.com/oauth2/token --set thunder.jwksUrl=https://thunder.example.com/oauth2/jwks)")"
check "thunder-optional: present" grep -q 'name = "ThunderKeyManager"' <<<"$th"
check "thunder-optional: issuer" grep -q 'issuer = "https://thunder.example.com/oauth2/token"' <<<"$th"
check "thunder-optional: jwks" grep -q 'uri = "https://thunder.example.com/oauth2/jwks"' <<<"$th"
refuses "thunder-optional: issuer alone" thunder.jwksUrl "${base[@]}" --set thunder.issuer=https://thunder.example.com/oauth2/token
refuses "thunder-optional: jwks alone" thunder.issuer "${base[@]}" --set thunder.jwksUrl=https://thunder.example.com/oauth2/jwks
refuses "listener-host-required" listener.host --set controlPlane.url=https://amp:9243 --set amp.jwksUrl=http://amp:8080/j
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

echo "test-gateway-chart: $pass passed, $fail failed"
test "$fail" -eq 0
