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

# test-observability-chart.sh — renders the observability data plane's chart
# (deployments/helm/observability-plane) with helm template and checks what it
# renders: the names, the init Job and the Secrets it writes, the settings it
# hands init, each workload's mounts and images, both ClickHouse modes, the
# evaluation runner, and the values it refuses. It also checks the init Job's signing key with openssl.
#
# Needs helm, jq and openssl. Changes nothing. Runs from any directory.
set -euo pipefail

REPO_ROOT="$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
chart="$REPO_ROOT/deployments/helm/observability-plane"
defaults="$chart/ci/default-values.yaml"
external="$chart/ci/external-values.yaml"
runner="$chart/ci/runner-values.yaml"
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
	if out="$(helm template observability-plane "$chart" "$@" 2>&1)"; then
		bad "$what: rendered"
	elif [[ "$out" != *"$want"* ]]; then
		bad "$what: the error does not name $want: $out"
	else
		ok
	fi
}
names() { # names <manifests>: "<kind> <metadata.name>" for each object
	awk '/^kind:/{k=$2} /^metadata:/{m=1; next} m && /^  name:/{print k, $2; m=0} /^[^ ]/ && !/^metadata:/{m=0}' <<<"$1"
}
doc() { # doc <manifests> <kind> <name>: one object's document
	awk -v k="kind: $2" -v n="  name: $3" 'BEGIN{RS="\n---\n"} index($0, "\n" k "\n") && index($0, "\n" n "\n")' <<<"$1"
}
raw_settings() { # raw_settings <manifests>: the observability.yaml the init Job hands init
	grep -A1 'name: SETTINGS' <<<"$1" | sed -n 's/^ *value: //p' | jq -r .
}
settings() { # settings <manifests>: that file, each setting on a line as its dotted key
	raw_settings "$1" | awk '/^[a-z_]+:$/{sec=substr($0, 1, length($0)-1); next} /^  [^ ]/{sub(/^  /, ""); print sec "." $0; next} {print}'
}

def="$(helm template observability-plane "$chart" -n observability -f "$defaults")"
ext="$(helm template obs "$chart" -n observability -f "$external")"

# --- names follow the release ----------------------------------------------
for n in "Deployment observability-plane-controller" "Deployment observability-plane-collector" \
	"StatefulSet observability-plane-clickhouse" "Service observability-plane-clickhouse" \
	"Service observability-plane-controller" "Service observability-plane-collector" \
	"Job observability-plane-init" "Job observability-plane-migrate-1" \
	"PersistentVolumeClaim observability-plane-controller-data"; do
	check "names: $n" grep -qx "$n" <<<"$(names "$def")"
done
check "names: another release" grep -qx 'Deployment obs-observability-plane-controller' <<<"$(names "$ext")"
long="$(printf 'a%.0s' $(seq 53))"
lr="$(helm template "$long" "$chart" -f "$defaults")"
toolong="$(names "$lr" | awk 'length($2) > 63' | tr '\n' ' ')"
check "names fit 63 for the longest release: $toolong" test -z "$toolong"
sts="$(names "$lr" | awk '$1 == "StatefulSet" {print $2}')"
check "the bundled ClickHouse's volume name fits 63 ($sts)" test "$(printf 'data-%s-0' "$sts" | wc -c)" -le 63
none "Helm renders no Secret: the init Job writes them" "$(names "$def")$(names "$ext")" -E '^Secret '

# --- the init Job --------------------------------------------------------------
init="$(doc "$def" Job observability-plane-init)"
check "init: a pre-install, pre-upgrade and pre-rollback hook" grep -q 'helm.sh/hook: pre-install,pre-upgrade,pre-rollback' <<<"$init"
check "init: its account is there for each of its hooks" \
	test "$(grep -c 'helm.sh/hook: pre-install,pre-upgrade,pre-rollback' <<<"$def")" = 4
for d in controller migrate store collector runner; do
	check "init: writes observability-plane-$d-files" grep -q "save observability-plane-$d-files $d\$" <<<"$init"
done
for d in controller migrate collector; do
	check "init: keeps the $d passwords" grep -q "restore $d observability-plane-$d-files\$" <<<"$init"
