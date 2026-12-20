{{/*
The name of ACP's resources: the release's. The bundled gateway's
values refer to it (aigw.gateway.controller.controlPlane.host), so it reads nothing but the
release name, which the gateway chart sees too.
*/}}
{{- define "acp.name" -}}{{- .Release.Name | trunc 63 | trimSuffix "-" -}}{{- end -}}

{{- define "acp.labels" -}}
app.kubernetes.io/name: acp
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: {{ .Chart.Name }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end -}}

{{- define "acp.selectorLabels" -}}
app.kubernetes.io/name: acp
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/component: api
{{- end -}}

{{- define "acp.image" -}}
{{- printf "%s:%s" .Values.image.repository (toString .Values.image.tag) -}}
{{- end -}}

{{/* The modules that are on, in the product's order: ACP_MODULES. */}}
{{- define "acp.modules" -}}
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
{{- define "acp.secretNames" -}}
{{- $n := include "acp.name" . -}}
secrets: {{ $n }}-secrets
admin: {{ $n }}-admin
gatewayToken: {{ $n }}-gateway-token
{{- end -}}

{{/*
config.yaml: the chart's settings, with .Values.config merged over them. The
modules list holds every module's settings; ACP_MODULES decides which are on.
*/}}
{{- define "acp.config" -}}
{{- $gw := .Values.aiGateway.defaultGateway -}}
{{- $vhost := include "acp.defaultGatewayVhost" . -}}
{{- $obs := index .Values.modules "observability" | default dict -}}
{{- $aiGateway := dict
  "default_gateway_name" (ternary $gw.name "" .Values.aigw.enabled)
  "default_gateway_vhost" $vhost
  "default_gateway_token" "${file:/acp/gateway-token/token:-}"
-}}
{{- /* Agent card fetches dial the bundled gateway's Service, whatever host
       agents reach it on: its plain HTTP port, so only for an http:// vhost.
       Otherwise they go to each card's own host, over TLS for https://. */ -}}
{{- if and .Values.aigw.enabled (hasPrefix "http://" $vhost) -}}
{{- $_ := set $aiGateway "a2a_card_fetch_dial_addr" (include "acp.gatewayRuntimeAddr" .) -}}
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
  "acp" (dict "admin_username" .Values.auth.adminUsername)
  "events" (dict "mode" "embedded")
  "log" (dict "level" .Values.log.level)
  "console" (dict "docs_url" .Values.console.docsUrl "gateway_control_plane_url" .Values.internalUrl "portal_control_plane_url" .Values.internalUrl)
  "modules" $modules
-}}
{{- toYaml (mergeOverwrite $cfg (deepCopy .Values.config)) -}}
{{- end -}}

