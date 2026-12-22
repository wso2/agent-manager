#!/usr/bin/env bash
# Render assertions for wso2-agent-manager.
# Run: bash deployments/helm-charts/wso2-agent-manager/tests/render.sh
#
# Covers the derived auth values that plain `helm template` with default values
# cannot distinguish from hardcoded ones: OAUTH_AUTHORIZATION_SERVERS falling
# back to keyManager.issuer, and serverPublicURL being appended to
# keyManager.audience. Both are invisible at install time and surface only as a
# broken MCP login — `invalid_target` on authorize if the advertised
# authorization server is wrong, or 401 on every tool call if the audience is
# (see issues #1414 and #1424).
set -uo pipefail

CHART_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
FAILURES=0

# cm_value <key> [helm --set args...] -> the rendered value of ConfigMap data key <key>
# A render failure is reported rather than silently becoming an empty value, so a
# crash cannot look like a wrong value.
cm_value() {
  local key="$1" rendered
  shift
  if ! rendered="$(helm template test-release "$CHART_DIR" \
    --show-only "${CM_TEMPLATE:-templates/agent-manager-service/configmap.yaml}" "$@" 2>&1)"; then
    printf 'helm template failed: %s\n' "$rendered" >&2
    return 1
  fi
  awk -v k="$key" '
    $1 == k":" {
      sub(/^[[:space:]]*[^:]+:[[:space:]]*/, "")
      sub(/[[:space:]]+$/, "")
      gsub(/^"|"$/, "")
      print
      exit
    }
  ' <<<"$rendered"
}

assert_cm() {
  local label="$1" key="$2" expected="$3"
  shift 3
  local actual
  actual="$(cm_value "$key" "$@")"
  if [[ "$expected" == "$actual" ]]; then
    printf 'ok   - %s\n' "$label"
  else
    printf 'FAIL - %s\n      expected %s: %q\n      actual   %s: %q\n' \
      "$label" "$key" "$expected" "$key" "$actual"
    FAILURES=$((FAILURES + 1))
  fi
}

CLIENTS="urn:wso2:amp,amp-console-client,amp-api-client,amp-shadow-scan-client,amp-publisher-*,amctl,am-mcp"

# Defaults must stay byte-identical to the pre-derivation literals, so existing
# installs and quick-start (which passes no overrides) are unaffected.
assert_cm "default audience keeps the gateway resource entry" \
  KEY_MANAGER_AUDIENCE "${CLIENTS},http://api.amp.localhost:8080/mcp"
assert_cm "default authorization servers fall back to the default issuer" \
  OAUTH_AUTHORIZATION_SERVERS "http://thunder.amp.localhost:8080"
assert_cm "platform Thunder targets its derived System resource by default" \
  AMP_USE_THUNDER_DEFAULT_RESOURCE_SERVER "false"
assert_cm "platform Thunder has no custom System resource identifier by default" \
  AMP_THUNDER_SYSTEM_RESOURCE_IDENTIFIER ""
assert_cm "platform Thunder can use its configured default resource server" \
  AMP_USE_THUNDER_DEFAULT_RESOURCE_SERVER "true" \
  --set agentManagerService.config.thunder.useDefaultResourceServer=true
assert_cm "platform Thunder accepts a custom System resource identifier" \
  AMP_THUNDER_SYSTEM_RESOURCE_IDENTIFIER "urn:example:thunder-system" \
  --set agentManagerService.config.thunder.systemResourceIdentifier=urn:example:thunder-system
assert_cm "MCP token audience check is on by default" \
  MCP_AUDIENCE_VALIDATION_ENABLED "true"
assert_cm "MCP token audience check can be turned off" \
  MCP_AUDIENCE_VALIDATION_ENABLED "false" \
  --set agentManagerService.config.mcpAudienceValidation.enabled=false

# Issue #1424: one issuer override has to move the advertised authorization
# server too, or MCP clients discover an authorization server whose tokens this
# service then rejects.
assert_cm "issuer override moves the advertised authorization server" \
  OAUTH_AUTHORIZATION_SERVERS "https://thunder.example.com" \
  --set agentManagerService.config.keyManager.issuer=https://thunder.example.com
assert_cm "explicit authorization servers win over the issuer" \
  OAUTH_AUTHORIZATION_SERVERS "https://as.example.com" \
  --set agentManagerService.config.keyManager.issuer=https://thunder.example.com \
  --set agentManagerService.config.oauthAuthorizationServers=https://as.example.com

# Issue #1414: serverPublicURL is the RFC 8707 resource identifier MCP tokens are
# minted with, so it must reach the audience list with "/mcp" appended and no
# trailing slash (per the MCP spec's canonical-URI guidance).
assert_cm "serverPublicURL override is appended to the audience" \
  KEY_MANAGER_AUDIENCE "${CLIENTS},https://api.example.com/mcp" \
  --set agentManagerService.config.serverPublicURL=https://api.example.com
assert_cm "a serverPublicURL that already ends in a slash is not doubled" \
  KEY_MANAGER_AUDIENCE "${CLIENTS},https://api.example.com/mcp" \
  --set agentManagerService.config.serverPublicURL=https://api.example.com/
assert_cm "an audience that already lists the resource gains no duplicate" \
  KEY_MANAGER_AUDIENCE "amp,https://api.example.com/mcp" \
  --set agentManagerService.config.serverPublicURL=https://api.example.com \
  --set 'agentManagerService.config.keyManager.audience=amp\,https://api.example.com/mcp'
assert_cm "whitespace in the audience does not defeat the duplicate check" \
  KEY_MANAGER_AUDIENCE "amp,https://api.example.com/mcp" \
  --set agentManagerService.config.serverPublicURL=https://api.example.com \
  --set 'agentManagerService.config.keyManager.audience=amp\, https://api.example.com/mcp'
assert_cm "an empty serverPublicURL appends nothing and leaves no trailing comma" \
  KEY_MANAGER_AUDIENCE "$CLIENTS" \
  --set-string agentManagerService.config.serverPublicURL=
assert_cm "a stray comma in the audience does not produce an empty entry" \
  KEY_MANAGER_AUDIENCE "amp,https://api.example.com/mcp" \
  --set agentManagerService.config.serverPublicURL=https://api.example.com \
  --set 'agentManagerService.config.keyManager.audience=amp\,'

# env_value <template-path> <env-name> [helm --set args...] -> value of that env var,
# or empty when the variable is not rendered at all.
env_value() {
  local tmpl="$1" name="$2" rendered
  shift 2
  if ! rendered="$(helm template test-release "$CHART_DIR" \
    --show-only "$tmpl" "$@" 2>&1)"; then
    printf 'helm template failed: %s\n' "$rendered" >&2
    return 1
  fi
  awk -v n="$name" '
    $1 == "-" && $2 == "name:" { in_var = ($3 == n); next }
    in_var && $1 == "value:" {
      sub(/^[[:space:]]*value:[[:space:]]*/, "")
      sub(/[[:space:]]+$/, "")
      gsub(/^"|"$/, "")
      print
      exit
    }
  ' <<<"$rendered"
}