done
check "init: keeps the runner token" grep -q "kubectl get secret observability-plane-controller-files -o json >/work/secret.json" <<<"$init"
check "init: makes the signing key once" grep -q 'kept Secret observability-plane-signing-key' <<<"$init"
check "init: the encryption key in the same Secret" grep -q -- '--from-file=encryption-key=/tmp/encryption-key' <<<"$init"
none "init: never reads the signing key" "$init" 'kubectl get secret observability-plane-signing-key'
check "init: runs observability-controller init" grep -q 'exec observability-controller init /work/out --config /work/observability.yaml' <<<"$init"
role="$(doc "$def" Role observability-plane-init)"
check "init: reads and updates only its Secrets" grep -q 'resourceNames: \[observability-plane-controller-files, observability-plane-migrate-files, observability-plane-store-files, observability-plane-collector-files, observability-plane-runner-files\]' <<<"$role"
check "init: its account is a hook" grep -q 'helm.sh/hook-weight: "-10"' <<<"$(doc "$def" ServiceAccount observability-plane-init)"

# The settings init gets: the values' config, with what the chart knows.
s="$(settings "$def")"
check "settings: the channel on the internal URL" grep -qx 'controller.channel_url: wss://acp.acp.svc:9243/api/internal/v1/ws/observability/connect' <<<"$s"
check "settings: the credential's file" grep -qx 'controller.credential_file: /acp/credential/credential' <<<"$s"
check "settings: the certificate is checked" grep -qx 'controller.core_insecure_skip_verify: "false"' <<<"$s"
check "settings: the collector reads observability-controller's Service" grep -qx 'collector.keys_url: http://observability-plane-controller:8080/keys' <<<"$s"
check "settings: the bundled ClickHouse" grep -qx 'clickhouse.url: http://observability-plane-clickhouse:8123' <<<"$s"
check "settings: config's keys" grep -qx 'controller.keys_url: http://acp.acp.svc:8080/auth/external/jwks.json' <<<"$s"
none "settings: no empty key" "$s" -E ': ""$'
# Nested under each key's section, as observability.yaml is written.
r="$(raw_settings "$def")"
check "settings: nested under controller" grep -qx 'controller:' <<<"$r"
check "settings: a key under its section" grep -qx '  keys_url: http://acp.acp.svc:8080/auth/external/jwks.json' <<<"$r"
none "settings: no dotted key" "$r" -E '^[a-z_]+\.[a-z_]+:'
check "settings: a moved port follows" grep -qx 'collector.keys_url: http://observability-plane-controller:9090/keys' \
	<<<"$(settings "$(helm template observability-plane "$chart" -f "$defaults" --set controller.service.port=9090)")"
skip="$(helm template observability-plane "$chart" -f "$defaults" --set agentManager.caSecret= --set agentManager.insecureSkipVerify=true)"
check "settings: insecureSkipVerify" grep -qx 'controller.core_insecure_skip_verify: "true"' <<<"$(settings "$skip")"

# The signing key it makes is a P-256 key in PKCS #8, as observability-controller reads it.
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
sh -c '. "$1"; umask 077; signing_key "$2"' _ "$chart/files/signing-key.sh" "$work/key.pem"
check "signing key: PKCS #8 PEM" test "$(head -1 "$work/key.pem")" = '-----BEGIN PRIVATE KEY-----'
check "signing key: P-256" grep -q 'ASN1 OID: prime256v1' <<<"$(openssl pkey -in "$work/key.pem" -noout -text 2>&1)"
check "signing key: no file left beside it" test "$(ls "$work")" = key.pem
sh -c '. "$1"; umask 077; encryption_key "$2"' _ "$chart/files/signing-key.sh" "$work/encryption-key"
check "encryption key: 32 bytes in base64" test "$(base64 -d <"$work/encryption-key" | wc -c | tr -d ' ')" = 32

# --- the schema Job ------------------------------------------------------------
mig="$(doc "$def" Job observability-plane-migrate-1)"
none "migrate: not a hook, so it runs beside the bundled ClickHouse" "$mig" helm.sh/hook
check "migrate: reads only its own Secret" grep -q 'secretName: observability-plane-migrate-files' <<<"$mig"
check "migrate: one volume" test "$(grep -c 'secretName:' <<<"$mig")" = 1
check "migrate: tries again until the store answers" grep -q 'until observability-controller migrate --config /acp/migrate/settings.yaml' <<<"$mig"

