{{- define "obs.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
The release's base name: the release name when it already holds the chart's
name, else <release>-amp-observability, or fullnameOverride. At most 40
characters, so the longest name built on it (the bundled ClickHouse's volume,
data-<name>-clickhouse-0) fits Kubernetes' 63: a longer one is cut to 34 and
ends in a hash of the whole name.
*/}}
{{- define "obs.fullname" -}}
{{- $name := .Values.fullnameOverride -}}
{{- if not $name -}}
{{- $chart := include "obs.name" . -}}
{{- $name = ternary .Release.Name (printf "%s-%s" .Release.Name $chart) (contains $chart .Release.Name) -}}
{{- end -}}
{{- if gt (len $name) 40 -}}
{{- printf "%s-%s" ($name | trunc 34 | trimSuffix "-") (sha256sum $name | trunc 5) -}}
{{- else -}}
{{- $name | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "obs.labels" -}}
app.kubernetes.io/name: {{ include "obs.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: {{ .Chart.Name }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end -}}

{{/* One component's selector labels. Usage: include "obs.selectorLabels" (list . "controller") */}}
{{- define "obs.selectorLabels" -}}
{{- $root := index . 0 -}}
app.kubernetes.io/name: {{ include "obs.name" $root }}
app.kubernetes.io/instance: {{ $root.Release.Name }}
app.kubernetes.io/component: {{ index . 1 }}
{{- end -}}

{{/* An image reference from a repository and tag value. */}}
{{- define "obs.image" -}}
{{- printf "%s:%s" .repository (toString .tag) -}}
{{- end -}}

{{/* The Secrets the init Job writes: each reader's files, and the signing and encryption keys. */}}
{{- define "obs.secretNames" -}}
{{- $f := include "obs.fullname" . -}}
controller: {{ $f }}-controller-files
migrate: {{ $f }}-migrate-files
store: {{ $f }}-store-files
collector: {{ $f }}-collector-files
runner: {{ $f }}-runner-files
signing: {{ $f }}-signing-key
{{- end -}}

{{/*
The observability.yaml keys the chart sets: what only it knows, as Compose's
files set them on observability-init.
*/}}
{{- define "obs.chartSettings" -}}
{{- $f := include "obs.fullname" . -}}
{{- $host := trimSuffix "/" (trimPrefix "https://" (toString .Values.agentManager.internalUrl)) -}}
{{- $controller := dict
  "channel_url" (printf "wss://%s/api/internal/v1/ws/observability/connect" $host)
  "credential_file" "/amp/credential/credential"
  "core_insecure_skip_verify" (ternary "true" "false" (eq (toString .Values.agentManager.insecureSkipVerify) "true"))
-}}
{{- with .Values.controller.database.url -}}
{{- $_ := set $controller "database_url" . -}}
{{- $_ := set $controller "database_user" $.Values.controller.database.user -}}
{{- end -}}
{{- $s := dict
  "controller" $controller
  "collector" (dict "keys_url" (printf "http://%s-controller:%d/keys" $f (int .Values.controller.service.port)))
-}}
{{- if .Values.clickhouse.bundled -}}
{{- $_ := set $s "clickhouse" (dict "url" (printf "http://%s-clickhouse:8123" $f)) -}}
{{- end -}}
{{- toYaml $s -}}
{{- end -}}

{{/*
observability.yaml: config's settings that are set, nested under their
sections as config is, and the chart's.
*/}}
{{- define "obs.settings" -}}
{{- $s := include "obs.chartSettings" . | fromYaml -}}
{{- range $section, $names := .Values.config -}}
{{- if kindIs "map" $names -}}
{{- range $k, $v := $names -}}
{{- if and (ne (toString $v) "") (not (kindIs "invalid" $v)) -}}
{{- if not (hasKey $s $section) -}}
{{- $_ := set $s $section (dict) -}}
{{- end -}}
{{- $_ := set (index $s $section) $k $v -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- toYaml $s -}}
{{- end -}}

{{/* A pod's security context: one user and group, which owns its volumes. */}}
{{- define "obs.podSecurity" -}}
runAsUser: {{ . }}
runAsGroup: {{ . }}
runAsNonRoot: true
fsGroup: {{ . }}
seccompProfile:
  type: RuntimeDefault
{{- end -}}

{{/* A container's security context: no privileges, a read-only root. */}}
{{- define "obs.restricted" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: [ALL]
{{- end -}}

{{/* A pod's pull secrets and placement. */}}
{{- define "obs.podPlacement" -}}
{{- with .Values.imagePullSecrets }}
imagePullSecrets:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .Values.nodeSelector }}
nodeSelector:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .Values.tolerations }}
tolerations:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .Values.affinity }}
affinity:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- end -}}