assert_env() {
  local label="$1" tmpl="$2" key="$3" expected="$4"
  shift 4
  local actual
  actual="$(env_value "$tmpl" "$key" "$@")"
  if [[ "$expected" == "$actual" ]]; then
    printf 'ok   - %s\n' "$label"
  else
    printf 'FAIL - %s\n      expected %s: %q\n      actual   %s: %q\n' \
      "$label" "$key" "$expected" "$key" "$actual"
    FAILURES=$((FAILURES + 1))
  fi
}

API_TMPL=templates/agent-manager-service/deployment.yaml
MIG_TMPL=templates/jobs/db-migration-job.yaml
EXTERNAL=(--set postgresql.enabled=false --set postgresql.external.host=db.example.com)

# The database connection carries no TLS settings unless asked for, so the DSN
# stays byte-identical to pre-DB_SSL_MODE builds and pgx keeps its "prefer"
# default. Both workloads connect, so both must agree.
assert_env "default renders no SSL mode for the API" "$API_TMPL" DB_SSL_MODE ""
assert_env "default renders no SSL mode for the migration job" "$MIG_TMPL" DB_SSL_MODE ""
assert_env "external without an SSL mode renders none for the API" \
  "$API_TMPL" DB_SSL_MODE "" "${EXTERNAL[@]}"
assert_env "external without an SSL mode renders none for the migration job" \
  "$MIG_TMPL" DB_SSL_MODE "" "${EXTERNAL[@]}"

# A configured mode has to reach the migration job too: it runs the same binary
# against the same database, so a mode set only on the API would leave the
# post-install migration hook connecting in plaintext.
assert_env "sslMode reaches the API" "$API_TMPL" DB_SSL_MODE "require" \
  "${EXTERNAL[@]}" --set postgresql.external.sslMode=require
assert_env "sslMode reaches the migration job" "$MIG_TMPL" DB_SSL_MODE "require" \
  "${EXTERNAL[@]}" --set postgresql.external.sslMode=require
assert_env "sslRootCert reaches the API" "$API_TMPL" DB_SSL_ROOT_CERT "system" \
  "${EXTERNAL[@]}" --set postgresql.external.sslMode=verify-full \
  --set postgresql.external.sslRootCert=system
assert_env "sslRootCert reaches the migration job" "$MIG_TMPL" DB_SSL_ROOT_CERT "system" \
  "${EXTERNAL[@]}" --set postgresql.external.sslMode=verify-full \
  --set postgresql.external.sslRootCert=system

# Migration 043 derives a full URL for existing handle-only rows. The hook must
# receive the same deployment origin settings as the API or a TLS/custom-domain
# upgrade would backfill localhost URLs even though live writes are correct.
assert_env "IDP base domain reaches the migration job" \
  "$MIG_TMPL" IDP_HOST_BASE_DOMAIN "amp.example.com" \
  --set agentManagerService.config.idpHostBaseDomain=amp.example.com
assert_env "TLS setting reaches the migration job" \
  "$MIG_TMPL" TLS_ENABLED "true" \
  --set agentManagerService.config.tlsEnabled=true

# The bundled PostgreSQL serves plaintext, so an sslMode left over from an
# external configuration must not be applied to it — that would fail the API pod
# and the migration hook on an otherwise working default install.
assert_env "sslMode is ignored for the in-cluster database" \
  "$API_TMPL" DB_SSL_MODE "" --set postgresql.external.sslMode=require

# secret_ref <template-path> <env-name> <name|key> [helm --set args...] -> the
# requested field from that env var's secretKeyRef.
secret_ref() {
  local tmpl="$1" name="$2" field="$3" rendered
  shift 3
  if ! rendered="$(helm template test-release "$CHART_DIR" \
    --show-only "$tmpl" "$@" 2>&1)"; then
    printf 'helm template failed: %s\n' "$rendered" >&2
    return 1
  fi
  awk -v n="$name" -v f="$field" '
    $1 == "-" && $2 == "name:" { in_var = ($3 == n); next }
    in_var && $1 == f":" {
      value = $2
      gsub(/^"|"$/, "", value)
      print value
      exit
    }
  ' <<<"$rendered"
}

assert_secret_ref() {
  local label="$1" tmpl="$2" env_name="$3" field="$4" expected="$5"
  shift 5
  local actual
  actual="$(secret_ref "$tmpl" "$env_name" "$field" "$@")"
  if [[ "$expected" == "$actual" ]]; then
    printf 'ok   - %s\n' "$label"
  else
    printf 'FAIL - %s\n      expected secretKeyRef.%s: %q\n      actual   secretKeyRef.%s: %q\n' \
      "$label" "$field" "$expected" "$field" "$actual"
    FAILURES=$((FAILURES + 1))
  fi
}

# secret_has_key <key> [helm --set args...] -> yes when the chart-managed
# agent-manager Secret emits that stringData key.
secret_has_key() {
  local key="$1" rendered
  shift
  if ! rendered="$(helm template test-release "$CHART_DIR" \
    --show-only templates/agent-manager-service/secret.yaml "$@" 2>&1)"; then
    printf 'helm template failed: %s\n' "$rendered" >&2
    return 1
  fi
  if awk -v k="$key" '
      $1 == "stringData:" { in_data = 1; next }
      in_data && $1 == k":" { found = 1 }
      END { exit(found ? 0 : 1) }
    ' <<<"$rendered"; then
    printf 'yes\n'
  else
    printf 'no\n'
  fi
}

assert_secret_key() {
  local label="$1" key="$2" expected="$3"
  shift 3
  local actual
  actual="$(secret_has_key "$key" "$@")"
  if [[ "$expected" == "$actual" ]]; then
    printf 'ok   - %s\n' "$label"
  else
    printf 'FAIL - %s\n      expected key %q present: %s\n      actual: %s\n' \
      "$label" "$key" "$expected" "$actual"
    FAILURES=$((FAILURES + 1))
  fi
}

# existingSecretKey belongs to an external Secret. Without existingSecret, the
# chart-managed Secret retains its stable built-in keys and every consumer must
# reference those keys even if a stray custom key value is supplied.
assert_secret_key "generated Secret retains the fixed API key" api-key yes \
  --set agentManagerService.config.apiKey.existingSecretKey=custom-api-key
assert_secret_key "generated Secret does not emit the external-only custom API key" custom-api-key no \
  --set agentManagerService.config.apiKey.existingSecretKey=custom-api-key
assert_secret_ref "generated API Secret ignores an external-only custom key in the API" \
  "$API_TMPL" API_KEY_VALUE key api-key \
  --set agentManagerService.config.apiKey.existingSecretKey=custom-api-key
assert_secret_ref "generated API Secret ignores an external-only custom key in migrations" \
  "$MIG_TMPL" API_KEY_VALUE key api-key \
  --set agentManagerService.config.apiKey.existingSecretKey=custom-api-key
assert_secret_ref "external API Secret honors its custom key in the API" \
  "$API_TMPL" API_KEY_VALUE key custom-api-key \
  --set agentManagerService.config.apiKey.existingSecret=external-api \
  --set agentManagerService.config.apiKey.existingSecretKey=custom-api-key
assert_secret_ref "external API Secret honors its custom key in migrations" \
  "$MIG_TMPL" API_KEY_VALUE key custom-api-key \
  --set agentManagerService.config.apiKey.existingSecret=external-api \
  --set agentManagerService.config.apiKey.existingSecretKey=custom-api-key
