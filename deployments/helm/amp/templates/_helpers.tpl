{{/*
The name of Agent Manager's resources: the release's. The bundled gateway's
values refer to it (gateway.controlPlane.url), so it reads nothing but the
release name, which the gateway chart sees too.
*/}}
{{- define "amp.name" -}}{{- .Release.Name | trunc 63 | trimSuffix "-" -}}{{- end -}}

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
{{- $n := include "amp.name" . -}}
secrets: {{ $n }}-secrets
admin: {{ $n }}-admin
gatewayToken: {{ $n }}-gateway-token
{{- end -}}

{{/*
amp.yaml: the chart's settings, with .Values.config merged over them. The
modules list holds every module's settings; AMP_MODULES decides which are on.
*/}}
{{- define "amp.config" -}}
{{- $gw := .Values.aiGateway.defaultGateway -}}
{{- $vhost := include "amp.defaultGatewayVhost" . -}}
{{- $obs := index .Values.modules "observability" | default dict -}}
{{- $aiGateway := dict
  "default_gateway_name" (ternary $gw.name "" .Values.gateway.enabled)
  "default_gateway_vhost" $vhost
  "default_gateway_token" "${file:/amp/gateway-token/token:-}"
-}}
{{- /* Agent card fetches dial the bundled gateway's Service, whatever host
       agents reach it on: its plain HTTP port, so only for an http:// vhost.
       Otherwise they go to each card's own host, over TLS for https://. */ -}}
{{- if and .Values.gateway.enabled (hasPrefix "http://" $vhost) -}}
{{- $_ := set $aiGateway "a2a_card_fetch_dial_addr" (include "amp.gatewayRuntimeAddr" .) -}}
{{- end -}}
{{- $observability := dict -}}
{{- with $obs.otlpEndpoint }}{{ $_ := set $observability "otlp_endpoint" . }}{{ end -}}
{{- with $obs.controllerUrl }}{{ $_ := set $observability "controller_url" . }}{{ end -}}
{{- with $obs.gatewayOtlpEndpoint }}{{ $_ := set $observability "gateway_otlp_endpoint" . }}{{ end -}}
{{- $modules := list (dict "name" "ai-gateway" "config" $aiGateway) -}}
{{- if $observability -}}
{{- $modules = append $modules (dict "name" "observability" "config" $observability) -}}
{{- else -}}
{{- $modules = append $modules (dict "name" "observability") -}}
{{- end -}}
{{- $modules = append $modules (dict "name" "ai-hub") -}}
{{- $shadow := index .Values.modules "shadow-ai-discovery" | default dict -}}
{{- if $shadow.scannerImage -}}
{{- $modules = append $modules (dict "name" "shadow-ai-discovery" "config" (dict "scanner_image" $shadow.scannerImage)) -}}
{{- end -}}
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