{{/* A pod's annotations: the settings' checksum, which restarts it on a change, and podAnnotations. */}}
{{- define "obs.podAnnotations" -}}
checksum/settings: {{ include "obs.settings" . | sha256sum }}
{{- with .Values.podAnnotations }}
{{ toYaml . }}
{{- end }}
{{- end -}}

{{/*
Refuses values that would install a data plane that can't start, naming the
value to set.
*/}}
{{- define "obs.validate" -}}
{{- $am := .Values.agentManager -}}
{{- $url := toString $am.internalUrl -}}
{{- if not $url -}}
{{- fail "agentManager.internalUrl is required: Agent Manager's internal server as observability-controller reaches it, https://<host>:<port> (https://amp.amp.svc:9243 for the amp chart's release amp in namespace amp)." -}}
{{- end -}}
{{- $port := int (regexReplaceAll `^.*:([0-9]{1,5})/?$` $url "${1}") -}}
{{- if or (not (regexMatch `^https://[^/:@?#\s]+:[0-9]{1,5}/?$` $url)) (lt $port 1) (gt $port 65535) -}}
{{- fail (printf "agentManager.internalUrl must be https://<host>:<port> with no path and a port from 1 to 65535, for example https://amp.amp.svc:9243; got %q." $url) -}}
{{- end -}}
{{- if not $am.credential.existingSecret -}}
{{- fail "agentManager.credential.existingSecret is required: a Secret in this namespace with observability-controller's workload credential, from `amp module credential observability observability-controller` (README.md)." -}}
{{- end -}}
{{- if and $am.caSecret (eq (toString $am.insecureSkipVerify) "true") -}}
{{- fail "agentManager.caSecret and agentManager.insecureSkipVerify are both set: set one." -}}
{{- end -}}
{{- range $section, $names := .Values.config -}}
{{- if not (or (kindIs "map" $names) (kindIs "invalid" $names)) -}}
{{- fail (printf "config.%s is not a section: each setting is nested under its section, as in observability.yaml, such as config.controller.keys_url (--set config.controller.keys_url=...)." $section) -}}
{{- end -}}
{{- if kindIs "map" $names -}}
{{- range $k, $v := $names -}}
{{- if or (kindIs "map" $v) (kindIs "slice" $v) -}}
{{- fail (printf "config.%s.%s is not a single value." $section $k) -}}
{{- end -}}
{{- if hasSuffix "password" $k -}}
{{- fail (printf "config.%s.%s is a password, and no password goes in config: the bundled ClickHouse's are made at install, and your own ClickHouse's are read from clickhouse.existingSecret." $section $k) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- $owned := dict
  "controller.channel_url" "set agentManager.internalUrl"
  "controller.credential_file" "set agentManager.credential"
  "controller.core_insecure_skip_verify" "set agentManager.insecureSkipVerify"
  "controller.signing_key_file" "the init Job writes the signing key into its own Secret"
  "controller.encryption_key_file" "the init Job writes the encryption key beside the signing key"
  "controller.database_url" "set controller.database.url"
  "controller.database_user" "set controller.database.user"
  "controller.database_file" "the chart keeps the SQLite file on its PersistentVolumeClaim"
  "controller.listen" "observability-controller listens on its container's port 8080"
  "collector.keys_url" "the collector reads observability-controller's Service"
  "controller.file_owner" "Secrets carry no file owner"
  "migrate.file_owner" "Secrets carry no file owner"
  "store.file_owner" "Secrets carry no file owner"
  "collector.file_owner" "Secrets carry no file owner"
-}}
{{- range $section, $names := .Values.config -}}
{{- range $k, $v := $names -}}
{{- $key := printf "%s.%s" $section $k -}}
{{- if and (hasKey $owned $key) (ne (toString $v) "") (not (kindIs "invalid" $v)) -}}
{{- fail (printf "config.%s is set by the chart: %s." $key (get $owned $key)) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- $db := .Values.controller.database -}}
{{- if and (gt (int .Values.controller.replicas) 1) (not $db.url) -}}
{{- fail (printf "controller.replicas is %d, but controller.database.url is unset: SQLite takes one observability-controller, and several copies share one PostgreSQL database (README.md)." (int .Values.controller.replicas)) -}}
{{- end -}}
{{- if and .Values.runner.enabled (gt (int .Values.controller.replicas) 1) -}}
{{- fail (printf "runner.enabled is true and controller.replicas is %d: a runner must reach one observability-controller, since a batch is held in the memory of the copy that handed it out. With several copies a runner's renew or result reaches another copy, which answers 409, and the batch is scored again. Set controller.replicas=1 to run evaluation runners." (int .Values.controller.replicas)) -}}
{{- end -}}
{{- if and $db.url (or (not $db.user) (not $db.existingSecret)) -}}
{{- fail "controller.database.url is set, so controller.database.user and controller.database.existingSecret are required: the PostgreSQL login, and a Secret in this namespace with its password under the key password." -}}
{{- end -}}
{{- $set := include "obs.settings" . | fromYaml -}}
{{- $ch := .Values.clickhouse -}}
{{- if $ch.bundled -}}
{{- if index (default (dict) .Values.config.clickhouse) "url" -}}
{{- fail "config.clickhouse.url is set, but clickhouse.bundled is true: the bundled ClickHouse's URL is the chart's. For your own ClickHouse, set clickhouse.bundled=false." -}}
{{- end -}}
{{- if $ch.existingSecret -}}
{{- fail "clickhouse.existingSecret is set, but clickhouse.bundled is true: the init Job generates the bundled ClickHouse's passwords. For your own ClickHouse, set clickhouse.bundled=false." -}}
{{- end -}}
{{- else -}}
{{- if not (dig "clickhouse" "url" "" $set) -}}
{{- fail "config.clickhouse.url is required: your ClickHouse's HTTP(S) URL, https://clickhouse.example.com:8443. For a trial, set clickhouse.bundled=true instead to run the bundled ClickHouse." -}}
{{- end -}}
{{- if not $ch.existingSecret -}}
{{- fail "clickhouse.existingSecret is required: a Secret with your ClickHouse logins' passwords, under migrator-password, reader-password, cleaner-password, scorer-password and writer-password (README.md). For a trial, set clickhouse.bundled=true instead to run the bundled ClickHouse." -}}
{{- end -}}
{{- end -}}
{{- /* The keys that check users' tokens, as serve checks them. */ -}}
{{- $issuers := list -}}
{{- range splitList "," (toString (dig "controller" "key_manager_issuer" "" $set | default "amp-file-auth")) -}}
{{- if trim . -}}{{- $issuers = append $issuers (trim .) -}}{{- end -}}
{{- end -}}
{{- $providers := 0 -}}
{{- range $issuers -}}
{{- if regexMatch `(?i)^https?://[^/\s]+` . -}}{{- $providers = add1 $providers -}}{{- end -}}
{{- end -}}
{{- if dig "controller" "key_manager_jwks_url" "" $set -}}
{{- if has "amp-file-auth" $issuers -}}
{{- fail "config.controller.key_manager_jwks_url is set: set config.controller.key_manager_issuer to the identity provider's issuer too." -}}
{{- end -}}
{{- else if and (eq $providers 0) (not (or (dig "controller" "keys_url" "" $set) (dig "controller" "core_host" "" $set))) -}}
{{- fail "config.controller.keys_url is required with file sign-in: Agent Manager's public keys, which check users' tokens, at <public URL>/auth/external/jwks.json, or http://amp.amp.svc:8080/auth/external/jwks.json with both in one cluster. With an identity provider, set config.controller.key_manager_issuer to its issuer URL instead." -}}
{{- else if and (gt $providers 0) (gt (len $issuers) 1) -}}
{{- fail "config.controller.key_manager_issuer names an identity provider and other issuers: set config.controller.key_manager_jwks_url to the keys address they share." -}}
{{- end -}}
{{- range $c := list "controller" "collector" -}}
{{- $ing := (index $.Values $c).ingress -}}
{{- if and $ing.enabled (not $ing.host) -}}
{{- fail (printf "%s.ingress.host is required with %s.ingress.enabled." $c $c) -}}
{{- end -}}
{{- end -}}
{{- end -}}
