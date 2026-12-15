#!/bin/sh
# render.sh — writes the AI Gateway's files into the gateway-config volume
# (OUT_DIR) for gateway-controller and gateway-runtime: its admin password,
# encryption key and listener certificate, generated on the first run and kept
# afterwards, and config.toml, rendered from config.toml.tmpl on every run
# with the registration token and the GATEWAY_* settings below.
# gateway-runtime.toml is the same file with the policy engine's tracing on,
# which gateway-runtime reads when observability runs. Runs as root in the
# gateway-controller image (the gateway-config service of docker-compose.yml
# and of gateway-standalone/) and gives every file to the gateway's user,
# readable by no one else.
#
# Settings: GATEWAY_CONTROLPLANE_URL (Agent Manager's internal server,
# https://<host>:<port>), GATEWAY_AMP_JWKS_URL, GATEWAY_HOST (required);
# GATEWAY_TOKEN (the registration token; default: the registration-token file
# amp init writes into OUT_DIR); GATEWAY_CONTROLPLANE_INSECURE (true skips
# verifying Agent Manager's certificates, never ThunderID's; false by default);
# GATEWAY_LISTENER_PORT (19080); GATEWAY_THUNDER_ISSUER and
# GATEWAY_THUNDER_JWKS_URL (optional, together: they seed the
# ThunderKeyManager key manager); trusted-issuers.conf beside this script (more
# trusted issuers, one "name issuer jwks-uri" per line; empty by default);
# GATEWAY_ADMIN_PASSWORD (generated and kept
# when unset); GATEWAY_FILE_OWNER (uid:gid, 10001:10001).
set -eu
umask 077

SRC_DIR=$(dirname "$0")
OUT_DIR=${OUT_DIR:-/amp/gw}
OWNER=${GATEWAY_FILE_OWNER:-10001:10001}
GATEWAY_LISTENER_PORT=${GATEWAY_LISTENER_PORT:-19080}
GATEWAY_THUNDER_ISSUER=${GATEWAY_THUNDER_ISSUER:-}
GATEWAY_THUNDER_ISSUER=${GATEWAY_THUNDER_ISSUER%/}
GATEWAY_THUNDER_JWKS_URL=${GATEWAY_THUNDER_JWKS_URL:-}

fail() { echo "gateway-config: $*" >&2; exit 1; }

for name in GATEWAY_CONTROLPLANE_URL GATEWAY_AMP_JWKS_URL GATEWAY_HOST; do
  eval "value=\${$name:-}"
  [ -n "$value" ] || fail "$name is required"
done
# https://<host>:<port>, as the controller dials it: host:port.
case "$GATEWAY_CONTROLPLANE_URL" in
  https://*:*) GATEWAY_CONTROLPLANE_HOST=${GATEWAY_CONTROLPLANE_URL#https://}; GATEWAY_CONTROLPLANE_HOST=${GATEWAY_CONTROLPLANE_HOST%/} ;;
  *) GATEWAY_CONTROLPLANE_HOST= ;;