# --- observability-controller ----------------------------------------------------------
q="$(doc "$def" Deployment observability-plane-controller)"
check "controller: its files" grep -q 'secretName: observability-plane-controller-files' <<<"$q"
check "controller: the signing key every copy mounts" grep -q 'secretName: observability-plane-signing-key' <<<"$q"
check "controller: the credential" grep -q 'secretName: observability-controller-credential' <<<"$q"
check "controller: ACP's CA" grep -q 'secretName: acp-ca' <<<"$q"
check "controller: trusts the CA beside the system's" grep -q 'value: /acp/core-ca' <<<"$(grep -A1 'name: SSL_CERT_DIR' <<<"$q")"
check "controller: read-only root" grep -q 'readOnlyRootFilesystem: true' <<<"$q"
none "controller: no other reader's Secret" "$q" -E 'secretName: observability-plane-(migrate|store|collector|runner)-files'
q2="$(doc "$skip" Deployment observability-plane-controller)"
none "controller: no CA unless named" "$q2" -e SSL_CERT_DIR -e core-ca
check "controller: SQLite on its volume" grep -q 'claimName: observability-plane-controller-data' <<<"$q"
check "controller: the volume at the database's folder" grep -q 'mountPath: /acp/data$' <<<"$q"
check "controller: a writable folder for its organizations list" grep -q 'mountPath: /acp/state$' <<<"$q"
check "controller: one copy holds the volume at a time" grep -q 'type: Recreate' <<<"$q"
check "controller: the volume outlives the release" grep -q 'helm.sh/resource-policy: keep' <<<"$(doc "$def" PersistentVolumeClaim observability-plane-controller-data)"
pg=(--set 'controller.database.url=postgres://pg.db.svc:5432/obs?sslmode=verify-full' --set controller.database.user=obs --set controller.database.existingSecret=obs-db)
pgdef="$(helm template observability-plane "$chart" -f "$defaults" "${pg[@]}" --set controller.replicas=3)"
pgq="$(doc "$pgdef" Deployment observability-plane-controller)"
check "controller: replicas" grep -q 'replicas: 3' <<<"$pgq"
check "controller: PostgreSQL's password from its Secret" grep -q 'secretName: obs-db' <<<"$pgq"
check "controller: PostgreSQL's password file" grep -q 'value: /acp/database/password' <<<"$(grep -A1 'name: MODULE_OBSERVABILITY_CONTROLLER_DATABASE_PASSWORD_FILE' <<<"$pgq")"
none "controller: no volume with PostgreSQL" "$pgq" -e 'mountPath: /acp/data$' -e Recreate
check "controller: a writable folder for its organizations list with PostgreSQL" grep -q 'mountPath: /acp/state$' <<<"$pgq"
none "controller: no claim with PostgreSQL" "$(names "$pgdef")" '^PersistentVolumeClaim '
check "settings: PostgreSQL's URL" grep -qx 'controller.database_url: postgres://pg.db.svc:5432/obs?sslmode=verify-full' <<<"$(settings "$pgdef")"
check "settings: PostgreSQL's login" grep -qx 'controller.database_user: obs' <<<"$(settings "$pgdef")"
none "settings: no database without its URL" "$s" controller.database
check "controller: the credential's key" grep -q 'key: token' \
	<<<"$(doc "$(helm template observability-plane "$chart" -f "$defaults" --set agentManager.credential.key=token)" Deployment observability-plane-controller)"

# --- the collector ----------------------------------------------------------------
c="$(doc "$def" Deployment observability-plane-collector)"
check "collector: waits for the keys URL" grep -q 'value: "http://observability-plane-controller:8080/keys"' <<<"$c"
check "collector: its files" grep -q 'secretName: observability-plane-collector-files' <<<"$c"
check "collector: the gateway port" grep -A1 -q 'name: otlp-gateway' <<<"$c"
check "collector: the gateway port is 4319" grep -q 'containerPort: 4319' <<<"$c"
cs="$(doc "$def" Service observability-plane-collector)"
check "collector service: the gateway port" grep -A1 -q 'name: otlp-gateway' <<<"$cs"
check "collector service: 4319 by default" grep -q 'port: 4319' <<<"$cs"
check "collector service: a moved gateway port" grep -q 'port: 14319' \
	<<<"$(doc "$(helm template observability-plane "$chart" -f "$defaults" --set collector.service.gatewayPort=14319)" Service observability-plane-collector)"