assert_secret_ref "generated GitHub Secret ignores an external-only custom key" \
  "$API_TMPL" GITHUB_TOKEN key github-token \
  --set agentManagerService.config.github.existingSecretKey=custom-github-key
assert_secret_ref "external GitHub Secret honors its custom key" \
  "$API_TMPL" GITHUB_TOKEN key custom-github-key \
  --set agentManagerService.config.github.existingSecret=external-github \
  --set agentManagerService.config.github.existingSecretKey=custom-github-key
assert_secret_ref "generated encryption Secret ignores an external-only custom key" \
  "$API_TMPL" ENCRYPTION_KEY key encryption-key \
  --set agentManagerService.config.encryptionKey.existingSecretKey=custom-encryption-key
assert_secret_ref "external encryption Secret honors its custom key" \
  "$API_TMPL" ENCRYPTION_KEY key custom-encryption-key \
  --set agentManagerService.config.encryptionKey.existingSecret=external-encryption \
  --set agentManagerService.config.encryptionKey.existingSecretKey=custom-encryption-key

# flatten_items <block-key> — reads YAML on stdin and prints one line per list
# item in the first block with that key, fields joined by "; ". Flattening is
# what lets a check require two fields on the SAME item, which independent greps
# over the whole document cannot express.
flatten_items() {
  awk -v key="$1" '
    function ind(s) { match(s, /^ */); return RLENGTH }
    !inblk && $0 ~ "^ *"key":[ ]*$" { inblk = 1; bi = ind($0); next }
    inblk {
      if ($0 ~ /^[ ]*$/) { next }
      if (ind($0) <= bi) { if (buf != "") print buf; exit }
      if ($0 ~ /^ *- /) { if (buf != "") print buf; buf = "" }
      line = $0
      sub(/^ *-? */, "", line)
      sub(/ +$/, "", line)
      buf = (buf == "" ? line : buf "; " line)
    }
    END { if (buf != "") print buf }
  '
}

# mounts_ca <template-path> [helm --set args...] -> "yes" only when the container
# has a volumeMounts item carrying BOTH the volume name and the mount path, and
# the pod spec declares a volume of that name. A template emitting one without
# the other is broken, so both are required rather than matched independently.
mounts_ca() {
  local tmpl="$1" rendered
  shift
  if ! rendered="$(helm template test-release "$CHART_DIR" \
    --show-only "$tmpl" "$@" 2>&1)"; then
    printf 'helm template failed: %s\n' "$rendered" >&2
    return 1
  fi
  if flatten_items volumeMounts <<<"$rendered" \
       | grep 'name: db-ca' | grep -q 'mountPath: /etc/db-ca' \
     && flatten_items volumes <<<"$rendered" | grep -q 'name: db-ca'; then
    printf 'yes\n'
  else
    printf 'no\n'
  fi
}

assert_ca_mount() {
  local label="$1" tmpl="$2" expected="$3"
  shift 3
  local actual
  actual="$(mounts_ca "$tmpl" "$@")"
  if [[ "$expected" == "$actual" ]]; then
    printf 'ok   - %s\n' "$label"
  else
    printf 'FAIL - %s\n      expected %q, got %q\n' "$label" "$expected" "$actual"
    FAILURES=$((FAILURES + 1))
  fi
}

# verify-ca/verify-full against a private CA needs the PEM readable by every
# process that opens a connection. The migration job runs as a post-install hook,
# so a CA reaching only the API would fail the install with x509 "unknown
# authority" rather than at request time.
CA_VOLUME=(
  --set 'volumes[0].name=db-ca'
  --set 'volumes[0].secret.secretName=db-ca'
  --set 'volumeMounts[0].name=db-ca'
  --set 'volumeMounts[0].mountPath=/etc/db-ca'
  --set 'volumeMounts[0].readOnly=true'
)
assert_ca_mount "a private CA volume reaches the API" "$API_TMPL" yes "${CA_VOLUME[@]}"
assert_ca_mount "a private CA volume reaches the migration job" "$MIG_TMPL" yes "${CA_VOLUME[@]}"
assert_ca_mount "no CA volume is invented for the migration job by default" "$MIG_TMPL" no

# --- global.ampImageRegistry -------------------------------------------------
# The knob exists so a private-registry install redirects every first-party image
# with one value. Two things have to hold, and neither is visible from a plain
# `helm template` with defaults.

# image_of <template-path> <container-name> [helm --set args...] -> that
# container's image. Selected by name, never by position: these pod specs put a
# postgres wait-for-db initContainer ahead of the app container, so "the first
# image:" would silently assert the wrong thing.
image_of() {
  local tmpl="$1" container="$2" rendered
  shift 2
  if ! rendered="$(helm template test-release "$CHART_DIR" --show-only "$tmpl" "$@" 2>&1)"; then
    printf 'helm template failed: %s\n' "$rendered" >&2
    return 1
  fi
  awk -v c="$container" '
    $1 == "-" && $2 == "name:" && $3 == c { found = 1; next }
    found && $1 == "image:" { gsub(/^"|"$/, "", $2); print $2; exit }
  ' <<<"$rendered"
}

assert_image() {
  local label="$1" tmpl="$2" container="$3" expected="$4"
  shift 4
  local actual
  actual="$(image_of "$tmpl" "$container" "$@")"
  if [[ "$expected" == "$actual" ]]; then
    printf 'ok   - %s\n' "$label"
  else
    printf 'FAIL - %s\n      expected: %q\n      actual:   %q\n' "$label" "$expected" "$actual"
    FAILURES=$((FAILURES + 1))
  fi
}

CONSOLE_TMPL=templates/console/deployment.yaml
APP_VERSION="$(awk '/^appVersion:/ {gsub(/"/, "", $2); print $2}' "$CHART_DIR/Chart.yaml")"

# Unset must leave the fully-qualified public repository exactly as written, so
# existing installs and quick-start (which passes no overrides) are untouched.
assert_image "default keeps the public api repository" \
  "$API_TMPL" agent-manager-service "ghcr.io/wso2/amp-api:${APP_VERSION}"
assert_image "default keeps the public console repository" \
  "$CONSOLE_TMPL" console "ghcr.io/wso2/amp-console:${APP_VERSION}"
assert_image "default keeps the public migration-job repository" \
  "$MIG_TMPL" db-migration "ghcr.io/wso2/amp-api:${APP_VERSION}"

# Set, it must replace the registry and org but keep the image name, for every
# first-party image including the migration job (which runs as an install hook,
# so missing it fails the install rather than a later request).
assert_image "override redirects the api image" \
  "$API_TMPL" agent-manager-service "registry.example.com/my-org/amp-api:${APP_VERSION}" \
  --set global.ampImageRegistry=registry.example.com/my-org
assert_image "override redirects the console image" \
  "$CONSOLE_TMPL" console "registry.example.com/my-org/amp-console:${APP_VERSION}" \
  --set global.ampImageRegistry=registry.example.com/my-org
assert_image "override redirects the migration-job image" \
  "$MIG_TMPL" db-migration "registry.example.com/my-org/amp-api:${APP_VERSION}" \
  --set global.ampImageRegistry=registry.example.com/my-org
assert_image "a trailing slash does not double up" \
  "$API_TMPL" agent-manager-service "registry.example.com/my-org/amp-api:${APP_VERSION}" \
  --set global.ampImageRegistry=registry.example.com/my-org/