esac
case "$GATEWAY_CONTROLPLANE_HOST" in
  '' | */* | *[!A-Za-z0-9.:_-]* | *: | :* | *:*:* | *:*[!0-9]*) fail "GATEWAY_CONTROLPLANE_URL: \"$GATEWAY_CONTROLPLANE_URL\" is not https://<host>:<port>" ;;
esac
case "${GATEWAY_CONTROLPLANE_INSECURE:-false}" in
  true | false) GATEWAY_CONTROLPLANE_INSECURE=${GATEWAY_CONTROLPLANE_INSECURE:-false} ;;
  *) fail "GATEWAY_CONTROLPLANE_INSECURE: \"$GATEWAY_CONTROLPLANE_INSECURE\" is not true or false" ;;
esac
# A port in canonical decimal, as TOML takes it: 019080 is 19080.
port=$GATEWAY_LISTENER_PORT
case "$port" in
  '' | *[!0-9]*) fail "GATEWAY_LISTENER_PORT: \"$port\" is not a port" ;;
esac
port=${port#"${port%%[!0]*}"}
if [ -z "$port" ] || [ "${#port}" -gt 5 ] || [ "$port" -gt 65535 ]; then
  fail "GATEWAY_LISTENER_PORT: \"$GATEWAY_LISTENER_PORT\" is not a port (1-65535)"
fi
GATEWAY_LISTENER_PORT=$port
if [ -n "$GATEWAY_THUNDER_ISSUER" ]; then has_issuer=1; else has_issuer=0; fi
if [ -n "$GATEWAY_THUNDER_JWKS_URL" ]; then has_jwks=1; else has_jwks=0; fi
if [ "$has_issuer" != "$has_jwks" ]; then
  fail "GATEWAY_THUNDER_ISSUER and GATEWAY_THUNDER_JWKS_URL must be set together"
fi

# trusted-issuers.conf: the operator's extra jwtauth_v1 key managers, "name
# issuer jwks-uri" per line, # comments. No line, no change to config.toml.
# Everything is checked here, never fetched; errors name the line, not its text.
GATEWAY_TRUSTED_KEYMANAGERS=
if [ -f "$SRC_DIR/trusted-issuers.conf" ]; then
  [ "$(wc -c <"$SRC_DIR/trusted-issuers.conf")" -le 65536 ] || fail "trusted-issuers.conf is over 64 KiB"
  GATEWAY_TRUSTED_KEYMANAGERS=$(LC_ALL=C TRUSTED_THUNDER_ISSUER=$GATEWAY_THUNDER_ISSUER awk '
    function bad(why) { print "gateway-config: trusted-issuers.conf line " NR ": " why > "/dev/stderr"; failed = 1; exit 1 }
    # An https URL with a DNS host: no credentials, port-less IP, query or fragment.
    function url(u,    host, rest, port, tmp, labels, n, i) {
      if (length(u) > 1024 || u !~ /^https:\/\/[A-Za-z0-9.-]+(:[0-9]+)?(\/[A-Za-z0-9._~%:@+=,\/-]*)?$/) return 0
      rest = substr(u, 9); host = rest; sub(/[:\/].*/, "", host)
      # A given port is 1-65535.
      if (substr(rest, length(host) + 1, 1) == ":") {
        port = substr(rest, length(host) + 2); sub(/\/.*/, "", port)
        if (length(port) > 5 || port + 0 < 1 || port + 0 > 65535) return 0
      }
      # Every % starts a two-digit hex escape.
      tmp = u
      while ((i = index(tmp, "%")) > 0) {
        if (substr(tmp, i + 1, 2) !~ /^[0-9A-Fa-f][0-9A-Fa-f]$/) return 0
        tmp = substr(tmp, i + 3)
      }
      # DNS labels are 1-63 letters, digits or inner hyphens; the host is at most 253 characters.
      if (length(host) > 253) return 0
      n = split(host, labels, ".")
      for (i = 1; i <= n; i++)
        if (length(labels[i]) > 63 || labels[i] !~ /^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?$/) return 0
      return host ~ /\./ && host !~ /^[0-9.]+$/ && host !~ /\.(local|internal)$|^localhost$/
    }
    /^[ \t]*(#|$)/ { next }
    /[^ -~\t]/ { bad("only printable ASCII is allowed") }
    NF != 3 { bad("expected: name issuer jwks-uri") }
    {
      if (++n > 32) bad("more than 32 issuers")
      if (length($1) > 63 || $1 !~ /^[a-z][a-z0-9_-]*$/) bad("name must be lowercase letters, digits, - or _ (up to 63)")
      if ($1 == "agent-manager-service" || $1 == "thunderkeymanager") bad("name is reserved")
      if (!url($2) || !url($3)) bad("issuer and jwks-uri must be https URLs with a DNS host, no query or fragment")
      # Trailing slashes are ignored when comparing issuers; the issuer is rendered as given.
      t = ENVIRON["TRUSTED_THUNDER_ISSUER"]; sub(/\/+$/, "", t); i = $2; sub(/\/+$/, "", i)
      if (i == t) bad("issuer is already trusted as ThunderKeyManager")
      if ($1 in names || i in issuers) bad("duplicate name or issuer")
      names[$1] = issuers[i] = 1
      out = out (out == "" ? "" : "\n") "[[policy_configurations.jwtauth_v1.keymanagers]]\nissuer = \"" $2 "\"\nname = \"" $1 "\"\n[policy_configurations.jwtauth_v1.keymanagers.jwks.remote]\nskipTlsVerify = false\nuri = \"" $3 "\""
    }
    END { if (!failed) print out }
  ' "$SRC_DIR/trusted-issuers.conf") || exit 1
fi
[ -n "${GATEWAY_TOKEN:-}" ] || [ -s "$OUT_DIR/registration-token" ] ||
  fail "GATEWAY_TOKEN is not set and $OUT_DIR/registration-token is missing (amp init ai-gateway writes it)"

# settle FILE: gives FILE to the gateway's user, readable by it alone.
settle() { chown "$OWNER" "$1" && chmod 600 "$1"; }

mkdir -p "$OUT_DIR/aesgcm-keys" "$OUT_DIR/listener-certs"
chown "$OWNER" "$OUT_DIR/aesgcm-keys" "$OUT_DIR/listener-certs"
chmod 700 "$OUT_DIR/aesgcm-keys" "$OUT_DIR/listener-certs"

password_file=$OUT_DIR/admin-password
if [ -n "${GATEWAY_ADMIN_PASSWORD:-}" ]; then
  printf '%s' "$GATEWAY_ADMIN_PASSWORD" >"$password_file.tmp"
  mv "$password_file.tmp" "$password_file"
elif [ ! -s "$password_file" ]; then
  echo "gateway-config: generating the gateway's admin password"
  openssl rand -base64 48 | tr -dc 'A-Za-z0-9' | cut -c1-24 | tr -d '\n' >"$password_file.tmp"
  mv "$password_file.tmp" "$password_file"
fi
settle "$password_file"

key_file=$OUT_DIR/aesgcm-keys/default-aesgcm256-v1.bin
if [ ! -s "$key_file" ]; then
  echo "gateway-config: generating the gateway's encryption key"
  openssl rand -out "$key_file.tmp" 32
  mv "$key_file.tmp" "$key_file"
fi
settle "$key_file"

cert_file=$OUT_DIR/listener-certs/default-listener.crt
cert_key=$OUT_DIR/listener-certs/default-listener.key
if [ ! -s "$cert_file" ] || [ ! -s "$cert_key" ]; then
  echo "gateway-config: generating the listener certificate for $GATEWAY_HOST"
  # An IP address is named as one; anything else as a DNS name.
  case "$GATEWAY_HOST" in *[!0-9.]*) san=DNS ;; *) san=IP ;; esac
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes \
    -keyout "$cert_key.tmp" -out "$cert_file.tmp" -days 825 -subj "/CN=$GATEWAY_HOST" \
    -addext "subjectAltName=$san:$GATEWAY_HOST,DNS:localhost" \
    -addext "keyUsage=critical,digitalSignature" -addext "extendedKeyUsage=serverAuth" 2>/dev/null
  mv "$cert_key.tmp" "$cert_key"
  mv "$cert_file.tmp" "$cert_file"
