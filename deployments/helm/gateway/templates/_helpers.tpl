{{- /*
Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).

Choreo Labs LLC licenses this file to you under the Apache License,
Version 2.0 (the "License"); you may not use this file except
in compliance with the License.
You may obtain a copy of the License at

http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing,
software distributed under the License is distributed on an
"AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
KIND, either express or implied.  See the License for the
specific language governing permissions and limitations
under the License.
*/ -}}
{{- define "gateway.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
The release's base name, <release>-gateway, or fullnameOverride. Every object and
Secret name the chart uses derives from it, so two releases never share one, and a
gateway never shares one with the product chart of the same release name, whose
own objects are named <release>-*. (No shortcut for a release name that already
contains "gateway": gateway release amp-gateway beside product release amp would
then collide with the bundled gateway.) At most 47 characters, so the longest
suffix the chart adds (-controller-data) still fits Kubernetes' 63: a longer
name is cut to 41 and ends in a hash of the whole name, so two long releases
never share one.
*/}}
{{- define "gateway.fullname" -}}
{{- $name := .Values.fullnameOverride -}}
{{- if not $name -}}
{{- $name = printf "%s-%s" .Release.Name (default .Chart.Name .Values.nameOverride) -}}
{{- end -}}
{{- if gt (len $name) 47 -}}
{{- printf "%s-%s" ($name | trunc 41 | trimSuffix "-") (sha256sum $name | trunc 5) -}}
{{- else -}}
{{- $name | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "gateway.controllerName" -}}
{{- printf "%s-controller" (include "gateway.fullname" .) -}}
{{- end -}}

{{- define "gateway.runtimeName" -}}
{{- printf "%s-runtime" (include "gateway.fullname" .) -}}
{{- end -}}

{{/*
A Secret's name: <fullname>-<suffix>, for token, encryption-key, listener-tls, admin-credentials.
Usage: include "gateway.secretName" (list . "token")
*/}}
{{- define "gateway.secretName" -}}
{{- printf "%s-%s" (include "gateway.fullname" (index . 0)) (index . 1) -}}
{{- end -}}

{{/* A value that may hold a template, rendered in this chart's context. */}}
{{- define "gateway.tpl" -}}
{{- tpl (toString (default "" (index . 1))) (index . 0) -}}
{{- end -}}

{{/* The Secret the controller reads its registration token from. */}}
{{- define "gateway.tokenSecretName" -}}
{{- $existing := include "gateway.tpl" (list . .Values.controlPlane.token.existingSecret) -}}
{{- if $existing -}}{{- $existing -}}{{- else -}}{{- include "gateway.secretName" (list . "token") -}}{{- end -}}
{{- end -}}

{{/* The kubernetes.io/tls Secret the listener certificate comes from. */}}
{{- define "gateway.listenerSecretName" -}}
{{- $existing := include "gateway.tpl" (list . .Values.listener.tls.existingSecret) -}}
{{- if and $existing (not .Values.certManager.enabled) -}}{{- $existing -}}{{- else -}}{{- include "gateway.secretName" (list . "listener-tls") -}}{{- end -}}
{{- end -}}

{{/* The listener host, rendered. */}}
{{- define "gateway.listenerHost" -}}
{{- include "gateway.tpl" (list . .Values.listener.host) -}}
{{- end -}}

{{/*
Checks the settings a gateway needs and refuses ones that would render a broken
config, naming the value. Called from the controller Deployment.
*/}}
{{- define "gateway.validate" -}}
{{- $url := include "gateway.tpl" (list . .Values.controlPlane.url) -}}
{{- if not $url -}}
{{- fail "controlPlane.url is required: Agent Manager's internal server, https://<host>:<port> (for example https://amp.example.com:9243)." -}}
{{- end -}}
{{- $port := int (regexReplaceAll `^.*:([0-9]{1,5})/?$` $url "${1}") -}}
{{- if or (not (regexMatch `^https://[^/:@?#\s]+:[0-9]{1,5}/?$` $url)) (lt $port 1) (gt $port 65535) -}}
{{- fail (printf "controlPlane.url must be https://<host>:<port> with no path and a port from 1 to 65535, for example https://amp.example.com:9243; got %q." $url) -}}
{{- end -}}
{{- if not (include "gateway.tpl" (list . .Values.amp.jwksUrl)) -}}
{{- fail "amp.jwksUrl is required: <Agent Manager's public URL>/auth/external/jwks.json." -}}
{{- end -}}
{{- $issuer := include "gateway.tpl" (list . .Values.thunder.issuer) -}}
{{- $thunderJwks := include "gateway.tpl" (list . .Values.thunder.jwksUrl) -}}
{{- if and $issuer (not $thunderJwks) -}}
{{- fail "thunder.jwksUrl is required with thunder.issuer: set both thunder.issuer and thunder.jwksUrl, or neither." -}}
{{- end -}}
{{- if and $thunderJwks (not $issuer) -}}
{{- fail "thunder.issuer is required with thunder.jwksUrl: set both thunder.issuer and thunder.jwksUrl, or neither." -}}
{{- end -}}
{{- $tokenSecret := include "gateway.tpl" (list . .Values.controlPlane.token.existingSecret) -}}
{{- if and $tokenSecret .Values.controlPlane.token.value -}}
{{- fail "controlPlane.token.existingSecret and controlPlane.token.value are both set: set one." -}}
{{- end -}}
{{- if not (or $tokenSecret .Values.controlPlane.token.value) -}}
{{- fail "controlPlane.token.existingSecret is required (or controlPlane.token.value): the gateway's registration token, from the console." -}}
{{- end -}}
{{- if not (include "gateway.listenerHost" .) -}}
{{- fail "listener.host is required: the host name agents call the gateway at." -}}
{{- end -}}
{{- end -}}