{{/* The init Job's containers: no privileges, a read-only root. */}}
{{- define "acp.restricted" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: [ALL]
{{- end -}}

{{/*
The bundled gateway's base name, as the gateway chart makes it: <release>-<name>
where name is aigw.nameOverride (aigw, the dependency's alias, when empty), the bare release when it
already contains the name, or aigw.fullnameOverride. (This chart renders without
the gateway when aigw.enabled is false.)
*/}}
{{- define "acp.gatewayFullname" -}}
{{- $g := .Values.aigw -}}
{{- $name := default "aigw" $g.nameOverride -}}
{{- if $g.fullnameOverride -}}
{{- $g.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{/* The bundled gateway runtime's Service name: the gateway chart adds -gateway-runtime. */}}
{{- define "acp.gatewayRuntimeName" -}}
{{- printf "%s-gateway-runtime" (include "acp.gatewayFullname" .) -}}
{{- end -}}

{{/* The bundled gateway runtime's Service, as host:port. */}}
{{- define "acp.gatewayRuntimeAddr" -}}
{{- $port := dig "gateway" "gatewayRuntime" "service" "ports" "http" 8080 .Values.aigw -}}
{{- printf "%s:%d" (include "acp.gatewayRuntimeName" .) (int $port) -}}
{{- end -}}

{{/*
Where agents call the default gateway: aiGateway.defaultGateway.vhost, or the
bundled gateway runtime's Service.
*/}}
{{- define "acp.defaultGatewayVhost" -}}
{{- .Values.aiGateway.defaultGateway.vhost | default (printf "http://%s" (include "acp.gatewayRuntimeAddr" .)) -}}
{{- end -}}

{{/* The gateway's settings this chart reads, by their nested paths under aigw.gateway. */}}
{{- define "acp.gatewayHost" -}}
{{- dig "gateway" "config" "policy_configurations" "mcpauth_v1" "gatewayhost" "" .Values.aigw -}}
{{- end -}}

{{- define "acp.gatewayJwksUri" -}}
{{- $kms := dig "gateway" "config" "policy_configurations" "jwtauth_v1" "keymanagers" (list) .Values.aigw -}}
{{- if $kms -}}{{- dig "jwks" "remote" "uri" "" (index $kms 0) -}}{{- end -}}
{{- end -}}

{{/*
The image the gateway Secrets hook runs openssl in: the controller's. With
aigw.wso2.subscription.imagePullSecret set, the gateway chart pulls its default
controller image from registry.wso2.com/wso2-api-platform instead of ghcr.io, and so
does the hook; a repository of your own is used as it is, by both.
*/}}
{{- define "acp.gatewayControllerImage" -}}
{{- $img := .Values.aigw.gateway.controller.image -}}
{{- $default := "ghcr.io/wso2/api-platform/gateway-controller" -}}
{{- if and (dig "wso2" "subscription" "imagePullSecret" "" .Values.aigw) (eq (toString $img.repository) $default) -}}
{{- printf "registry.wso2.com/wso2-api-platform/gateway-controller:%s" (toString $img.tag) -}}
{{- else -}}
{{- printf "%s:%s" $img.repository (toString $img.tag) -}}
{{- end -}}
{{- end -}}

{{/*
What the gateway Secrets hook writes: the three Secret names, the token's key,
the listener host, and whether the hook makes the listener certificate (the
Secret is this release's own default name and the provider is secret).
*/}}
{{- define "acp.gatewaySecrets" -}}
{{- $c := .Values.aigw.gateway.controller -}}
{{- $listener := toString $c.tls.secret.name -}}
key: {{ toString $c.encryptionKeys.secretName | quote }}
listener: {{ $listener | quote }}
token: {{ toString $c.controlPlane.token.secretName | quote }}
tokenKey: {{ default "token" $c.controlPlane.token.key | quote }}
host: {{ include "acp.gatewayHost" . | quote }}
selfSigned: {{ and $c.tls.enabled (eq (toString $c.tls.certificateProvider) "secret") (eq $listener (printf "%s-gateway-listener-tls" .Release.Name)) }}
{{- end -}}

{{/*
The values that name this release's own Service are for the release name acp
(values.yaml): the key set URL and the gateway host. Another release name must
set them; this says which and to what.
*/}}
{{- define "acp.checkGateway" -}}
{{- if .Values.aigw.enabled -}}
{{- $name := default "aigw" .Values.aigw.nameOverride -}}
{{- if and (contains $name .Release.Name) (not .Values.aigw.fullnameOverride) -}}
{{- fail (printf "release name %q contains %q, the name of the bundled gateway's objects, which would then share names with ACP's own: install under another release name, or set aigw.nameOverride to a word it does not contain." .Release.Name $name) -}}
{{- end -}}
{{- /* The gateway chart cannot read service.*: its addresses for this release's
       Service must carry the Service's ports. */ -}}
{{- $svc := include "acp.name" . -}}
{{- $host := toString .Values.aigw.gateway.controller.controlPlane.host -}}
{{- if and (hasPrefix (printf "%s:" $svc) $host) (ne $host (printf "%s:%d" $svc (int .Values.service.internalPort))) -}}
{{- fail (printf "aigw.gateway.controller.controlPlane.host is %q but service.internalPort makes it %s:%d: set them together" $host $svc (int .Values.service.internalPort)) -}}
{{- end -}}
{{- $uri := include "acp.gatewayJwksUri" . -}}
{{- if and (hasPrefix (printf "http://%s:" $svc) $uri) (not (hasPrefix (printf "http://%s:%d/" $svc (int .Values.service.port)) $uri)) -}}
{{- fail (printf "aigw.gateway.config.policy_configurations.jwtauth_v1.keymanagers[0].jwks.remote.uri is %q but service.port makes it http://%s:%d/auth/external/jwks.json: set them together. A list replaces the default, so set ACP's whole entry, issuer and name included, in a values file." $uri $svc (int .Values.service.port)) -}}
{{- end -}}
{{- if eq .Values.mode "full" -}}
{{- /* Only the hop to this release's own Service is unverified (ACP's internal
       certificate is self-signed for localhost); a control plane anywhere else is verified.
       A host still at release acp's default is refused below by acp.checkReleaseNames, with the names to set. */ -}}
{{- $hostName := regexReplaceAll ":[0-9]+$" $host "" -}}
{{- $own := has $hostName (list $svc (printf "%s.%s" $svc .Release.Namespace) (printf "%s.%s.svc" $svc .Release.Namespace) (printf "%s.%s.svc.cluster.local" $svc .Release.Namespace)) -}}
{{- if and (not $own) (not (hasPrefix "acp:" $host)) (dig "controller" "controlplane" "insecure_skip_verify" false .Values.aigw.gateway.config) -}}
{{- fail (printf "aigw.gateway.controller.controlPlane.host is %q, not this release's Service, and aigw.gateway.config.controller.controlplane.insecure_skip_verify is true: set it to false and name the CA that signed that server's certificate (ci/gateway-values.yaml), or use mode gateway for a gateway of an ACP elsewhere." $host) -}}
{{- end -}}
{{- $vhost := .Values.aiGateway.defaultGateway.vhost -}}
{{- $want := include "acp.gatewayRuntimeName" . -}}
{{- if $vhost -}}
{{- $want = regexReplaceAll ":[0-9]+$" (regexReplaceAll "/.*$" (regexReplaceAll "^[a-z]+://" $vhost "") "") "" -}}
{{- end -}}
{{- if ne (include "acp.gatewayHost" .) $want -}}
{{- if $vhost -}}
{{- fail (printf "aiGateway.defaultGateway.vhost is %q: set aigw.gateway.config.policy_configurations.mcpauth_v1.gatewayhost to %q, the host the bundled gateway's certificate is issued for." $vhost $want) -}}
{{- else if not (and (ne $svc "acp") (eq (include "acp.gatewayHost" .) "acp-aigw-gateway-runtime")) -}}
{{- /* Still release acp's default: refused below by acp.checkReleaseNames, with the other names. */ -}}
{{- fail (printf "release name %q: set aigw.gateway.config.policy_configurations.mcpauth_v1.gatewayhost to %q, this release's gateway runtime Service." $svc $want) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- include "acp.checkReleaseNames" . -}}
{{- end -}}
{{- end -}}

{{/*
Refuses a release with another name than acp that leaves a gateway setting at its
default in values.yaml: those names are release acp's, and the gateway chart
renders no template to make them follow the release. Says what to set, all at
once: the Secret names, the control plane host, the key set and the listener
host. In mode gateway the host and the token are required by validateMode already. A release
whose runtime Service name is over 63 characters is refused in both modes.
*/}}
{{- define "acp.checkReleaseNames" -}}
{{- $runtime := include "acp.gatewayRuntimeName" . -}}
{{- if gt (len $runtime) 63 -}}
{{- fail (printf "release name %q: the bundled gateway runtime's Service would be named %q, %d characters, over the 63 characters Kubernetes allows. Use a shorter release name (at most 42 characters with the default aigw.nameOverride), or set aigw.fullnameOverride." .Release.Name $runtime (len $runtime)) -}}
{{- end -}}
{{- $svc := include "acp.name" . -}}
{{- if ne $svc "acp" -}}
{{- $c := .Values.aigw.gateway.controller -}}
{{- $full := eq .Values.mode "full" -}}
{{- $set := list -}}
{{- if and $full (hasPrefix "acp:" (toString $c.controlPlane.host)) -}}
{{- $set = append $set (printf "aigw.gateway.controller.controlPlane.host: %s:%d" $svc (int .Values.service.internalPort)) -}}
{{- end -}}
{{- if and $full (eq (toString $c.controlPlane.token.secretName) "acp-gateway-token") -}}
{{- $set = append $set (printf "aigw.gateway.controller.controlPlane.token.secretName: %s-gateway-token" $svc) -}}
{{- end -}}
{{- if and $c.tls.enabled (eq (toString $c.tls.certificateProvider) "secret") (eq (toString $c.tls.secret.name) "acp-gateway-listener-tls") -}}
{{- $set = append $set (printf "aigw.gateway.controller.tls.secret.name: %s-gateway-listener-tls" $svc) -}}
{{- end -}}
{{- if and $c.encryptionKeys.enabled (eq (toString $c.encryptionKeys.secretName) "acp-gateway-encryption-key") -}}
{{- $set = append $set (printf "aigw.gateway.controller.encryptionKeys.secretName: %s-gateway-encryption-key" $svc) -}}
{{- end -}}
{{- $note := "" -}}
{{- if and $full (hasPrefix "http://acp:" (include "acp.gatewayJwksUri" .)) -}}
{{- $set = append $set (printf "aigw.gateway.config.policy_configurations.jwtauth_v1.keymanagers: [{issuer: acp, name: acp, jwks: {remote: {uri: http://%s:%d/auth/external/jwks.json, skipTlsVerify: false}}}]" $svc (int .Values.service.port)) -}}
{{- $note = " A list replaces the default, so give ACP's whole keymanagers entry, not --set ...keymanagers[0].jwks.remote.uri, which drops its issuer and name." -}}
{{- end -}}
{{- /* With an own vhost the listener host is the vhost's, which acp.checkGateway names. */ -}}
{{- if and $full (not .Values.aiGateway.defaultGateway.vhost) (eq (include "acp.gatewayHost" .) "acp-aigw-gateway-runtime") -}}
{{- $set = append $set (printf "aigw.gateway.config.policy_configurations.mcpauth_v1.gatewayhost: %s" $runtime) -}}
{{- end -}}
{{- if $set -}}
{{- fail (printf "release name %q: the defaults in values.yaml are release acp's names. Set, in a values file: %s.%s" $svc (join "; " $set) $note) -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
Refuses a mode other than full or gateway, and a gateway-mode release still
pointed at an ACP of its own: in mode gateway there is none, so the
bundled defaults (this release's Service, the init Job's token, the
unverified connection) are wrong.
*/}}
{{- define "acp.validateMode" -}}
{{- if not (has .Values.mode (list "full" "gateway")) -}}
{{- fail (printf "mode is %q: set full (ACP with the bundled gateway) or gateway (one gateway for an ACP elsewhere)." (toString .Values.mode)) -}}
{{- end -}}
{{- if and (eq .Values.mode "full") .Values.aigw.enabled -}}
{{- /* The init Job writes <release>-gateway-token, under the key token, and the Secrets hook looks for the name the
       gateway reads. The default of release acp is named with the other defaults, by
       acp.checkReleaseNames. */ -}}
{{- $token := toString .Values.aigw.gateway.controller.controlPlane.token.secretName -}}
{{- $written := printf "%s-gateway-token" (include "acp.name" .) -}}
{{- if and (ne $token $written) (ne $token "acp-gateway-token") -}}
{{- fail (printf "aigw.gateway.controller.controlPlane.token.secretName is %q, but in mode full the init Job writes the gateway's token to %s and the gateway has to read that one: set it to %s." $token $written $written) -}}
{{- end -}}
{{- $tokenKey := toString (default "token" .Values.aigw.gateway.controller.controlPlane.token.key) -}}
{{- if ne $tokenKey "token" -}}
{{- fail (printf "aigw.gateway.controller.controlPlane.token.key is %q, but in mode full the init Job writes the gateway's token under the key token: remove it or set it to token." $tokenKey) -}}
{{- end -}}
{{- end -}}
{{- if eq .Values.mode "gateway" -}}
{{- if not .Values.aigw.enabled -}}
{{- fail "aigw.enabled is false but mode is gateway: a gateway-mode release installs only the gateway." -}}
{{- end -}}
{{- if .Values.ingress.enabled -}}
{{- fail "ingress.enabled is for ACP's console and API: mode gateway installs no ACP. Expose the gateway with aigw.gateway.gatewayRuntime.service." -}}
{{- end -}}
{{- $c := .Values.aigw.gateway.controller -}}
{{- if hasPrefix "acp:" (toString $c.controlPlane.host) -}}
{{- fail "aigw.gateway.controller.controlPlane.host is required in mode gateway: ACP's internal server, <host>:<port>." -}}
{{- end -}}
{{- if hasPrefix "http://acp:" (include "acp.gatewayJwksUri" .) -}}
{{- fail "aigw.gateway.config.policy_configurations.jwtauth_v1.keymanagers is required in mode gateway: an entry whose jwks.remote.uri is <ACP's public URL>/auth/external/jwks.json (ci/gateway-values.yaml)." -}}
{{- end -}}
{{- if eq (include "acp.gatewayHost" .) "acp-aigw-gateway-runtime" -}}
{{- fail "aigw.gateway.config.policy_configurations.mcpauth_v1.gatewayhost is required in mode gateway: the host name agents call the gateway at." -}}
{{- end -}}
{{- /* Still the default, the init Job's Secret of release acp: name the Secret you made. */ -}}
{{- if eq (toString $c.controlPlane.token.secretName) "acp-gateway-token" -}}
{{- fail "aigw.gateway.controller.controlPlane.token.secretName is required in mode gateway: the Secret that holds the token from the console. Not acp-gateway-token, the bundled gateway's." -}}
{{- end -}}
{{- /* A gateway connecting anywhere but this release's own Service verifies. */ -}}
{{- if dig "controller" "controlplane" "insecure_skip_verify" false .Values.aigw.gateway.config -}}
{{- fail "aigw.gateway.config.controller.controlplane.insecure_skip_verify is true: in mode gateway the gateway verifies ACP's certificate. Set it to false and name the CA that signed it (ci/gateway-values.yaml)." -}}
{{- end -}}
{{- include "acp.checkReleaseNames" . -}}
{{- end -}}
{{- end -}}