fi
settle "$cert_key"
settle "$cert_file"

if [ -n "${GATEWAY_TOKEN:-}" ]; then
  GATEWAY_REGISTRATION_TOKEN=$(printf '%s' "$GATEWAY_TOKEN" | tr -d '\r\n')
else
  GATEWAY_REGISTRATION_TOKEN=$(tr -d '\r\n' <"$OUT_DIR/registration-token")
fi
GATEWAY_ADMIN_PASSWORD=$(cat "$password_file")
export GATEWAY_CONTROLPLANE_HOST GATEWAY_CONTROLPLANE_INSECURE GATEWAY_AMP_JWKS_URL GATEWAY_HOST GATEWAY_LISTENER_PORT \
  GATEWAY_THUNDER_ISSUER GATEWAY_THUNDER_JWKS_URL GATEWAY_TRUSTED_KEYMANAGERS GATEWAY_REGISTRATION_TOKEN GATEWAY_ADMIN_PASSWORD

# {{q NAME}} becomes NAME's value as a TOML basic string, {{NAME}} the bare
# value; lines from {{if NAME}} to {{end}} stay only when NAME is set. The
# template's leading comment describes the template, not the file.
# render FILE TRACING FOR: renders the template into FILE, with the policy
# engine's tracing TRACING (true or false), for the services FOR names.
render() {
GATEWAY_TRACING=$2 RENDER_FOR=$3 awk '
  BEGIN {
    header = 1
    # TOML basic strings escape the backslash, the quote and control characters.
    for (i = 1; i < 32; i++) esc[sprintf("%c", i)] = sprintf("\\u%04X", i)
    esc[sprintf("%c", 127)] = "\\u007F"
    esc["\t"] = "\\t"; esc["\n"] = "\\n"; esc["\r"] = "\\r"
    esc["\\"] = "\\\\"; esc["\""] = "\\\""
    print "# AI Gateway configuration, " ENVIRON["RENDER_FOR"] "."
    print "# Rendered at every start by the gateway-config service from"
    print "# deployments/compose/gateway/config.toml.tmpl; edit that instead."
  }
  function quote(s,    out, i, c) {
    out = ""
    for (i = 1; i <= length(s); i++) {
      c = substr(s, i, 1)
      out = out ((c in esc) ? esc[c] : c)
    }
    return "\"" out "\""
  }
  header && /^#/ { next }
  { header = 0 }
  /^\{\{if [A-Z_]+\}\}$/ { name = substr($0, 6, length($0) - 7); skip = (ENVIRON[name] == ""); next }
  /^\{\{end\}\}$/ { skip = 0; next }
  skip { next }
  {
    rest = $0; out = ""
    while (match(rest, /\{\{(q )?[A-Z_]+\}\}/)) {
      tag = substr(rest, RSTART + 2, RLENGTH - 4)
      value = substr(tag, 1, 2) == "q " ? quote(ENVIRON[substr(tag, 3)]) : ENVIRON[tag]
      out = out substr(rest, 1, RSTART - 1) value
      rest = substr(rest, RSTART + RLENGTH)
    }
    print out rest
  }
' "$SRC_DIR/config.toml.tmpl" >"$OUT_DIR/$1.tmp"
mv "$OUT_DIR/$1.tmp" "$OUT_DIR/$1"
settle "$OUT_DIR/$1"
echo "gateway-config: wrote $OUT_DIR/$1"
}

# Tracing is off in the shared file, so the router sends no spans.
render config.toml false "shared by gateway-controller and gateway-runtime"
render gateway-runtime.toml true "gateway-runtime's, with the policy engine's tracing on"