{{/*
Applies the gateway's own settings (controlPlane, amp, thunder, listener,
certManager) to the controller and config values the templates read, once per
render: the control-plane host and token Secret, the trust setting, the listener
certificate, the encryption key Secret and the key managers. Every template that
reads those values includes this first.
*/}}
{{- define "gateway.resolve" -}}
{{- if not (hasKey .Values "_resolved") -}}
{{- $_ := set .Values "_resolved" true -}}
{{- $c := .Values.controller -}}
{{- $url := include "gateway.tpl" (list . .Values.controlPlane.url) -}}
{{- $host := trimSuffix "/" (trimPrefix "https://" $url) -}}
{{- $_ := set $c "controlPlane" (dict "host" $host "token" (dict "source" "file" "secretName" (include "gateway.tokenSecretName" .) "key" (default "token" .Values.controlPlane.token.key) "mountPath" "/secrets/gateway-controller/controlplane")) -}}
{{- /* A CA to verify with turns verification on, whatever insecureSkipVerify says. */ -}}
{{- $insecure := and (eq (include "gateway.tpl" (list . (toString .Values.controlPlane.insecureSkipVerify))) "true") (not (include "gateway.tpl" (list . .Values.controlPlane.caSecret))) -}}
{{- $_ := set .Values.config.controller.controlplane "insecure_skip_verify" $insecure -}}
{{- $listenerHost := include "gateway.listenerHost" . -}}
{{- $cm := .Values.certManager -}}
{{- $tls := dict "enabled" true "certificateProvider" "secret" "secret" (dict "name" (include "gateway.listenerSecretName" .) "certKey" "tls.crt" "keyKey" "tls.key") -}}
{{- if $cm.enabled -}}
{{- $_ := set $tls "certificateProvider" "cert-manager" -}}
{{- $_ := set $tls "certManager" (dict "create" true "createIssuer" (not $cm.issuerRef.name) "issuerRef" $cm.issuerRef "commonName" $listenerHost "dnsNames" (ternary (list $listenerHost) (list $listenerHost "localhost") (not (empty $cm.issuerRef.name))) "duration" $cm.duration "renewBefore" $cm.renewBefore) -}}
{{- end -}}
{{- $_ := set $c "tls" $tls -}}
{{- $_ := set $c "encryptionKeys" (dict "enabled" true "secretName" (include "gateway.secretName" (list . "encryption-key")) "mountPath" "/app/data/aesgcm-keys") -}}
{{- $pc := .Values.config.policy_configurations -}}
{{- $kms := list (dict "issuer" "agent-manager-service" "name" "agent-manager-service" "jwks" (dict "remote" (dict "skipTlsVerify" $insecure "uri" (include "gateway.tpl" (list . .Values.amp.jwksUrl))))) -}}
{{- $issuer := include "gateway.tpl" (list . .Values.thunder.issuer) -}}
{{- if $issuer -}}
{{- /* ThunderID's key set is always verified: insecureSkipVerify covers Agent Manager only. */ -}}
{{- $kms = append $kms (dict "issuer" (trimSuffix "/" $issuer) "name" "ThunderKeyManager" "jwks" (dict "remote" (dict "skipTlsVerify" false "uri" (include "gateway.tpl" (list . .Values.thunder.jwksUrl))))) -}}
{{- end -}}
{{- /* Key managers given in config come after Agent Manager's. */ -}}
{{- $_ := set $pc.jwtauth_v1 "keymanagers" (concat $kms (default (list) $pc.jwtauth_v1.keymanagers)) -}}
{{- if not $pc.mcpauth_v1.gatewayhost -}}
{{- $_ := set $pc.mcpauth_v1 "gatewayhost" $listenerHost -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "gateway.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" -}}
{{- end -}}