none "collector: no other reader's Secret" "$c" -E 'secretName: observability-plane-(controller|migrate|store|runner)-files|signing-key'

# --- the evaluation runner ---------------------------------------------------------
none "runner: off by default" "$(names "$def")" -E '^(Deployment observability-plane-runner|Service observability-plane-controller-runner)$'
run="$(helm template observability-plane "$chart" -n observability -f "$runner")"
r="$(doc "$run" Deployment observability-plane-runner)"
check "runner: asks the runner port's Service" grep -q 'value: "http://observability-plane-controller-runner:8081"' <<<"$(grep -A1 'name: EVALUATION_CONTROLLER_URL' <<<"$r")"
check "runner: reads the token from its file" grep -q 'value: /acp/runner/runner-token' <<<"$(grep -A1 'name: EVALUATION_RUNNER_TOKEN_FILE' <<<"$r")"
check "runner: the runners' Secret" grep -q 'secretName: observability-plane-runner-files' <<<"$r"
check "runner: no other Secret" test "$(grep -c 'secretName:' <<<"$r")" = 1
check "runner: the token file is its owner's alone" grep -q 'defaultMode: 0400' <<<"$r"
none "runner: no fsGroup, which would open the token file to the group" "$r" fsGroup
check "runner: only SETUID, SETGID and KILL" grep -q 'add: \[SETUID, SETGID, KILL\]' <<<"$r"
check "runner: every container drops the rest" test "$(grep -c 'drop: \[ALL\]' <<<"$r")" = 2
check "runner: no privilege escalation" test "$(grep -c 'allowPrivilegeEscalation: false' <<<"$r")" = 2
check "runner: read-only root" test "$(grep -c 'readOnlyRootFilesystem: true' <<<"$r")" = 2
check "runner: no service account token" grep -q 'automountServiceAccountToken: false' <<<"$r"
check "runner: /sandbox gets its owner before the runner starts" grep -q 'chown 47110:47110 /sandbox' <<<"$r"
check "runner: the owner's container has CHOWN only" grep -q 'add: \[CHOWN\]' <<<"$r"
check "runner: /tmp, /sandbox and /dev/mqueue in memory" test "$(grep -c 'medium: Memory' <<<"$r")" = 3
check "runner: /dev/mqueue is read-only" grep -q 'readOnly: true' <<<"$(grep -A1 'mountPath: /dev/mqueue' <<<"$r")"
check "runner: a memory limit" grep -q 'memory: 1Gi' <<<"$r"
rs="$(doc "$run" Service observability-plane-controller-runner)"
check "runner service: the runner port" grep -q 'targetPort: runner' <<<"$rs"
check "runner service: selects observability-controller" grep -q 'app.kubernetes.io/component: controller' <<<"$rs"
check "controller: names the runner port" grep -q 'containerPort: 8081' <<<"$q"
none "controller service: no runner port" "$(doc "$run" Service observability-plane-controller)" 8081
runlb="$(helm template obs "$chart" -n observability -f "$external" --set runner.enabled=true --set controller.service.type=LoadBalancer)"
check "runner service: ClusterIP whatever observability-controller's is" grep -q 'type: ClusterIP' <<<"$(doc "$runlb" Service obs-observability-plane-controller-runner)"
none "ingress: none names the runner port" "$(doc "$runlb" Ingress obs-observability-plane-controller)$(doc "$runlb" Ingress obs-observability-plane-collector)" -e runner -e 8081
renv="$(doc "$(helm template observability-plane "$chart" -f "$runner" --set runner.replicas=3 \
	--set 'runner.extraEnv[0].name=EVALUATION_RUNNER_CUSTOM_CODE' --set-string 'runner.extraEnv[0].value=off')" Deployment observability-plane-runner)"