# A per-image repository override still wins, so the escape hatch keeps working.
assert_image "an explicit repository is still redirected by name only" \
  "$API_TMPL" agent-manager-service "registry.example.com/my-org/custom-api:${APP_VERSION}" \
  --set global.ampImageRegistry=registry.example.com/my-org \
  --set agentManagerService.image.repository=somewhere.else/team/custom-api

# The name is NOT global.imageRegistry on purpose: that is a Bitnami convention,
# and Helm passes global values into subcharts, so that name would rewrite the
# postgresql images too and trip its unrecognized-container guard. Third-party
# images must stay on their own registries.
if rendered="$(helm template test-release "$CHART_DIR" \
     --set global.ampImageRegistry=registry.example.com/my-org 2>&1)"; then
  if grep -E '^\s+image: ' <<<"$rendered" | grep -q 'registry.example.com/my-org/bitnami'; then
    printf 'FAIL - the override leaked into the postgresql subchart\n'
    FAILURES=$((FAILURES + 1))
  else
    printf 'ok   - the override does not leak into third-party subchart images\n'
  fi
else
  printf 'FAIL - chart does not render with ampImageRegistry set: %s\n' "$rendered"
  FAILURES=$((FAILURES + 1))
fi

# Growth analytics (Moesif) is off unless enabled, and the Application ID is a
# credential: it must reach the pod only from a Secret, never the ConfigMap,
# and a misnamed Secret must not stop the API from starting.
GA=agentManagerService.config.growthAnalytics
SECRET_TMPL=templates/agent-manager-service/secret.yaml
CM_TMPL=templates/agent-manager-service/configmap.yaml

assert_cm "analytics is off by default" MOESIF_ENABLED "false"
assert_cm "console analytics is off by default" CONSOLE_ANALYTICS_ENABLED "false"
assert_cm "deployment model defaults to on-prem" AMP_DEPLOYMENT_MODEL "on-prem"
assert_cm "enabled reaches the ConfigMap" MOESIF_ENABLED "true" --set $GA.enabled=true

# assert_render <label> <template> <want: present|absent> <pattern> [helm --set args...]
assert_render() {
  local label="$1" tmpl="$2" want="$3" pattern="$4" rendered
  shift 4
  if ! rendered="$(helm template test-release "$CHART_DIR" --show-only "$tmpl" "$@" 2>&1)"; then
    printf 'FAIL - %s: helm template failed: %s\n' "$label" "$rendered"
    FAILURES=$((FAILURES + 1))
    return
  fi
  local found=absent
  grep -qE -- "$pattern" <<<"$rendered" && found=present
  if [[ "$found" == "$want" ]]; then
    printf 'ok   - %s\n' "$label"
  else
    printf 'FAIL - %s\n      expected %s to be %s\n' "$label" "$pattern" "$want"
    FAILURES=$((FAILURES + 1))
  fi
}

assert_render "no Application ID env by default" "$API_TMPL" absent 'name: MOESIF_APPLICATION_ID'
assert_render "no Application ID env while analytics is disabled" "$API_TMPL" absent \
  'name: MOESIF_APPLICATION_ID' --set $GA.existingSecret=moesif-ext
assert_render "an inline Application ID is stored in the chart Secret" "$SECRET_TMPL" present \
  'moesif-application-id: "app-id-123"' --set $GA.applicationId=app-id-123
assert_render "an inline Application ID never reaches the ConfigMap" "$CM_TMPL" absent \
  'app-id-123' --set $GA.enabled=true --set $GA.applicationId=app-id-123
assert_render "existingSecret suppresses the chart Secret key" "$SECRET_TMPL" absent \
  'moesif-application-id:' --set $GA.applicationId=app-id-123 --set $GA.existingSecret=moesif-ext
assert_render "the Application ID Secret reference is optional" "$API_TMPL" present \
  'optional: true' --set $GA.enabled=true --set $GA.existingSecret=moesif-ext
assert_secret_ref "existingSecret names the Application ID Secret" "$API_TMPL" \
  MOESIF_APPLICATION_ID name moesif-ext --set $GA.enabled=true --set $GA.existingSecret=moesif-ext
assert_secret_ref "existingSecretKey selects the key" "$API_TMPL" \
  MOESIF_APPLICATION_ID key custom-key --set $GA.enabled=true --set $GA.existingSecret=moesif-ext \
  --set $GA.existingSecretKey=custom-key
assert_secret_ref "an inline Application ID is read from the chart Secret" "$API_TMPL" \
  MOESIF_APPLICATION_ID key moesif-application-id --set $GA.enabled=true --set $GA.applicationId=app-id-123

# The API waits for the migration hook in an init container, so a fresh install
# does not crash on tables the hook has not created yet. It must follow both
# switches independently, and render no empty initContainers key with neither.
init_containers() {
  local rendered
  if ! rendered="$(helm template test-release "$CHART_DIR" --show-only "$API_TMPL" "$@" 2>&1)"; then
    printf 'helm template failed: %s\n' "$rendered" >&2
    return 1
  fi
  awk '/^      initContainers:/ { found = 1; f = 1; next }
       /^      containers:/ { f = 0 }
       f && /^        - name:/ { printf "%s%s", sep, $3; sep = " " }
       END { if (!found) printf "<no key>" }' <<<"$rendered"
}

assert_init() {
  local label="$1" expected="$2" actual
  shift 2
  actual="$(init_containers "$@")"
  if [[ "$expected" == "$actual" ]]; then
    printf 'ok   - %s\n' "$label"
  else
    printf 'FAIL - %s\n      expected: %q\n      actual:   %q\n' "$label" "$expected" "$actual"
    FAILURES=$((FAILURES + 1))
  fi
}

assert_init "the API waits for the database, then the migrations" "wait-for-db wait-for-migrations"
assert_init "an external database still waits for the migrations" "wait-for-migrations" "${EXTERNAL[@]}"
assert_init "no migration hook means no migration wait" "wait-for-db" --set dbMigration.enabled=false
assert_init "with neither, no initContainers key is rendered" "<no key>" \
  "${EXTERNAL[@]}" --set dbMigration.enabled=false
assert_env "the migration wait reads the same database as the API" "$API_TMPL" DB_HOST "db.example.com" \
  "${EXTERNAL[@]}"

# The console's generated environment and identity provider commands switch to
# the private registry only when the console knows it. ghcr.io/wso2 is the public
# registry, so naming it must keep them on their public defaults.
CONSOLE_CM=templates/console/configmap.yaml
CM_TEMPLATE=$CONSOLE_CM assert_cm "a public install has no console registry" AMP_REGISTRY ""
CM_TEMPLATE=$CONSOLE_CM assert_cm "the public registry counts as public" AMP_REGISTRY "" \
  --set global.ampImageRegistry=ghcr.io/wso2
CM_TEMPLATE=$CONSOLE_CM assert_cm "the console registry follows global.ampImageRegistry" AMP_REGISTRY \
  "registry.example.com/proj/sts" --set global.ampImageRegistry=registry.example.com/proj/sts
CM_TEMPLATE=$CONSOLE_CM assert_cm "the chart registry is derived beside the images" AMP_CHART_REGISTRY \
  "registry.example.com/proj/sts/helm-charts" --set global.ampImageRegistry=registry.example.com/proj/sts