{{/*
Render a string-keyed metadata map (labels/annotations) as YAML. Values are
coerced to strings so numbers/bools from values.yaml render quoted (Kubernetes
requires string values). Keys with null values are skipped.
*/}}
{{- define "gateway.renderStringMap" -}}
{{- $out := dict -}}
{{- range $k, $v := . -}}
{{- if not (kindIs "invalid" $v) -}}
{{- $_ := set $out $k (toString $v) -}}
{{- end -}}
{{- end -}}
{{- toYaml $out -}}
{{- end -}}

{{- define "gateway.labels" -}}
{{- $std := dict
      "helm.sh/chart" (include "gateway.chart" .)
      "app.kubernetes.io/name" (include "gateway.name" .)
      "app.kubernetes.io/managed-by" .Release.Service
      "app.kubernetes.io/instance" .Release.Name
      "app.kubernetes.io/version" .Chart.AppVersion -}}
{{- include "gateway.renderStringMap" (merge (dict) (default (dict) .Values.commonLabels) $std) -}}
{{- end -}}

{{/*
Standard labels plus extra per-resource labels merged in (extra wins).
Args (list): root, extraLabels (may be nil)
*/}}
{{- define "gateway.resourceLabels" -}}
{{- $root := index . 0 -}}
{{- $extra := default (dict) (index . 1) -}}
{{- $base := fromYaml (include "gateway.labels" $root) -}}
{{- include "gateway.renderStringMap" (merge (dict) $extra $base) -}}
{{- end -}}

{{- define "gateway.selectorLabels" -}}
app.kubernetes.io/name: {{ include "gateway.name" . | quote }}
app.kubernetes.io/instance: {{ .Release.Name | quote }}
{{- end -}}

{{/*
Standard labels + component label + extra per-resource labels, merged with
precedence: component > extra > commonLabels > standard. The component label
always wins: the selectors rely on it.
Args (list): root, component, extraLabels (may be nil)
*/}}
{{- define "gateway.componentLabels" -}}
{{- $root := index . 0 -}}
{{- $component := index . 1 -}}
{{- $extra := default (dict) (index . 2) -}}
{{- $base := fromYaml (include "gateway.labels" $root) -}}
{{- include "gateway.renderStringMap" (merge (dict) (dict "app.kubernetes.io/component" $component) $extra $base) -}}
{{- end -}}

{{/*
Pod-template labels: selector labels merged over podLabels and commonLabels.
Selector keys always win — the Deployment selector is immutable and pods must
keep matching it regardless of user-supplied labels.
Args (list): root, component, podLabels (may be nil)
*/}}
{{- define "gateway.componentPodLabels" -}}
{{- $root := index . 0 -}}
{{- $component := index . 1 -}}
{{- $podLabels := default (dict) (index . 2) -}}
{{- $selector := fromYaml (include "gateway.componentSelectorLabels" (list $root $component)) -}}
{{- include "gateway.renderStringMap" (merge (dict) $selector $podLabels (default (dict) $root.Values.commonLabels)) -}}
{{- end -}}

{{/*
Merge commonAnnotations with per-resource annotations (specific wins). Emits
nothing when both are empty so callers can wrap with:
  {{- with (include "gateway.annotations" (list . $specific)) }}
  annotations:
    {{- . | nindent 4 }}
  {{- end }}
Args (list): root, specificAnnotations (may be nil)
*/}}
{{- define "gateway.annotations" -}}
{{- $root := index . 0 -}}
{{- $specific := default (dict) (index . 1) -}}
{{- $merged := merge (dict) $specific (default (dict) $root.Values.commonAnnotations) -}}
{{- if $merged -}}
{{- include "gateway.renderStringMap" $merged -}}
{{- end -}}
{{- end -}}

{{- define "gateway.componentSelectorLabels" -}}
{{- $root := index . 0 -}}
{{- $component := index . 1 -}}
{{ include "gateway.selectorLabels" $root }}
app.kubernetes.io/component: {{ $component }}
{{- end -}}

