{{/*
The fixed name of Agent Manager's resources. The bundled gateway's chart
refers to the amp Service and the amp-gateway-* Secrets by name, and cannot
read the release name, so the names do not follow it: one install per
namespace.
*/}}
{{- define "amp.name" -}}amp{{- end -}}

{{- define "amp.labels" -}}
app.kubernetes.io/name: amp
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: {{ .Chart.Name }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end -}}

{{- define "amp.selectorLabels" -}}
app.kubernetes.io/name: amp
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/component: api
{{- end -}}

{{- define "amp.image" -}}
{{- printf "%s:%s" .Values.image.repository (toString .Values.image.tag) -}}
{{- end -}}

{{/* The modules that are on, in the product's order: AMP_MODULES. */}}
{{- define "amp.modules" -}}
{{- $on := list -}}
{{- range $name := list "ai-gateway" "observability" "ai-hub" -}}
{{- $m := index $.Values.modules $name | default dict -}}
{{- if $m.enabled -}}{{- $on = append $on $name -}}{{- end -}}
{{- end -}}
{{- range $name, $m := .Values.modules -}}
{{- if and (not (has $name (list "ai-gateway" "observability" "ai-hub"))) $m.enabled -}}
{{- $on = append $on $name -}}
{{- end -}}
{{- end -}}
{{- if $on -}}{{- join "," $on -}}{{- else -}}none{{- end -}}
{{- end -}}

{{/* The Secrets the init Job writes, once. */}}
{{- define "amp.secretNames" -}}
secrets: amp-secrets
admin: amp-admin
gatewayToken: amp-gateway-token
gatewayKey: amp-gateway-encryption-key
gatewayTls: amp-gateway-listener-tls
{{- end -}}

{{/*
amp.yaml: the chart's settings, with .Values.config merged over them. The
modules list holds every module's settings; AMP_MODULES decides which are on.
*/}}
{{- define "amp.config" -}}
{{- $gw := .Values.aiGateway.defaultGateway -}}
{{- $obs := index .Values.modules "observability" | default dict -}}
{{- $aiGateway := dict
  "default_gateway_name" (ternary $gw.name "" .Values.gateway.enabled)
  "default_gateway_vhost" $gw.vhost
  "default_gateway_token" "${file:/amp/gateway-token/token:-}"
-}}
{{- /* Agent card fetches dial the bundled gateway's Service, whatever host
       agents reach it on: its plain HTTP port, so only for an http:// vhost.
       Otherwise they go to each card's own host, over TLS for https://. */ -}}
{{- if and .Values.gateway.enabled (hasPrefix "http://" $gw.vhost) -}}
{{- $_ := set $aiGateway "a2a_card_fetch_dial_addr" (include "amp.gatewayRuntimeAddr" .) -}}
{{- end -}}
{{- $observability := dict -}}
{{- with $obs.otlpUrl }}{{ $_ := set $observability "otlp-endpoint" . }}{{ end -}}
{{- with $obs.queryUrl }}{{ $_ := set $observability "query-url" . }}{{ end -}}
{{- $modules := list (dict "name" "ai-gateway" "config" $aiGateway) -}}
{{- if $observability -}}
{{- $modules = append $modules (dict "name" "observability" "config" $observability) -}}
{{- else -}}
{{- $modules = append $modules (dict "name" "observability") -}}
{{- end -}}
{{- $modules = append $modules (dict "name" "ai-hub") -}}
{{- $cfg := dict
  "server" (dict "public_url" .Values.publicUrl)
  "internal" (dict "server_port" (int .Values.service.internalPort))
  "db" (dict "driver" "sqlite")
  "auth" (dict "mode" .Values.auth.mode)
  "amp" (dict "admin_username" .Values.auth.adminUsername)
  "events" (dict "mode" "embedded")
  "log" (dict "level" .Values.log.level)
  "console" (dict "docs_url" .Values.console.docsUrl "gateway_control_plane_url" .Values.internalUrl "portal_control_plane_url" .Values.internalUrl)
  "modules" $modules
-}}
{{- toYaml (mergeOverwrite $cfg (deepCopy .Values.config)) -}}
{{- end -}}

{{/* The init Job's containers: no privileges, a read-only root. */}}
{{- define "amp.restricted" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: [ALL]
{{- end -}}

{{/* The bundled gateway runtime's Service, as host:port. */}}
{{- define "amp.gatewayRuntimeAddr" -}}
{{- $port := dig "gateway" "gatewayRuntime" "service" "ports" "http" 8080 .Values.gateway -}}
{{- printf "%s-gateway-runtime:%d" .Values.gateway.fullnameOverride (int $port) -}}
{{- end -}}

{{/*
The bundled gateway's chart cannot read this chart's values, so the
addresses it is given for the amp Service are checked against them.
*/}}
{{- define "amp.checkGatewayValues" -}}
{{- if .Values.gateway.enabled -}}
{{- if ne .Values.gateway.fullnameOverride "amp-gateway" -}}
{{- fail "gateway.fullnameOverride must stay amp-gateway: the init Job and aiGateway.defaultGateway refer to the gateway's resources by that name" -}}
{{- end -}}
{{- $host := printf "%s:%d" (include "amp.name" .) (int .Values.service.internalPort) -}}
{{- $got := dig "gateway" "controller" "controlPlane" "host" "" .Values.gateway -}}
{{- if ne $got $host -}}
{{- fail (printf "gateway.gateway.controller.controlPlane.host is %q but the amp Service's internal port makes it %q: set them together" $got $host) -}}
{{- end -}}
{{- $jwks := printf "http://%s:%d/auth/external/jwks.json" (include "amp.name" .) (int .Values.service.port) -}}
{{- $kms := dig "gateway" "config" "policy_configurations" "jwtauth_v1" "keymanagers" list .Values.gateway -}}
{{- range $kms -}}
{{- if eq (toString .name) "agent-manager-service" -}}
{{- $uri := dig "jwks" "remote" "uri" "" . -}}
{{- if ne $uri $jwks -}}
{{- fail (printf "the gateway's agent-manager-service key manager reads %q but the amp Service's port makes it %q: set gateway.gateway.config.policy_configurations.jwtauth_v1.keymanagers to match service.port" $uri $jwks) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