{{/*
The bundled gateway's base name, as its chart's gateway.fullname makes it
(this chart renders without it when gateway.enabled is false):
<release>-gateway, or the gateway's fullnameOverride.
*/}}
{{- define "amp.gatewayFullname" -}}
{{- $name := .Values.gateway.fullnameOverride -}}
{{- if not $name -}}
{{- $name = printf "%s-%s" .Release.Name (default "gateway" .Values.gateway.nameOverride) -}}
{{- end -}}
{{- if gt (len $name) 47 -}}
{{- printf "%s-%s" ($name | trunc 41 | trimSuffix "-") (sha256sum $name | trunc 5) -}}
{{- else -}}
{{- $name | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{/* The bundled gateway runtime's Service, as host:port. */}}
{{- define "amp.gatewayRuntimeAddr" -}}
{{- $port := dig "runtime" "service" "ports" "http" 8080 .Values.gateway -}}
{{- printf "%s-runtime:%d" (include "amp.gatewayFullname" .) (int $port) -}}
{{- end -}}

{{/*
Where agents call the default gateway: aiGateway.defaultGateway.vhost, or the
bundled gateway runtime's Service.
*/}}
{{- define "amp.defaultGatewayVhost" -}}
{{- .Values.aiGateway.defaultGateway.vhost | default (printf "http://%s" (include "amp.gatewayRuntimeAddr" .)) -}}
{{- end -}}

{{/*
The bundled gateway issues its listener certificate for gateway.listener.host,
which follows the runtime's Service. An own vhost needs it set to the vhost's
host, which the gateway chart cannot read from here.
*/}}
{{- define "amp.checkGateway" -}}
{{- if .Values.gateway.enabled -}}
{{- /* The gateway chart cannot read service.*: its addresses for this release's
       Service must carry the Service's ports. */ -}}
{{- $svc := include "amp.name" . -}}
{{- $url := tpl (toString .Values.gateway.controlPlane.url) . -}}
{{- if and (hasPrefix (printf "https://%s:" $svc) $url) (ne (trimSuffix "/" $url) (printf "https://%s:%d" $svc (int .Values.service.internalPort))) -}}
{{- fail (printf "gateway.controlPlane.url is %q but service.internalPort makes it https://%s:%d: set them together" $url $svc (int .Values.service.internalPort)) -}}
{{- end -}}
{{- $jwks := tpl (toString .Values.gateway.amp.jwksUrl) . -}}
{{- if and (hasPrefix (printf "http://%s:" $svc) $jwks) (not (hasPrefix (printf "http://%s:%d/" $svc (int .Values.service.port)) $jwks)) -}}
{{- fail (printf "gateway.amp.jwksUrl is %q but service.port makes it http://%s:%d/auth/external/jwks.json: set them together" $jwks $svc (int .Values.service.port)) -}}
{{- end -}}
{{- end -}}
{{- if and .Values.gateway.enabled .Values.aiGateway.defaultGateway.vhost -}}
{{- $host := regexReplaceAll ":[0-9]+$" (regexReplaceAll "/.*$" (regexReplaceAll "^[a-z]+://" .Values.aiGateway.defaultGateway.vhost "") "") "" -}}
{{- if ne (toString .Values.gateway.listener.host) $host -}}
{{- fail (printf "aiGateway.defaultGateway.vhost is %q: set gateway.listener.host to %q, the host the bundled gateway's certificate is issued for." .Values.aiGateway.defaultGateway.vhost $host) -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
Refuses a mode other than full or gateway, and a gateway-mode release still
pointed at an Agent Manager of its own: in mode gateway there is none, so the
bundled defaults (this release's Service and the init Job's token) are wrong.
*/}}
{{- define "amp.validateMode" -}}
{{- if not (has .Values.mode (list "full" "gateway")) -}}
{{- fail (printf "mode is %q: set full (Agent Manager with the bundled gateway) or gateway (one gateway for an Agent Manager elsewhere)." (toString .Values.mode)) -}}
{{- end -}}
{{- if eq .Values.mode "gateway" -}}
{{- $g := .Values.gateway -}}
{{- if not $g.enabled -}}
{{- fail "gateway.enabled is false but mode is gateway: a gateway-mode release installs only the gateway." -}}
{{- end -}}
{{- if .Values.ingress.enabled -}}
{{- fail "ingress.enabled is for Agent Manager's console and API: mode gateway installs no Agent Manager. Expose the gateway with gateway.runtime.service." -}}
{{- end -}}
{{- $self := printf "://%s:" .Release.Name -}}
{{- if contains $self (tpl (toString $g.controlPlane.url) .) -}}
{{- fail "gateway.controlPlane.url is required in mode gateway: Agent Manager's internal server, https://<host>:<port>." -}}
{{- end -}}
{{- if contains $self (tpl (toString $g.amp.jwksUrl) .) -}}
{{- fail "gateway.amp.jwksUrl is required in mode gateway: <Agent Manager's public URL>/auth/external/jwks.json." -}}
{{- end -}}
{{- /* Still the default, the init Job's Secret: an explicit name, even the same one, is the user's. */ -}}
{{- if and (not $g.controlPlane.token.value) (contains "{{ .Release.Name }}-gateway-token" (toString $g.controlPlane.token.existingSecret)) -}}
{{- fail "gateway.controlPlane.token is required in mode gateway: set existingSecret to a Secret holding the token from the console, or set value." -}}
{{- end -}}
{{- end -}}
{{- end -}}