{{- define "gateway.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "gateway.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{/*
Render a component image reference.
Args (dict): repository, tag
*/}}
{{- define "gateway.componentImage" -}}
{{- printf "%s:%s" .repository .tag -}}
{{- end -}}

{{/*
Render an `imagePullSecrets:` YAML block (without indentation) from the global
.Values.imagePullSecrets and the component's own. Empty when there are none.
Args (dict): root, componentPullSecrets
*/}}
{{- define "gateway.componentImagePullSecretsBlock" -}}
{{- $all := concat (default (list) .root.Values.imagePullSecrets) (default (list) .componentPullSecrets) -}}
{{- if $all -}}
imagePullSecrets:
{{- range $all }}
  - name: {{ . }}
{{- end }}
{{- end -}}
{{- end -}}

{{/*
Resolve how the gateway-controller receives one of its secrets: the control-plane
token or a database password. Each one is delivered either as an environment
variable (source: env, the default) or as a file mounted from its Secret
(source: file) that the controller reads with a {{ file }} interpolation token, so the
value never enters the pod environment. File tokens are rendered into the controller-only
controller-secrets.toml, never config.toml (see gateway-config.yaml). A missing key falls back to the chart
default, so a release upgraded with --reuse-values (or values from the operator
that predate these keys) renders exactly as before.

File-mode settings are validated only when the secret is in use (the token always,
a database password only for its storage.type), so a value that rendered before
these keys existed still renders.

Args (dict): root, which ("token" | "postgres" | "sqlserver")
Returns YAML: field, nameField, name, key, source, mountPath, path, envVar, volume,
inUse, token (the quoted TOML value config.toml assigns: an env or file token).
*/}}
{{- define "gateway.controllerSecret" -}}
{{- include "gateway.resolve" .root -}}
{{- $c := .root.Values.controller -}}
{{- $storageType := .root.Values.config.controller.storage.type -}}
{{- $s := dict -}}
{{- if eq .which "token" -}}
{{- $t := default (dict) (default (dict) $c.controlPlane).token -}}
{{- $s = dict "field" "controller.controlPlane.token" "nameField" "secretName" "name" (default "" $t.secretName) "key" (default "token" $t.key) "source" (default "env" $t.source) "mountPath" (default "/secrets/gateway-controller/controlplane" $t.mountPath) "envVar" "APIP_GW_CONTROLLER_CONTROLPLANE_TOKEN" "volume" "controlplane-token" "inUse" true -}}
{{- if and (eq $s.source "file") $t.value -}}
{{- fail "controller.controlPlane.token.value cannot be used with token.source=file: only a Secret can be mounted as a file. Put the token in a Secret and set token.secretName, or use token.source=env." -}}
{{- end -}}
{{- else if eq .which "postgres" -}}
{{- $r := default (dict) (default (dict) $c.postgres).passwordSecretRef -}}
{{- $s = dict "field" "controller.postgres.passwordSecretRef" "nameField" "name" "name" (default "" $r.name) "key" (default "password" $r.key) "source" (default "env" $r.source) "mountPath" (default "/secrets/gateway-controller/postgres" $r.mountPath) "envVar" "APIP_GW_CONTROLLER_STORAGE_POSTGRES_PASSWORD" "volume" "postgres-password" "inUse" (eq $storageType "postgres") -}}
{{- else if eq .which "sqlserver" -}}
{{- $r := default (dict) (default (dict) $c.sqlserver).passwordSecretRef -}}
{{- $s = dict "field" "controller.sqlserver.passwordSecretRef" "nameField" "name" "name" (default "" $r.name) "key" (default "password" $r.key) "source" (default "env" $r.source) "mountPath" (default "/secrets/gateway-controller/sqlserver" $r.mountPath) "envVar" "APIP_GW_CONTROLLER_STORAGE_DATABASE_PASSWORD" "volume" "sqlserver-password" "inUse" (eq $storageType "sqlserver") -}}
{{- else if eq .which "redis" -}}
{{- $r := default (dict) (default (dict) $c.redis).passwordSecretRef -}}
{{- $redis := default (dict) .root.Values.config.redis -}}
{{- $s = dict "field" "controller.redis.passwordSecretRef" "nameField" "name" "name" (default "" $r.name) "key" (default "password" $r.key) "source" (default "env" $r.source) "mountPath" (default "/secrets/gateway-controller/redis" $r.mountPath) "envVar" "APIP_GW_REDIS_PASSWORD" "volume" "redis-password" "inUse" (and $redis.enabled (ne (default "" $r.name) "")) -}}
{{- else -}}
{{- fail (printf "gateway.controllerSecret: unknown secret %q" .which) -}}
{{- end -}}
{{- if not (has $s.source (list "env" "file")) -}}
{{- fail (printf "%s.source must be \"env\" or \"file\", got %q" $s.field (toString $s.source)) -}}
{{- end -}}
{{- $mountPath := trimSuffix "/" (toString $s.mountPath) -}}
{{- $path := printf "%s/%s" $mountPath $s.key -}}
{{- if and (eq $s.source "file") $s.inUse -}}
{{- if not $s.name -}}
{{- fail (printf "%s.%s is required when %s.source is \"file\": the Secret is what gets mounted." $s.field $s.nameField $s.field) -}}
{{- end -}}
{{- if or (not (regexMatch `^[-._a-zA-Z0-9]+$` $s.key)) (eq $s.key ".") (eq $s.key "..") -}}
{{- fail (printf "%s.key must be a Secret key name (letters, digits, '-', '_', '.'), got %q" $s.field $s.key) -}}
{{- end -}}
{{- if or (not (regexMatch `^(/[-_a-zA-Z0-9.]+)+$` $mountPath)) (regexMatch `(^|/)\.\.?(/|$)` $mountPath) -}}
{{- fail (printf "%s.mountPath must be an absolute directory path of plain segments (no '.' or '..'), got %q" $s.field (toString $s.mountPath)) -}}
{{- end -}}
{{- if or (eq $mountPath "/etc/gateway-controller") (hasPrefix "/etc/gateway-controller/config.toml" $mountPath) (hasPrefix "/etc/gateway-controller/controller-secrets.toml" $mountPath) -}}
{{- fail (printf "%s.mountPath must not be /etc/gateway-controller or overlap its config files; use a directory such as /secrets/gateway-controller/<name>." $s.field) -}}
{{- end -}}
{{- if contains ".." $path -}}
{{- fail (printf "%s: the file path %q contains \"..\", which the gateway refuses to read; rename the key or the mountPath." $s.field $path) -}}
{{- end -}}
{{- end -}}
{{- $token := printf `'{{ env "%s" "" }}'` $s.envVar -}}
{{- if eq $s.source "file" -}}
{{- $token = printf `'{{ file "%s" }}'` $path -}}
{{- end -}}
{{- $_ := set $s "mountPath" $mountPath -}}
{{- $_ := set $s "path" $path -}}
{{- $_ := set $s "token" $token -}}
{{- toYaml $s -}}
{{- end -}}

{{/*
The gateway-controller secrets delivered as mounted files (source: file) that are in
use, as YAML `mounts: [...]` with volume, secretName, key, mountPath for each. Fails
when two of them, or one of them and a mount the chart already makes or an entry of
deployment.extraVolumeMounts, share a mount path: Kubernetes rejects a pod with
duplicate mount paths.

Args: the root context.
*/}}
{{- define "gateway.controllerSecretMounts" -}}
{{- $c := .Values.controller -}}
{{- $taken := dict -}}
{{- if $c.deployment.volumeMountPath -}}{{- $_ := set $taken (trimSuffix "/" $c.deployment.volumeMountPath) "controller.deployment.volumeMountPath" -}}{{- end -}}
{{- if and $c.encryptionKeys.enabled $c.encryptionKeys.mountPath -}}{{- $_ := set $taken (trimSuffix "/" $c.encryptionKeys.mountPath) "controller.encryptionKeys.mountPath" -}}{{- end -}}
{{- /* Certificate mounts, under the same conditions controller/deployment.yaml renders them. */ -}}
{{- if (default (dict) $c.tls).enabled -}}{{- $_ := set $taken "/app/listener-certs" "the controller's listener certificate mount (controller.tls.enabled)" -}}{{- end -}}
{{- $upstreamCerts := default (dict) $c.upstreamCerts -}}
{{- if and $upstreamCerts.enabled (or $upstreamCerts.secretName $upstreamCerts.configMapName) -}}{{- $_ := set $taken "/app/certificates" "the controller's upstream certificate mount (controller.upstreamCerts)" -}}{{- end -}}
{{- range $i, $m := (default (list) $c.deployment.extraVolumeMounts) -}}
{{- if and (kindIs "map" $m) $m.mountPath -}}{{- $_ := set $taken (trimSuffix "/" (toString $m.mountPath)) (printf "controller.deployment.extraVolumeMounts[%d]" $i) -}}{{- end -}}
{{- end -}}
{{- $mounts := list -}}
{{- range $which := list "token" "postgres" "sqlserver" "redis" -}}
{{- $s := include "gateway.controllerSecret" (dict "root" $ "which" $which) | fromYaml -}}
{{- if and $s.inUse (eq $s.source "file") -}}
{{- with (get $taken $s.mountPath) -}}
{{- fail (printf "%s.mountPath %q is already used by %s; give each mounted secret its own directory." $s.field $s.mountPath .) -}}
{{- end -}}
{{- $_ := set $taken $s.mountPath (printf "%s.mountPath" $s.field) -}}
{{- $mounts = append $mounts (dict "volume" $s.volume "secretName" $s.name "key" $s.key "mountPath" $s.mountPath) -}}
{{- end -}}
{{- end -}}
{{- range $s := (include "gateway.basicAuthUserSecrets" $ | fromYaml).list -}}
{{- if eq $s.source "file" -}}
{{- with (get $taken $s.mountPath) -}}
{{- fail (printf "%s.mountPath %q is already used by %s; give each mounted secret its own directory." $s.field $s.mountPath .) -}}
{{- end -}}
{{- $_ := set $taken $s.mountPath (printf "%s.mountPath" $s.field) -}}
{{- $mounts = append $mounts (dict "volume" $s.volume "secretName" $s.name "key" $s.key "mountPath" $s.mountPath) -}}
{{- end -}}
{{- end -}}
{{- toYaml (dict "mounts" $mounts) -}}
{{- end -}}

{{/*
The admin credential the chart provides when basic auth is enabled but
config.controller.auth.basic.users is empty (controller.adminCredentials).
Resolved once per render and cached under .Values.controller, so every template
sees the same result and a new password is generated at most once. When it applies, it
also sets config.controller.auth.basic.users to that one user, so the config,
and the Secret mounts render it like a user given in values.

Modes:
  none      basic auth is disabled, users are given in values, or generate is false.
  existing  adminCredentials.existingSecret names the Secret holding the password.
  generated the chart's Secret <fullname>-admin-credentials. Reused when it exists; otherwise
            generated, on a fresh install or a render without cluster access.
The mode is recorded on the gateway ConfigMap (annotation
gateway.api-platform.wso2.com/admin-credentials), so an upgrade whose generated Secret
has gone fails instead of generating a different credential. Generated and existing
users read the password from a mounted file, never an environment variable.

Returns YAML: mode, secretName, key, username, password (generated only), new, offline,
checksum (rolls the controller when the password changes). The checksum is on the pod
template, which anyone who can read Deployments, ReplicaSets or Pods sees, so it never
hashes a password a person may have chosen: for a Secret read from the cluster it hashes
the Secret's UID and resourceVersion. Only a password the chart generated in this render
(32 random characters, too long to guess) is hashed itself, because its Secret has no
UID yet.
*/}}
{{- define "gateway.adminCredentials" -}}
{{- $c := .Values.controller -}}
{{- if not (hasKey $c "_resolvedAdminCredentials") -}}
{{- $ac := default (dict) $c.adminCredentials -}}
{{- $auth := default (dict) .Values.config.controller.auth -}}
{{- $basic := default (dict) $auth.basic -}}
{{- $r := dict "mode" "none" -}}
{{- if and $basic.enabled (not $basic.users) -}}
{{- $username := default "admin" $ac.username -}}
{{- if $ac.existingSecret -}}
{{- $r = dict "mode" "existing" "secretName" $ac.existingSecret "key" (default "password" $ac.existingSecretKey) "username" $username -}}
{{- $existing := lookup "v1" "Secret" .Release.Namespace $ac.existingSecret -}}
{{- with $existing.metadata -}}{{- $_ := set $r "checksum" (sha256sum (printf "%s/%s" .uid .resourceVersion)) -}}{{- end -}}
{{- else if not (and (hasKey $ac "generate") (eq (toString $ac.generate) "false")) -}}
{{- $name := include "gateway.secretName" (list . "admin-credentials") -}}
{{- /* kube-root-ca.crt exists in every namespace, so an empty lookup means the chart is
       rendered without cluster access (helm template, Argo CD, --dry-run=client). */ -}}
{{- $online := lookup "v1" "ConfigMap" .Release.Namespace "kube-root-ca.crt" -}}
{{- $r = dict "mode" "generated" "secretName" $name "key" "password" "username" $username "new" false "offline" (not $online) -}}
{{- $existing := lookup "v1" "Secret" .Release.Namespace $name -}}
{{- $password := "" -}}
{{- with $existing.data -}}{{- $password = b64dec (toString (default "" (get . "password"))) -}}{{- end -}}
{{- if $password -}}
{{- $_ := set $r "password" $password -}}
{{- $_ := set $r "checksum" (sha256sum (printf "%s/%s" $existing.metadata.uid $existing.metadata.resourceVersion)) -}}
{{- else -}}
{{- $cm := lookup "v1" "ConfigMap" .Release.Namespace (printf "%s-config" (include "gateway.fullname" .)) -}}
{{- $previous := "" -}}
{{- if $cm -}}
{{- $previous = dig "metadata" "annotations" "gateway.api-platform.wso2.com/admin-credentials" "" $cm -}}
{{- end -}}
{{- if eq $previous "generated" -}}
{{- fail (printf "controller.adminCredentials: this release generated its admin credential in Secret %s, which no longer exists. Restore the Secret, or set controller.adminCredentials.existingSecret or config.controller.auth.basic.users. The chart does not generate a replacement on upgrade." $name) -}}
{{- else -}}
{{- $_ := set $r "password" (randAlphaNum 32) -}}
{{- $_ := set $r "new" true -}}
{{- $_ := set $r "checksum" (sha256sum (printf "%s/%s" $name $r.password)) -}}
{{- end -}}
{{- end -}}
{{- else if not (dig "idp" "enabled" false $auth) -}}
{{- fail "config.controller.auth.basic is enabled with no users, controller.adminCredentials.generate is false and IDP auth is off, so the management API would accept every request. Add users, set adminCredentials.existingSecret, or let the chart generate the credential." -}}
{{- end -}}
{{- if has $r.mode (list "existing" "generated") -}}
{{- $_ := set $basic "users" (list (dict "username" $r.username "passwordSecretRef" (dict "name" $r.secretName "key" $r.key "source" "file") "password_hashed" false "roles" (list "admin"))) -}}
{{- end -}}
{{- end -}}
{{- $_ := set $c "_resolvedAdminCredentials" $r -}}
{{- end -}}
{{- toYaml (get $c "_resolvedAdminCredentials") -}}
{{- end -}}

{{/*
Basic-auth users whose password comes from a Kubernetes Secret
(config.controller.auth.basic.users[i].passwordSecretRef), resolved the same
way as gateway.controllerSecret: delivered as an environment variable
(source: env, the default) or as a file mounted from the Secret (source: file) that the
controller reads with a {{ file }} token, so the value never enters the pod environment.
Users with a plain password are not listed and render exactly as before. Only resolved
while basic auth is enabled, so a disabled block never mounts or requires a Secret.

Args: the root context.
Returns YAML: list (each entry: index, field, name, key, source, mountPath, path, envVar,
volume, token) and byIndex (the same entries keyed by the user's index as a string).
*/}}
{{- define "gateway.basicAuthUserSecrets" -}}
{{- $_ := include "gateway.adminCredentials" . -}}
{{- $auth := default (dict) .Values.config.controller.auth -}}
{{- $basic := default (dict) $auth.basic -}}
{{- $list := list -}}
{{- $byIndex := dict -}}
{{- if $basic.enabled -}}
{{- range $i, $u := (default (list) $basic.users) -}}
{{- if and (kindIs "map" $u) (hasKey $u "passwordSecretRef") -}}
{{- $field := printf "config.controller.auth.basic.users[%d].passwordSecretRef" $i -}}
{{- $r := $u.passwordSecretRef -}}
{{- if not (kindIs "map" $r) -}}
{{- fail (printf "%s must be a map with name, key and source." $field) -}}
{{- end -}}
{{- if $u.password -}}
{{- fail (printf "config.controller.auth.basic.users[%d] sets both password and passwordSecretRef; set only one." $i) -}}
{{- end -}}
{{- $s := dict "index" $i "field" $field "name" (default "" $r.name) "key" (default "password" $r.key) "source" (default "env" $r.source) "mountPath" (trimSuffix "/" (toString (default (printf "/secrets/gateway-controller/basic-auth/user-%d" $i) $r.mountPath))) "envVar" (printf "APIP_GW_CONTROLLER_AUTH_BASIC_USER_%d_PASSWORD" $i) "volume" (printf "basic-auth-user-%d" $i) -}}
{{- if not (has $s.source (list "env" "file")) -}}
{{- fail (printf "%s.source must be \"env\" or \"file\", got %q" $field (toString $s.source)) -}}
{{- end -}}
{{- if not $s.name -}}
{{- fail (printf "%s.name is required: it names the Secret that holds the password." $field) -}}
{{- end -}}
{{- if or (not (regexMatch `^[-._a-zA-Z0-9]+$` $s.key)) (eq $s.key ".") (hasPrefix ".." $s.key) (gt (len $s.key) 253) -}}
{{- fail (printf "%s.key must be a Secret key name (letters, digits, '-', '_', '.'), at most 253 characters, not starting with '..', got %q" $field $s.key) -}}
{{- end -}}
{{- if eq $s.source "file" -}}
{{- if contains ".." $s.key -}}
{{- fail (printf "%s.key must not contain '..' when source is file: the gateway-controller rejects such a file path, got %q" $field $s.key) -}}
{{- end -}}
{{- if or (not (regexMatch `^(/[-_a-zA-Z0-9.]+)+$` $s.mountPath)) (regexMatch `(^|/)\.\.?(/|$)` $s.mountPath) -}}
{{- fail (printf "%s.mountPath must be an absolute directory path of plain segments (no '.' or '..'), got %q" $field $s.mountPath) -}}
{{- end -}}
{{- if contains ".." $s.mountPath -}}
{{- fail (printf "%s.mountPath %q contains \"..\", which the gateway refuses to read." $field $s.mountPath) -}}
{{- end -}}
{{- if or (eq $s.mountPath "/etc/gateway-controller") (hasPrefix "/etc/gateway-controller/config.toml" $s.mountPath) (hasPrefix "/etc/gateway-controller/controller-secrets.toml" $s.mountPath) -}}
{{- fail (printf "%s.mountPath must not be /etc/gateway-controller or overlap its config files; use a directory such as /secrets/gateway-controller/<name>." $field) -}}
{{- end -}}
{{- end -}}
{{- $path := printf "%s/%s" $s.mountPath $s.key -}}
{{- $token := printf `'{{ env "%s" "" }}'` $s.envVar -}}
{{- if eq $s.source "file" -}}
{{- $token = printf `'{{ file "%s" }}'` $path -}}
{{- end -}}
{{- $_ := set $s "path" $path -}}
{{- $_ := set $s "token" $token -}}
{{- $list = append $list $s -}}
{{- $_ := set $byIndex (toString $i) $s -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- toYaml (dict "list" $list "byIndex" $byIndex) -}}
{{- end -}}

{{/*
Whether the [controller.auth.basic] block is rendered into the controller-only
controller-secrets.toml instead of config.toml: true when any basic-auth user reads its
password from a mounted file. The second -config file replaces arrays, so the whole users
list moves together, and {{ file }} tokens must stay out of config.toml, which the policy
engine also interpolates without the controller's mounts. Env tokens carry an empty
default and stay in config.toml, like the other env-delivered controller secrets.
Returns "true" or "".
*/}}
{{- define "gateway.basicAuthInSecretsFile" -}}
{{- range (include "gateway.basicAuthUserSecrets" . | fromYaml).list -}}
{{- if eq .source "file" -}}true{{- end -}}
{{- end -}}
{{- end -}}

{{/*
The [controller.auth.basic] TOML block, unindented. A user with passwordSecretRef gets the
env or file token from gateway.basicAuthUserSecrets, or an empty password while
basic auth is disabled (the controller then ignores the users); a user with a plain
password renders it as before.
Args: the root context.
*/}}
{{- define "gateway.basicAuthToml" -}}
{{- $_ := include "gateway.adminCredentials" . -}}
{{- $basic := .Values.config.controller.auth.basic -}}
{{- $secrets := (include "gateway.basicAuthUserSecrets" . | fromYaml).byIndex -}}
[controller.auth.basic]
enabled = {{ $basic.enabled }}
{{- if $basic.users }}
{{- range $idx, $user := $basic.users }}
{{- $s := get $secrets (toString $idx) }}
{{- if regexMatch `[:\x00-\x1f\x7f]` (toString $user.username) }}
{{- fail (printf "config.controller.auth.basic.users[%d].username cannot contain ':' or control characters." $idx) }}
{{- end }}
{{- if kindIs "invalid" $user.username }}
{{- fail (printf "config.controller.auth.basic.users[%d].username is required." $idx) }}
{{- end }}
{{- if and (kindIs "invalid" $user.password) (not (hasKey $user "passwordSecretRef")) }}
{{- fail (printf "config.controller.auth.basic.users[%d] needs password or passwordSecretRef." $idx) }}
{{- end }}
[[controller.auth.basic.users]]
username = {{ $user.username | quote }}
{{- if $s }}
password = {{ $s.token }}
{{- else if and (kindIs "map" $user) (hasKey $user "passwordSecretRef") (not $user.password) }}
{{- /* Basic auth is disabled, so the Secret is not resolved and the controller does not
       read the users; keep the TOML valid without requiring the Secret. */}}
password = ""
{{- else }}
password = {{ $user.password | quote }}
{{- end }}
password_hashed = {{ $user.password_hashed | default false }}
roles = [{{- range $i, $role := $user.roles }}{{- if gt $i 0 }}, {{ end }}{{ $role | quote }}{{- end }}]
{{- end }}
{{- end }}
{{- end -}}

{{/*
Render a gateway controller probe. An httpGet probe without a port targets the management API
listener the controller opens: "rest-tls" over HTTPS when config.controller.server.tls is
enabled, otherwise "rest" over HTTP. A probe that names its own port, or is not an httpGet probe,
is rendered as given. An empty or null probe renders nothing.
Usage: include "gateway.controllerProbe" (dict "probe" $probe "tls" $serverTls.enabled)
*/}}
{{- define "gateway.controllerProbe" -}}
{{- if .probe -}}
{{- $tls := .tls -}}
{{- $probe := deepCopy .probe -}}
{{- with $probe.httpGet -}}
{{- if not (hasKey . "port") -}}
{{- $_ := set . "port" (ternary "rest-tls" "rest" (eq (toString $tls) "true")) -}}
{{- $_ := set . "scheme" (ternary "HTTPS" "HTTP" (eq (toString $tls) "true")) -}}
{{- end -}}
{{- end -}}
{{- toYaml $probe -}}
{{- end -}}
{{- end -}}

{{/* The restricted container security context, for the Secrets hook. */}}
{{- define "gateway.restricted" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: [ALL]
{{- end -}}