CM_TEMPLATE=$CONSOLE_CM assert_cm "console.config.registry wins over global.ampImageRegistry" AMP_REGISTRY \
  "registry.example.com/other" --set global.ampImageRegistry=registry.example.com/proj \
  --set console.config.registry=registry.example.com/other
CM_TEMPLATE=$CONSOLE_CM assert_cm "the console gets the installed chart version" CHART_VERSION \
  "$(awk '/^version:/ {print $2; exit}' "$CHART_DIR/Chart.yaml")"

# Events require explicit opt-in; quick start uses embedded mode with one replica.
assert_cm "events are disabled by default" EVENTS_MODE "off"
assert_cm "a NATS URL alone does not enable events" EVENTS_MODE "off" \
  --set agentManagerService.config.events.natsUrl=nats://existing:4222
assert_cm "NATS events can be enabled explicitly" EVENTS_MODE "nats" \
  --set agentManagerService.config.events.mode=nats
assert_cm "quick-start embedded events remain enabled" EVENTS_MODE "embedded" \
  --set agentManagerService.config.events.mode=embedded \
  --set agentManagerService.autoscaling.enabled=false
assert_cm "event delivery uses eight workers by default" EVENTS_DELIVERY_WORKERS "8"
assert_cm "event delivery workers are configurable" EVENTS_DELIVERY_WORKERS "20" \
  --set agentManagerService.config.events.deliveryWorkers=20
for workers in 0 65; do
  if rendered="$(helm template test-release "$CHART_DIR" \
    --set agentManagerService.config.events.deliveryWorkers=$workers 2>&1)" ||
    ! grep -q 'deliveryWorkers' <<<"$rendered"; then
    printf 'FAIL - deliveryWorkers=%s is not refused by the schema\n' "$workers"
    FAILURES=$((FAILURES + 1))
  else
    printf 'ok   - deliveryWorkers=%s is refused\n' "$workers"
  fi
done

# Default installs must not deploy the optional messaging infrastructure.
if rendered="$(helm template test-release "$CHART_DIR" 2>&1)"; then
  if grep -q 'name: amp-nats' <<<"$rendered"; then
    printf 'FAIL - default install renders bundled NATS resources\n'
    FAILURES=$((FAILURES + 1))
  else
    printf 'ok   - default install omits bundled NATS resources\n'
  fi
else
  printf 'FAIL - default chart render: %s\n' "$rendered"
  FAILURES=$((FAILURES + 1))
fi