check "runner: replicas" grep -q 'replicas: 3' <<<"$renv"
check "runner: more settings" grep -q 'value: "off"' <<<"$(grep -A1 'name: EVALUATION_RUNNER_CUSTOM_CODE' <<<"$renv")"
rimg="$(helm template observability-plane "$chart" -f "$runner" --set runner.image.repository=r/runner --set runner.image.tag=t5)"
check "runner: its image from the values" test "$(grep -c 'image: "r/runner:t5"' <<<"$rimg")" = 2

# --- the bundled ClickHouse ------------------------------------------------------
ch="$(doc "$def" StatefulSet observability-plane-clickhouse)"
check "clickhouse: the users file" grep -q 'subPath: users.xml' <<<"$ch"
check "clickhouse: no other reader's Secret" test "$(grep -c 'secretName:' <<<"$ch")" = 1

# --- images ---------------------------------------------------------------------
img="$(helm template observability-plane "$chart" -f "$defaults" \
	--set image.repository=r/obs --set image.tag=t1 --set collector.image.repository=r/col --set collector.image.tag=t2 \
	--set clickhouse.image.repository=r/ch --set clickhouse.image.tag=t3 --set initJob.image.repository=r/kubectl --set initJob.image.tag=t4)"
images="$(sed -n 's/^ *image: "\(.*\)"$/\1/p' <<<"$img" | sort -u | tr '\n' ' ')"
check "images: every workload's from the values ($images)" test "$images" = "r/ch:t3 r/col:t2 r/kubectl:t4 r/obs:t1 "

# --- a change restarts the workloads --------------------------------------------
sum() { sed -n 's/^ *checksum\/settings: //p' <<<"$1" | sort -u; }
changed="$(helm template observability-plane "$chart" -f "$defaults" --set-string 'config.clickhouse.ttl_days=7')"
check "checksum: one per release" test "$(sum "$def" | wc -l | tr -d ' ')" = 1
check "checksum: follows the settings" test "$(sum "$def")" != "$(sum "$changed")"

# --- your own ClickHouse, and addresses outside the cluster ----------------------
none "external: no bundled ClickHouse" "$(names "$ext")" clickhouse
s="$(settings "$ext")"
check "external: its URL" grep -qx 'clickhouse.url: https://clickhouse.example.com:8443' <<<"$s"
check "external: the host shortcut" grep -qx 'controller.core_host: acp.example.com' <<<"$s"
eint="$(doc "$ext" Job obs-observability-plane-init)"
check "external: init takes its passwords" grep -q 'take controller reader-password' <<<"$eint"
check "external: init takes the scorer's password" grep -q 'take controller scorer-password' <<<"$eint"
none "external: init keeps no generated password" "$eint" 'restore controller'
check "external: init keeps the runner token" grep -q "kubectl get secret obs-observability-plane-controller-files -o json >/work/secret.json" <<<"$eint"
check "external: init may read its Secret" grep -q 'resourceNames: \[clickhouse-logins\]' <<<"$(doc "$ext" Role obs-observability-plane-init)"
check "ingress: observability-controller" grep -q 'host: "traces.example.com"' <<<"$(doc "$ext" Ingress obs-observability-plane-controller)"
check "ingress: the collector" grep -q 'name: otlp-http' <<<"$(doc "$ext" Ingress obs-observability-plane-collector)"
none "ingress: none by default" "$(names "$def")" '^Ingress '
lb="$(helm template observability-plane "$chart" -f "$defaults" --set controller.service.type=LoadBalancer --set collector.service.type=LoadBalancer)"
check "service: LoadBalancer" test "$(grep -c 'type: LoadBalancer' <<<"$lb")" = 2