# NATS connections use TLS: the bundled server gets a generated certificate or
# a supplied one, and the service trusts the authority that issued it.
assert_nats() { # description, "has" or "lacks", pattern, helm args...
  local description="$1" want="$2" pattern="$3" rendered got=lacks
  shift 3
  if ! rendered="$(helm template test-release "$CHART_DIR" \
    --set agentManagerService.config.events.mode=nats "$@" 2>&1)"; then
    printf 'FAIL - %s: %s\n' "$description" "$rendered"
    FAILURES=$((FAILURES + 1))
    return
  fi
  if grep -qE -- "$pattern" <<<"$rendered"; then got=has; fi
  if [[ "$got" == "$want" ]]; then
    printf 'ok   - %s\n' "$description"
  else
    printf 'FAIL - %s: the render %s %s\n' "$description" "$got" "$pattern"
    FAILURES=$((FAILURES + 1))
  fi
}
EXTERNAL_NATS=(--set agentManagerService.config.events.natsUrl=nats://existing:4222)
assert_nats "the bundled NATS serves TLS" has '"--tls", "--tlscert=/etc/nats/tls/tls.crt"'
assert_nats "the bundled NATS gets a generated certificate" has '^  name: amp-nats-tls$'
assert_nats "the service trusts the bundled NATS's authority" has 'EVENTS_NATS_CA_FILE: "/etc/amp-nats/ca.crt"'
assert_nats "a supplied certificate is used" has 'secretName: my-nats-tls$' --set nats.tls.existingSecret=my-nats-tls
assert_nats "a supplied certificate replaces the generated one" lacks 'amp-nats-tls' --set nats.tls.existingSecret=my-nats-tls
assert_nats "an existing NATS is checked against the system's authorities" has 'EVENTS_NATS_CA_FILE: ""' "${EXTERNAL_NATS[@]}"
assert_nats "an existing NATS can have its own authority" has 'secretName: infra-ca$' "${EXTERNAL_NATS[@]}" \
  --set agentManagerService.config.events.natsCA.existingSecret=infra-ca

# --- shadow runner image -----------------------------------------------------
# The scan command names the runner's own version on the public registry: a
# version agent_discovery_scanner_image_release.yaml publishes from release-config.json.
# release-config.json names the next version first, and the chart keeps the
# published one until that version's digest is known, so the chart pin may be
# older than release-config.json but never newer.
RUNNER_CONFIG="$CHART_DIR/../../../.github/release-config.json"
RUNNER_VERSION="$(jq -r '.["agent-discovery-scanner"].version // empty' "$RUNNER_CONFIG")"
if [[ -n "$RUNNER_VERSION" ]]; then
  printf 'ok   - release-config.json names the runner version (%s)\n' "$RUNNER_VERSION"
else
  printf 'FAIL - no "agent-discovery-scanner".version in %s\n' "$RUNNER_CONFIG"
  FAILURES=$((FAILURES + 1))
fi
# In the images list it would be built per release and moved to a private
# registry with the other images.
if jq -e '.images[] | select(.name == "amp-agent-discovery-scanner")' "$RUNNER_CONFIG" >/dev/null; then
  printf 'FAIL - amp-agent-discovery-scanner is in the release-config.json images list\n'
  FAILURES=$((FAILURES + 1))
else
  printf 'ok   - the scanner is published on its own, not with the release images\n'
fi
# The command pins the image published for that version by its digest, so a
# tag pushed again later is never run.
RUNNER_DIGEST="$(awk '/^ *repository: ghcr.io\/wso2\/amp-agent-discovery-scanner$/ {
  getline; getline; gsub(/[" ]|digest:/, ""); print; exit }' "$CHART_DIR/values.yaml")"
RUNNER_TAG="$(awk '/^ *repository: ghcr.io\/wso2\/amp-agent-discovery-scanner$/ {
  getline; gsub(/[" ]|tag:/, ""); print; exit }' "$CHART_DIR/values.yaml")"
# X.Y.Z of the pin and of release-config.json: an older pin is fine, and so is
# the same version, or a pre-release of the version release-config.json names.
RUNNER_TAG_CORE="${RUNNER_TAG%%-*}"
RUNNER_VERSION_CORE="${RUNNER_VERSION%%-*}"
if [[ ! "$RUNNER_TAG" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]]; then
  printf 'FAIL - values.yaml runner tag %q is not X.Y.Z or X.Y.Z-<pre>\n' "$RUNNER_TAG"
  FAILURES=$((FAILURES + 1))
elif [[ "$RUNNER_TAG" == "$RUNNER_VERSION" ]] \
  || [[ "$RUNNER_TAG_CORE" == "$RUNNER_VERSION_CORE" && "$RUNNER_VERSION" != *-* ]] \
  || [[ "$RUNNER_TAG_CORE" != "$RUNNER_VERSION_CORE" \
    && "$(printf '%s\n%s\n' "$RUNNER_TAG_CORE" "$RUNNER_VERSION_CORE" | sort -V | head -n1)" == "$RUNNER_TAG_CORE" ]]; then
  printf 'ok   - values.yaml pins runner %s, not newer than release-config.json (%s)\n' "$RUNNER_TAG" "$RUNNER_VERSION"
else
  printf 'FAIL - values.yaml pins runner %q, newer than release-config.json %q\n' "$RUNNER_TAG" "$RUNNER_VERSION"
  FAILURES=$((FAILURES + 1))
fi
if [[ "$RUNNER_DIGEST" =~ ^sha256:[a-f0-9]{64}$ ]]; then
  printf 'ok   - values.yaml pins the scanner digest\n'
else
  printf 'FAIL - could not read the scanner digest from values.yaml\n'
  FAILURES=$((FAILURES + 1))
fi
SCHEMA_RUNNER_DIGEST="$(jq -r '.properties.agentManagerService.properties.config.properties.shadowRunner.properties.image.properties.digest.default' "$CHART_DIR/values.schema.json")"
if [[ "$SCHEMA_RUNNER_DIGEST" == "$RUNNER_DIGEST" ]]; then
  printf 'ok   - the schema default runner digest matches values.yaml\n'
else
  printf 'FAIL - the schema default runner digest is %q, values.yaml says %q\n' \
    "$SCHEMA_RUNNER_DIGEST" "$RUNNER_DIGEST"
  FAILURES=$((FAILURES + 1))
fi
assert_cm "the scan command uses the runner version values.yaml pins, by digest" \
  AMP_SHADOW_RUNNER_IMAGE "ghcr.io/wso2/amp-agent-discovery-scanner:${RUNNER_TAG}@${RUNNER_DIGEST}"
SCHEMA_RUNNER_TAG="$(jq -r '.properties.agentManagerService.properties.config.properties.shadowRunner.properties.image.properties.tag.default' "$CHART_DIR/values.schema.json")"
if [[ "$SCHEMA_RUNNER_TAG" == "$RUNNER_TAG" ]]; then
  printf 'ok   - the schema default runner tag matches values.yaml\n'
else
  printf 'FAIL - the schema default runner tag is %q, values.yaml says %q\n' \
    "$SCHEMA_RUNNER_TAG" "$RUNNER_TAG"
  FAILURES=$((FAILURES + 1))
fi
# The customer's machine pulls it with no sign-in, so a private registry for the
# chart's other images must not move it.
assert_cm "the runner image stays public with global.ampImageRegistry" AMP_SHADOW_RUNNER_IMAGE \
  "ghcr.io/wso2/amp-agent-discovery-scanner:${RUNNER_TAG}@${RUNNER_DIGEST}" \
  --set global.ampImageRegistry=registry.example.com/my-org
assert_cm "the runner image can be mirrored" AMP_SHADOW_RUNNER_IMAGE \
  "registry.example.com/my-org/amp-agent-discovery-scanner:${RUNNER_TAG}@${RUNNER_DIGEST}" \
  --set agentManagerService.config.shadowRunner.image.repository=registry.example.com/my-org/amp-agent-discovery-scanner
assert_cm "the runner image tag and digest can be set" AMP_SHADOW_RUNNER_IMAGE \
  "ghcr.io/wso2/amp-agent-discovery-scanner:0.2.0@sha256:$(printf 'a%.0s' {1..64})" \
  --set agentManagerService.config.shadowRunner.image.tag=0.2.0 \
  --set agentManagerService.config.shadowRunner.image.digest=sha256:$(printf 'a%.0s' {1..64})
# The digest is required, so a tag pushed again later can never change the
# image the scan command runs. An empty digest fails the schema, and a removed
# one fails the template.
for digest_arg in --set-string=agentManagerService.config.shadowRunner.image.digest= \
  --set=agentManagerService.config.shadowRunner.image.digest=null; do
  if rendered="$(helm template test-release "$CHART_DIR" --show-only "$CM_TMPL" \
    --set agentManagerService.config.shadowRunner.image.tag=0.2.0 "$digest_arg" 2>&1)"; then
    printf 'FAIL - the chart renders without a runner digest (%s)\n' "$digest_arg"
    FAILURES=$((FAILURES + 1))
  elif grep -q 'shadowRunner.*digest' <<<"$rendered"; then
    printf 'ok   - the chart refuses to render without a runner digest (%s)\n' "$digest_arg"
  else
    printf 'FAIL - the chart fails without a runner digest (%s), but not on the digest: %s\n' \
      "$digest_arg" "$rendered"
    FAILURES=$((FAILURES + 1))
  fi
done

# Source code scans work on a fresh install, and an install can turn them off.
assert_cm "source code scans are on by default" AMP_SHADOW_RUNNER_ENABLED "true"
assert_cm "source code scans can be turned off" AMP_SHADOW_RUNNER_ENABLED "false" \
  --set agentManagerService.config.shadowRunner.enabled=false

# --- shadow scan client -------------------------------------------------------
# The scan token comes from a client of its own, never oidc.clientId, and its
# secret is optional so an upgraded install without the key still starts.
assert_cm "the scan token comes from the scan client" AMP_SHADOW_RUNNER_CLIENT_ID \
  "amp-shadow-scan-client"
assert_cm "the scan client can be set" AMP_SHADOW_RUNNER_CLIENT_ID "my-scan-client" \
  --set agentManagerService.config.shadowRunner.clientId=my-scan-client
assert_secret_ref "the scan client secret comes from amp-platform-oauth" "$API_TMPL" \
  AMP_SHADOW_RUNNER_CLIENT_SECRET name "amp-platform-oauth"
assert_secret_ref "the scan client secret uses its own key" "$API_TMPL" \
  AMP_SHADOW_RUNNER_CLIENT_SECRET key "AMP_SHADOW_SCAN_CLIENT_SECRET"
assert_secret_ref "the scan client secret is optional" "$API_TMPL" \
  AMP_SHADOW_RUNNER_CLIENT_SECRET optional "true"
if [[ "$(cm_value KEY_MANAGER_AUDIENCE)" == *",amp-shadow-scan-client,"* ]]; then
  printf 'ok   - the default audience admits the scan client\n'
else
  printf 'FAIL - the default audience does not admit the scan client\n'
  FAILURES=$((FAILURES + 1))
fi

# --- shadow scan token endpoint ----------------------------------------------
# On-prem runs one organization on Thunder 1.x, which has no /ou/ token route,
# so the scan token comes from IDP_TOKEN_URL itself unless the value is set.
assert_cm "the scan token comes from the plain token endpoint by default" \
  AMP_SHADOW_RUNNER_ORG_TOKEN_ENDPOINT_ENABLED "false"
assert_cm "the scan token can come from the organization token endpoint" \
  AMP_SHADOW_RUNNER_ORG_TOKEN_ENDPOINT_ENABLED "true" \
  --set agentManagerService.config.shadowRunner.orgTokenEndpointEnabled=true

# --- Shadow Agent Discovery and Agent Registry switch -------------------------
# Off unless the install turns them on, in the API and in the Thunder sync.
assert_cm "Shadow Agent Discovery and the Agent Registry are off by default" \
  SHADOW_AGENTS_ENABLED "false"
assert_cm "an install can turn Shadow Agent Discovery and the Agent Registry on" \
  SHADOW_AGENTS_ENABLED "true" \
  --set agentManagerService.config.shadowAgents.enabled=true
assert_env "the Thunder sync skips Shadow Agent Discovery by default" \
  templates/jobs/thunder-sync-job.yaml SHADOW_AGENTS_ENABLED "false"
assert_env "the Thunder sync adds Shadow Agent Discovery when it is on" \
  templates/jobs/thunder-sync-job.yaml SHADOW_AGENTS_ENABLED "true" \
  --set agentManagerService.config.shadowAgents.enabled=true

# --- shadow platform endpoints ------------------------------------------------
# Connections reach only public addresses unless the install opts in.
assert_cm "platform connections reach only public addresses by default" \
  SHADOW_AGENTS_ALLOW_PRIVATE_ENDPOINTS "false"
assert_cm "an install can let platform connections reach private addresses" \
  SHADOW_AGENTS_ALLOW_PRIVATE_ENDPOINTS "true" \
  --set agentManagerService.config.shadowAgents.allowPrivateEndpoints=true

# --- shadow uploads at once ----------------------------------------------------
# Publishes, results uploads and inventory uploads each pod saves at once.
assert_cm "two shadow uploads are saved at once by default" \
  SHADOW_AGENTS_MAX_CONCURRENT_UPLOADS "2"
assert_cm "an install can change how many shadow uploads are saved at once" \
  SHADOW_AGENTS_MAX_CONCURRENT_UPLOADS "4" \
  --set agentManagerService.config.shadowAgents.maxConcurrentUploads=4

# --- shadow uploads an hour ---------------------------------------------------
# Inventory uploads, and scan results uploads and publishes, an organization
# can make in an hour.
assert_cm "an organization can upload 10 inventory files an hour by default" \
  SHADOW_AGENTS_INVENTORY_UPLOADS_PER_HOUR "10"
assert_cm "an install can change the inventory uploads an hour" \
  SHADOW_AGENTS_INVENTORY_UPLOADS_PER_HOUR "20" \
  --set agentManagerService.config.shadowAgents.inventoryUploadsPerHour=20
assert_cm "an organization can upload 30 scan results an hour by default" \
  SHADOW_AGENTS_RESULT_UPLOADS_PER_HOUR "30"
assert_cm "an install can change the scan results uploads an hour" \
  SHADOW_AGENTS_RESULT_UPLOADS_PER_HOUR "60" \
  --set agentManagerService.config.shadowAgents.resultUploadsPerHour=60
assert_cm "an organization can start 10 platform scans an hour by default" \
  SHADOW_AGENTS_SCANS_PER_HOUR "10"
assert_cm "an install can change the platform scans an hour" \
  SHADOW_AGENTS_SCANS_PER_HOUR "20" \
  --set agentManagerService.config.shadowAgents.scansPerHour=20
assert_cm "50 finished scans of each source are kept by default" \
  SHADOW_AGENTS_SCANS_KEPT_PER_SOURCE "50"
assert_cm "an install can change how many finished scans of each source are kept" \
  SHADOW_AGENTS_SCANS_KEPT_PER_SOURCE "200" \
  --set agentManagerService.config.shadowAgents.scansKeptPerSource=200
# A values file gives numbers as floats: a large one must still render as an
# integer, which the service parses, not as 1e+06.
SHADOW_LIMITS_VALUES="$(mktemp)"
cat >"$SHADOW_LIMITS_VALUES" <<'EOF'
agentManagerService:
  config:
    shadowAgents:
      inventoryUploadsPerHour: 1000000
      resultUploadsPerHour: 2000000
      scansPerHour: 3000000
      scansKeptPerSource: 4000000
EOF
assert_cm "a large inventory uploads an hour from a values file renders as an integer" \
  SHADOW_AGENTS_INVENTORY_UPLOADS_PER_HOUR "1000000" -f "$SHADOW_LIMITS_VALUES"
assert_cm "a large scan results uploads an hour from a values file renders as an integer" \
  SHADOW_AGENTS_RESULT_UPLOADS_PER_HOUR "2000000" -f "$SHADOW_LIMITS_VALUES"
assert_cm "a large scans an hour from a values file renders as an integer" \
  SHADOW_AGENTS_SCANS_PER_HOUR "3000000" -f "$SHADOW_LIMITS_VALUES"
assert_cm "a large count of kept scans from a values file renders as an integer" \
  SHADOW_AGENTS_SCANS_KEPT_PER_SOURCE "4000000" -f "$SHADOW_LIMITS_VALUES"
rm -f "$SHADOW_LIMITS_VALUES"

# --- shadow stored agents ------------------------------------------------------
assert_cm "an organization can store 50000 discovered agents by default" \
  SHADOW_AGENTS_MAX_STORED_AGENTS "50000"
assert_cm "an install can change how many discovered agents an organization stores" \
  SHADOW_AGENTS_MAX_STORED_AGENTS "100000" \
  --set agentManagerService.config.shadowAgents.maxStoredAgents=100000
SHADOW_STORED_VALUES="$(mktemp)"
cat >"$SHADOW_STORED_VALUES" <<'EOF'
agentManagerService:
  config:
    shadowAgents:
      maxStoredAgents: 5000000
EOF
assert_cm "a large stored agents cap from a values file renders as an integer" \
  SHADOW_AGENTS_MAX_STORED_AGENTS "5000000" -f "$SHADOW_STORED_VALUES"
rm -f "$SHADOW_STORED_VALUES"

# --- shadow scan slots -----------------------------------------------------------
assert_cm "each pod scans 4 connections at once by default" AGENT_DISCOVERY_AI_PLATFORM_SCAN_SLOTS "4"
assert_cm "an organization has 2 sources scanned at once by default" AGENT_DISCOVERY_AI_PLATFORM_SCAN_SOURCES_PER_ORG "2"
assert_cm "an organization has 1 while another waits by default" AGENT_DISCOVERY_AI_PLATFORM_SCAN_SOURCES_PER_ORG_BUSY "1"
assert_cm "an install can change the scan slots" AGENT_DISCOVERY_AI_PLATFORM_SCAN_SLOTS "8" \
  --set agentManagerService.config.shadowAgents.agentDiscoveryAiPlatformScanSlots=8
SHADOW_SLOTS_VALUES="$(mktemp)"
cat >"$SHADOW_SLOTS_VALUES" <<'EOF'
agentManagerService:
  config:
    shadowAgents:
      agentDiscoveryAiPlatformScanSlots: 2000000
      agentDiscoveryAiPlatformScanSourcesPerOrg: 3000000
      agentDiscoveryAiPlatformScanSourcesPerOrgBusy: 1000000
EOF
assert_cm "large scan slots from a values file render as an integer" \
  AGENT_DISCOVERY_AI_PLATFORM_SCAN_SLOTS "2000000" -f "$SHADOW_SLOTS_VALUES"
assert_cm "a large organization limit from a values file renders as an integer" \
  AGENT_DISCOVERY_AI_PLATFORM_SCAN_SOURCES_PER_ORG "3000000" -f "$SHADOW_SLOTS_VALUES"
assert_cm "a large busy organization limit from a values file renders as an integer" \
  AGENT_DISCOVERY_AI_PLATFORM_SCAN_SOURCES_PER_ORG_BUSY "1000000" -f "$SHADOW_SLOTS_VALUES"
rm -f "$SHADOW_SLOTS_VALUES"

# --- shadow scan time limits -----------------------------------------------------
assert_cm "a platform call attempt takes 30s at most by default" AGENT_DISCOVERY_AI_PLATFORM_API_CALL_TIMEOUT "30s"
assert_cm "an AI platform source takes 10m at most by default" AGENT_DISCOVERY_AI_PLATFORM_SOURCE_TIME_LIMIT "10m"
assert_cm "a Google source takes 15m at most by default" AGENT_DISCOVERY_AI_PLATFORM_GOOGLE_SOURCE_TIME_LIMIT "15m"
assert_cm "a Bedrock source takes 20m at most by default" AGENT_DISCOVERY_AI_PLATFORM_BEDROCK_SOURCE_TIME_LIMIT "20m"
assert_cm "a scan takes 60m at most by default" AGENT_DISCOVERY_AI_PLATFORM_SCAN_TIME_LIMIT "60m"
assert_cm "an install can change the scan time limit" AGENT_DISCOVERY_AI_PLATFORM_SCAN_TIME_LIMIT "1h30m" \
  --set agentManagerService.config.shadowAgents.agentDiscoveryAiPlatformScanTimeLimit=1h30m
if helm template test-release "$CHART_DIR" --show-only templates/agent-manager-service/configmap.yaml \
  --set-string agentManagerService.config.shadowAgents.agentDiscoveryAiPlatformScanTimeLimit=60 >/dev/null 2>&1; then
  printf 'FAIL - a scan time limit without a unit is refused by the schema\n'
  FAILURES=$((FAILURES + 1))
else
  printf 'ok   - a scan time limit without a unit is refused by the schema\n'
fi

# --- Go memory limit -----------------------------------------------------------
# The API gets its container's memory limit, in bytes, to set the Go memory
# limit from; without a limit the downward API would give the node's memory,
# so nothing is set.
assert_resource_ref() {
  local label="$1" field="$2" expected="$3"
  shift 3
  local actual
  actual="$(secret_ref "$API_TMPL" AMP_MEMORY_LIMIT_BYTES "$field" "$@")"
  if [[ "$expected" == "$actual" ]]; then
    printf 'ok   - %s\n' "$label"
  else
    printf 'FAIL - %s\n      expected resourceFieldRef.%s: %q\n      actual   resourceFieldRef.%s: %q\n' \
      "$label" "$field" "$expected" "$field" "$actual"
    FAILURES=$((FAILURES + 1))
  fi
}
assert_resource_ref "the API gets its container's memory limit" resource "limits.memory"
assert_resource_ref "the memory limit is in bytes" divisor "1"
assert_resource_ref "the memory limit is the API container's" containerName "agent-manager-service"
assert_resource_ref "no memory limit, no variable" resource "" \
  --set agentManagerService.resources.limits.memory=null

# --- Thunder sync Job ----------------------------------------------------------
# The Thunder bootstrap runs only on a fresh install, so a hook Job adds what an
# upgraded install lacks. It signs in as the system client with the API's own
# Thunder settings, and creates the scan client only when its secret exists.
SYNC_TMPL=templates/jobs/thunder-sync-job.yaml

# assert_rendered <label> <yes|no> <fixed text> [helm --set args...] -> whether the
# whole chart renders that exact line.
assert_rendered() {
  local label="$1" expected="$2" text="$3" rendered actual=no
  shift 3
  if ! rendered="$(helm template test-release "$CHART_DIR" "$@" 2>&1)"; then
    printf 'FAIL - %s\n      helm template failed: %s\n' "$label" "$rendered"
    FAILURES=$((FAILURES + 1))
    return
  fi
  if grep -qxF -- "$text" <<<"$rendered"; then
    actual=yes
  fi
  if [[ "$expected" == "$actual" ]]; then
    printf 'ok   - %s\n' "$label"
  else
    printf 'FAIL - %s\n      expected %q rendered: %s, actual: %s\n' "$label" "$text" "$expected" "$actual"
    FAILURES=$((FAILURES + 1))
  fi
}

assert_rendered "the Thunder sync Job renders by default" yes "  name: amp-thunder-sync"
assert_rendered "the Thunder sync Job runs after install and upgrade" yes \
  '    "helm.sh/hook": post-install,post-upgrade'
assert_rendered "a new Thunder sync Job replaces the last one" yes \
  '    "helm.sh/hook-delete-policy": before-hook-creation,hook-succeeded'
assert_rendered "the Thunder sync Job runs the sync mode" yes "            - -thunder-sync"
assert_rendered "the Thunder sync Job retries a few times" yes "  backoffLimit: 3"
assert_rendered "the Thunder sync Job's deadline covers every retry" yes "  activeDeadlineSeconds: 285"
assert_rendered "the Thunder sync Job's deadline follows its retries" yes "  activeDeadlineSeconds: 125" \
  --set thunderSync.backoffLimit=1
assert_rendered "a refusal from Thunder fails the sync Job at once" yes "          values: [3]"
assert_rendered "the Thunder sync Job can be turned off" no "  name: amp-thunder-sync" \
  --set thunderSync.enabled=false
assert_rendered "the Thunder sync Job needs a Thunder admin API" no "  name: amp-thunder-sync" \
  --set agentManagerService.config.thunder.baseURL=
assert_env "the sync reaches Thunder at the API's base URL" "$SYNC_TMPL" THUNDER_BASE_URL \
  "http://thunder.amp.localhost:8080"
assert_env "the sync dials Thunder where the API does" "$SYNC_TMPL" THUNDER_RESOLVE_TO_HOST \
  "amp-thunder-extension-service.amp-thunder.svc.cluster.local:8090"
assert_env "the sync uses the API's System resource setting" "$SYNC_TMPL" \
  AMP_USE_THUNDER_DEFAULT_RESOURCE_SERVER "true" \
  --set agentManagerService.config.thunder.useDefaultResourceServer=true
assert_env "the sync signs in as the system client" "$SYNC_TMPL" THUNDER_CLIENT_ID "amp-system-client"
assert_secret_ref "the system client secret comes from amp-platform-oauth" "$SYNC_TMPL" \
  THUNDER_CLIENT_SECRET key "AMP_SYSTEM_CLIENT_SECRET"
assert_secret_ref "the system client secret honours an existing Secret" "$SYNC_TMPL" \
  THUNDER_CLIENT_SECRET name "my-thunder" \
  --set agentManagerService.config.thunder.existingSecret=my-thunder
assert_env "the sync creates the API's scan client" "$SYNC_TMPL" AMP_SHADOW_RUNNER_CLIENT_ID \
  "my-scan-client" --set agentManagerService.config.shadowRunner.clientId=my-scan-client
assert_secret_ref "the scan client secret reaches the sync" "$SYNC_TMPL" \
  AMP_SHADOW_RUNNER_CLIENT_SECRET key "AMP_SHADOW_SCAN_CLIENT_SECRET"
assert_secret_ref "the sync runs without the scan client secret" "$SYNC_TMPL" \
  AMP_SHADOW_RUNNER_CLIENT_SECRET optional "true"

if ((FAILURES > 0)); then
  printf '\n%d assertion(s) failed\n' "$FAILURES"
  exit 1
fi
printf '\nAll render assertions passed\n'