# --- refused values -----------------------------------------------------------------
min=(--set agentManager.credential.existingSecret=c --set 'config.controller.keys_url=http://acp.acp.svc:8080/auth/external/jwks.json')
refuses "no internal URL" agentManager.internalUrl "${min[@]}"
refuses "an http internal URL" agentManager.internalUrl "${min[@]}" --set agentManager.internalUrl=http://acp.acp.svc:9243
refuses "an internal URL with a path" agentManager.internalUrl "${min[@]}" --set agentManager.internalUrl=https://acp.acp.svc:9243/x
refuses "no credential" agentManager.credential.existingSecret -f "$defaults" --set agentManager.credential.existingSecret=
refuses "a CA and no check" "set one" -f "$defaults" --set agentManager.insecureSkipVerify=true
refuses "no user keys" config.controller.keys_url -f "$defaults" --set 'config.controller.keys_url='
refuses "the chart's channel" "set agentManager.internalUrl" -f "$defaults" --set 'config.controller.channel_url=wss://x:1/y'
refuses "a flat dotted config key" "config.controller.allowed_origins is not a section" -f "$defaults" --set 'config.controller\.allowed_origins=https://x'
refuses "a config value that is no single value" "config.controller.public_url is not a single value" -f "$defaults" --set config.controller.public_url.x=https://x
refuses "a URL beside the bundled ClickHouse" clickhouse.bundled -f "$defaults" --set 'config.clickhouse.url=https://ch:8443'
refuses "logins beside the bundled ClickHouse" clickhouse.existingSecret -f "$defaults" --set clickhouse.existingSecret=x
refuses "your own ClickHouse without its URL" "set clickhouse.bundled=true" -f "$defaults" --set clickhouse.bundled=false --set clickhouse.existingSecret=x
refuses "your own ClickHouse without its logins" clickhouse.existingSecret -f "$external" --set clickhouse.existingSecret=
refuses "an Ingress without a host" controller.ingress.host -f "$defaults" --set controller.ingress.enabled=true
refuses "two copies on SQLite" controller.database.url -f "$defaults" --set controller.replicas=2
refuses "runners beside two copies" "runner.enabled is true and controller.replicas is 2" -f "$runner" --set controller.replicas=2 \
	--set 'controller.database.url=postgres://pg/obs' --set controller.database.user=obs --set controller.database.existingSecret=obs-db
check "runners beside one copy on PostgreSQL" test -n "$(helm template observability-plane "$chart" -f "$runner" --set controller.replicas=1 \
	--set 'controller.database.url=postgres://pg/obs' --set controller.database.user=obs --set controller.database.existingSecret=obs-db)"
refuses "PostgreSQL without its login" controller.database.existingSecret -f "$defaults" --set 'controller.database.url=postgres://pg/obs'
refuses "the chart's database file" "PersistentVolumeClaim" -f "$defaults" --set 'config.controller.database_file=/x'
refuses "the chart's encryption key" "encryption key" -f "$defaults" --set 'config.controller.encryption_key_file=/x'
check "an identity provider needs no keys URL" helm template observability-plane "$chart" -f "$defaults" \
	--set 'config.controller.keys_url=' --set 'config.controller.key_manager_issuer=https://idp.example.com' >/dev/null
check "an issuer with its keys address needs no keys URL" helm template observability-plane "$chart" -f "$defaults" \
	--set 'config.controller.keys_url=' --set 'config.controller.key_manager_issuer=my-idp' \
	--set 'config.controller.key_manager_jwks_url=https://idp.example.com/keys' >/dev/null
refuses "an issuer that is no URL, with no keys" config.controller.keys_url -f "$defaults" \
	--set 'config.controller.keys_url=' --set 'config.controller.key_manager_issuer=my-idp'
refuses "a keys address with file sign-in's issuer" config.controller.key_manager_issuer -f "$defaults" \
	--set 'config.controller.key_manager_jwks_url=https://idp.example.com/keys'
refuses "a password in config" "config.clickhouse.cleaner_password is a password" -f "$defaults" \
	--set 'config.clickhouse.cleaner_password=from-a-file'
refuses "an identity provider beside other issuers, with no keys address" config.controller.key_manager_jwks_url -f "$defaults" \
	--set 'config.controller.keys_url=' --set 'config.controller.key_manager_issuer=https://idp.example.com\,acp-file-auth'
check "an upper-case issuer URL is an identity provider" helm template observability-plane "$chart" -f "$defaults" \
	--set 'config.controller.keys_url=' --set 'config.controller.key_manager_issuer=HTTPS://idp.example.com' >/dev/null
check "blank issuers are not counted" helm template observability-plane "$chart" -f "$defaults" \
	--set 'config.controller.keys_url=' --set 'config.controller.key_manager_issuer=https://idp.example.com\, \,' >/dev/null

echo "== observability chart: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
