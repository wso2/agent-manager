#!/bin/sh
# install.sh — install AMP Lite as a service, with the AI Gateway next to it.
#
#   Linux (and WSL2):  curl -fsSL <release>/install.sh | sudo sh
#   macOS:             curl -fsSL <release>/install.sh | sh
#
# amp runs as a binary on the host (systemd on Linux, launchd on macOS); the AI
# Gateway's controller and runtime run in Docker next to it. Running the script
# again upgrades amp and keeps amp.yaml, the data and the generated secrets.
#
# Settings (environment):
#   AMP_VERSION        version to install (default: this release, else the latest)
#   AMP_DOWNLOAD_BASE  where the archives come from: a URL or a local directory
#   AMP_API_PORT       console and API port (default 9000)
#   AMP_INTERNAL_PORT  gateway control-plane port (default 9243)
#   AMP_GATEWAY_PORT   AI Gateway port for agent traffic (default 19080)
#   AMP_PUBLIC_URL     URL people open the console at (default http://<host>:<api port>)
set -eu

REPO="wso2/agent-manager"
# The release this copy came from; the release job stamps it. Empty in the
# repository, where the latest release is used.
AMP_DEFAULT_VERSION=""
# The AI Gateway images, the same as deployments/standalone/docker-compose.yml.
GATEWAY_VERSION="2026.09.24"
GATEWAY_UID=10001

API_PORT="${AMP_API_PORT:-9000}"
INTERNAL_PORT="${AMP_INTERNAL_PORT:-9243}"
GATEWAY_PORT="${AMP_GATEWAY_PORT:-19080}"

log() { printf '==> %s\n' "$*"; }
warn() { printf 'Warning: %s\n' "$*" >&2; }
fail() { printf 'Error: %s\n' "$*" >&2; exit 1; }

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

# --- Platform and prerequisites -------------------------------------------------
# Everything is checked before anything is changed.

detect_platform() {
	OS=$(uname -s | tr '[:upper:]' '[:lower:]')
	case "$OS" in
		linux | darwin) ;;
		*) fail "unsupported OS: $OS. On Windows, run this inside WSL2 (Ubuntu)." ;;
	esac
	ARCH=$(uname -m)
	case "$ARCH" in
		x86_64 | amd64) ARCH=amd64 ;;
		aarch64 | arm64) ARCH=arm64 ;;
		*) fail "unsupported architecture: $ARCH (amd64 and arm64 are supported)" ;;
	esac
	WSL=false
	if [ "$OS" = linux ] && grep -qi microsoft /proc/version 2>/dev/null; then WSL=true; fi
}

check_prereqs() {
	if [ "$OS" = linux ]; then
		[ "$(id -u)" -eq 0 ] || fail "run as root on Linux: curl -fsSL <url>/install.sh | sudo sh"
		if [ ! -d /run/systemd/system ]; then
			if [ "$WSL" = true ]; then
				fail "systemd is not running in this WSL distribution. Add these lines to /etc/wsl.conf, run 'wsl --shutdown' in Windows, then run this again:
  [boot]
  systemd=true"
			fi
			fail "systemd is not running; amp is installed as a systemd service"
		fi
	elif [ "$(id -u)" -eq 0 ]; then
		fail "on macOS, run as your own user (no sudo): amp is installed for you, as a launchd agent"
	fi
	command -v curl >/dev/null 2>&1 || command -v wget >/dev/null 2>&1 || fail "curl or wget is needed"
	command -v tar >/dev/null 2>&1 || fail "tar is needed"
	command -v docker >/dev/null 2>&1 || fail "Docker is needed for the AI Gateway. Install Docker Engine (Linux), or Docker Desktop or Colima (macOS), then run this again."
	docker info >/dev/null 2>&1 || fail "Docker is installed but not running (or this user can't reach it). Start it and run this again."
	docker compose version >/dev/null 2>&1 || fail "Docker Compose v2 ('docker compose') is needed"
}

check_ports() {
	for p in "$API_PORT" "$INTERNAL_PORT" "$GATEWAY_PORT"; do
		case "$p" in
			'' | *[!0-9]*) fail "port '$p' is not a number" ;;
			0?*) fail "port '$p' has a leading zero; write it as a plain number" ;;
		esac
		[ "$p" -ge 1 ] && [ "$p" -le 65535 ] || fail "port $p is out of range (1-65535)"
	done
	if [ "$API_PORT" = "$INTERNAL_PORT" ] || [ "$API_PORT" = "$GATEWAY_PORT" ] || [ "$INTERNAL_PORT" = "$GATEWAY_PORT" ]; then
		fail "AMP_API_PORT ($API_PORT), AMP_INTERNAL_PORT ($INTERNAL_PORT) and AMP_GATEWAY_PORT ($GATEWAY_PORT) must all differ"
	fi
}

port_in_use() { # PORT: something is listening on it
	if command -v ss >/dev/null 2>&1; then
		[ -n "$(ss -Hltn "sport = :$1" 2>/dev/null)" ]
	elif command -v lsof >/dev/null 2>&1; then
		lsof -nP -iTCP:"$1" -sTCP:LISTEN >/dev/null 2>&1
	else
		return 1
	fi
}

# The ports must be free, except those an existing install already holds: an
# upgrade restarts amp and the gateway on them.
check_ports_free() {
	held=""
	if [ -f "$ENV_FILE" ]; then
		held=$(awk -F= '
			/^(SERVER_PORT|INTERNAL_SERVER_PORT)=/ { v = $2; gsub(/"/, "", v); print v }
			/^MODULE_AI_GATEWAY_A2A_CARD_FETCH_DIAL_ADDR=/ { v = $2; gsub(/"/, "", v); sub(/.*:/, "", v); print v }
		' "$ENV_FILE" | tr '\n' ' ')
	fi
	for p in "$API_PORT" "$INTERNAL_PORT" "$GATEWAY_PORT"; do
		case " $held " in
			*" $p "*) continue ;;
		esac
		port_in_use "$p" && fail "port $p is already in use; free it or choose another with AMP_API_PORT, AMP_INTERNAL_PORT or AMP_GATEWAY_PORT"
	done
	return 0
}

# --- Layout ---------------------------------------------------------------------

set_layout() {
	if [ "$OS" = linux ]; then
		BIN_DIR="${AMP_INSTALL_DIR:-/usr/local/bin}"
		CONF_DIR=/etc/amp
		DATA_DIR=/var/lib/amp
		LOG_HINT="journalctl -u amp"
	else
		BIN_DIR="${AMP_INSTALL_DIR:-$HOME/.local/bin}"
		CONF_DIR="$HOME/Library/Application Support/amp"
		DATA_DIR="$CONF_DIR/data"
		LOG_FILE="$HOME/Library/Logs/amp.log"
		LOG_HINT="tail -f \"$LOG_FILE\""
	fi
	CONFIG="$CONF_DIR/amp.yaml"
	ENV_FILE="$CONF_DIR/amp.env"
	GATEWAY_DIR="$DATA_DIR/gateway"
	AMP="$BIN_DIR/amp"
}

# Sets PUBLIC_URL once, before anything changes. It runs in the main shell, not a
# command substitution, so a failure here stops the installer.
resolve_public_url() {
	# An existing amp.yaml must be readable whatever sets the URL: later steps
	# (amp init, amp serve) read it too.
	kept=""
	if [ -f "$CONFIG" ]; then
		config_text=$(cat "$CONFIG") || fail "$CONFIG exists but can't be read; run the installer as the user that owns it"
		kept=$(printf '%s\n' "$config_text" | sed -n 's/^[[:space:]]*public_url:[[:space:]]*//p' | head -1 | tr -d "\"'" | sed 's/[[:space:]]*#.*$//; s/[[:space:]]*$//')
		kept="${kept%/}"
	fi
	if [ -n "${AMP_PUBLIC_URL:-}" ]; then
		PUBLIC_URL="${AMP_PUBLIC_URL%/}"
		# The installer never rewrites amp.yaml, so a different URL there would
		# leave the console signing in at the old address.
		if [ -n "$kept" ] && [ "$kept" != "$PUBLIC_URL" ]; then
			fail "AMP_PUBLIC_URL is $PUBLIC_URL but server.public_url in $CONFIG is $kept. Change server.public_url there to $PUBLIC_URL and run this again."
		fi
		return
	fi
	# On a re-run, the URL already in amp.yaml wins over a detected one, so the
	# gateway and console URLs keep matching the address people use.
	if [ -n "$kept" ]; then
		PUBLIC_URL="$kept"
		return
	fi
	host=localhost
	# A Linux VM is reached from other machines; WSL2 and macOS from this one.
	if [ "$OS" = linux ] && [ "$WSL" = false ]; then
		ip=$(hostname -I 2>/dev/null | awk '{ print $1 }')
		[ -n "$ip" ] && host="$ip"
	fi
	PUBLIC_URL="http://$host:$API_PORT"
}

url_host() { # URL: its host, keeping an IPv6 address's brackets ([2001:db8::1])
	rest="${1#*://}"
	case "$rest" in
		\[*) printf '%s]' "${rest%%]*}" ;;
		*)
			rest="${rest%%/*}"
			printf '%s' "${rest%%:*}"
			;;
	esac
}

# --- Download -------------------------------------------------------------------

fetch() { # SOURCE DEST: SOURCE is a URL or a path in a local AMP_DOWNLOAD_BASE
	case "$1" in
		http://* | https://*)
			if command -v curl >/dev/null 2>&1; then
				curl -fsSL -o "$2" "$1"
			else
				wget -qO "$2" "$1"
			fi
			;;
		*) cp "$1" "$2" ;;
	esac
}

resolve_version() {
	VERSION="${AMP_VERSION:-$AMP_DEFAULT_VERSION}"
	if [ -z "$VERSION" ]; then
		log "Finding the latest release"
		fetch "https://api.github.com/repos/$REPO/releases/latest" "$TMP/latest.json" ||
			fail "could not reach GitHub; set AMP_VERSION to install a given version"
		VERSION=$(sed -n 's/.*"tag_name": *"amp\/v\([^"]*\)".*/\1/p' "$TMP/latest.json" | head -1)
		[ -n "$VERSION" ] || fail "the latest release is not an amp release; set AMP_VERSION"
	fi
	VERSION="${VERSION#v}"
	BASE="${AMP_DOWNLOAD_BASE:-https://github.com/$REPO/releases/download/amp/v$VERSION}"
	BASE="${BASE%/}"
}

sha_check() { # FILE CHECKSUMS
	name=$(basename "$1")
	want=$(awk -v n="$name" '$2 == n || $2 == "*" n { print $1 }' "$2")
	[ -n "$want" ] || fail "$name is not listed in its checksums"
	if command -v sha256sum >/dev/null 2>&1; then
		got=$(sha256sum "$1" | awk '{ print $1 }')
	else
		got=$(shasum -a 256 "$1" | awk '{ print $1 }')
	fi
	[ "$got" = "$want" ] || fail "$name does not match its checksum; not installing"
}

download() {
	archive="amp_v${VERSION}_${OS}_${ARCH}.tar.gz"
	bundle="wso2-agent-manager-standalone-${VERSION}.tar.gz"
	log "Downloading amp $VERSION ($OS/$ARCH)"
	fetch "$BASE/checksums.txt" "$TMP/checksums.txt" || fail "no amp binaries found for $VERSION at $BASE"
	fetch "$BASE/$archive" "$TMP/$archive" || fail "could not download $archive"
	sha_check "$TMP/$archive" "$TMP/checksums.txt"
	# The release's Compose bundle carries the gateway's LLM pricing data.
	fetch "$BASE/$bundle.sha256" "$TMP/$bundle.sha256" || fail "could not download $bundle.sha256"
	fetch "$BASE/$bundle" "$TMP/$bundle" || fail "could not download $bundle"
	sha_check "$TMP/$bundle" "$TMP/$bundle.sha256"
	mkdir -p "$TMP/amp" "$TMP/bundle"
	tar -xzf "$TMP/$archive" -C "$TMP/amp"
	tar -xzf "$TMP/$bundle" -C "$TMP/bundle" standalone/gateway/model_prices.json
}

# --- Install --------------------------------------------------------------------

install_files() {
	if [ "$OS" = linux ] && ! id amp >/dev/null 2>&1; then
		log "Creating the amp system user"
		useradd --system --home-dir "$DATA_DIR" --shell /usr/sbin/nologin amp
	fi
	mkdir -p "$BIN_DIR" "$CONF_DIR" "$DATA_DIR" "$GATEWAY_DIR"
	# Replace the binary in one rename, so a running service never sees half a file.
	cp "$TMP/amp/amp" "$BIN_DIR/.amp.new"
	chmod 755 "$BIN_DIR/.amp.new"
	mv "$BIN_DIR/.amp.new" "$AMP"
	cp "$TMP/bundle/standalone/gateway/model_prices.json" "$GATEWAY_DIR/model_prices.json"
	chmod 644 "$GATEWAY_DIR/model_prices.json"
	if [ "$OS" = linux ]; then
		chown amp:amp "$DATA_DIR"
		chmod 750 "$DATA_DIR"
		chmod 755 "$GATEWAY_DIR"
	fi
}

write_config() {
	if [ -f "$CONFIG" ]; then
		log "Keeping $CONFIG"
		return
	fi
	log "Writing $CONFIG"
	cat > "$CONFIG" <<EOF
# AMP Lite settings. Every key is in the configuration reference:
# https://github.com/$REPO/blob/amp-2.x/docs/amp-lite/configuration.md
# The installer writes this file once and keeps it on upgrades. Ports and the
# gateway connection are in amp.env next to it, which the installer manages.
server:
  public_url: $PUBLIC_URL
auth:
  # Sign-in checks passwords against a local users file. Use "idp" with an
  # identity provider for anything shared.
  mode: file
db:
  driver: sqlite
EOF
	[ "$OS" = linux ] && chmod 644 "$CONFIG"
	return 0
}

# Settings the installer owns: rewritten on every run. The systemd unit reads it as
# an EnvironmentFile; the launchd agent sources it. Values are double-quoted, which
# both accept, because macOS paths have spaces (Application Support).
write_env() {
	gw_host="$(url_host "$PUBLIC_URL")"
	cat > "$ENV_FILE" <<EOF
AMP_CONFIG="$CONFIG"
AMP_DATA_DIR="$DATA_DIR"
SERVER_PORT="$API_PORT"
INTERNAL_SERVER_PORT="$INTERNAL_PORT"
SECRET_MANAGER_PROVIDER="unsupported"
MODULE_AI_GATEWAY_DEFAULT_GATEWAY_NAME="default"
MODULE_AI_GATEWAY_DEFAULT_GATEWAY_VHOST="http://$gw_host:$GATEWAY_PORT"
MODULE_AI_GATEWAY_DEFAULT_GATEWAY_TOKEN_FILE="$GATEWAY_DIR/registration-token"
MODULE_AI_GATEWAY_A2A_CARD_FETCH_DIAL_ADDR="localhost:$GATEWAY_PORT"
CONSOLE_GATEWAY_VERSION="v$GATEWAY_VERSION"
CONSOLE_GATEWAY_CONTROL_PLANE_URL="https://$gw_host:$INTERNAL_PORT"
CONSOLE_FEATURE_FLAG_ENABLE_PROFILE_MANAGEMENT="true"
CONSOLE_FEATURE_FLAG_ENABLE_USER_MANAGEMENT="true"
CONSOLE_FEATURE_FLAG_ENABLE_SELF_HOSTED_GATEWAYS="true"
EOF
	[ "$OS" = linux ] && chmod 644 "$ENV_FILE"
	return 0
}

# amp init generates the secrets (kept on later runs), the gateway's config.toml,
# keys and registration token, and the sign-in users file from amp.yaml (rewritten
# on every run, so users added to amp.yaml take effect when this runs again). It runs with its own settings: the token-file
# setting amp serve uses must not be set, because init is what creates that file.
run_init() {
	log "Generating secrets and the gateway configuration"
	gw_host="$(url_host "$PUBLIC_URL")"
	owner=""
	gw_owner=""
	if [ "$OS" = linux ]; then
		owner="$(id -u amp):$(id -g amp)"
		gw_owner="$GATEWAY_UID:$GATEWAY_UID"
	fi
	env -i PATH="$PATH" HOME="${HOME:-/root}" \
		AMP_CONFIG="$CONFIG" \
		AMP_DATA_DIR="$DATA_DIR" \
		AMP_FILE_OWNER="$owner" \
		MODULE_AI_GATEWAY_FILE_OWNER="$gw_owner" \
		MODULE_AI_GATEWAY_CONTROLPLANE_HOST="host.docker.internal:$INTERNAL_PORT" \
		MODULE_AI_GATEWAY_AMP_JWKS_URL="http://host.docker.internal:$API_PORT/auth/external/jwks.json" \
		MODULE_AI_GATEWAY_HOST="$gw_host" \
		MODULE_AI_GATEWAY_LISTENER_PORT=19080 \
		"$AMP" init secrets "$DATA_DIR/secrets" ai-gateway "$GATEWAY_DIR" fileauth "$DATA_DIR/fileauth" >"$TMP/init.log" 2>&1 ||
		{ cat "$TMP/init.log" >&2; fail "amp init failed"; }
}

install_service() {
	if [ "$OS" = linux ]; then
		log "Installing the amp systemd service"
		cat > /etc/systemd/system/amp.service <<EOF
[Unit]
Description=WSO2 Agent Manager (AMP Lite)
After=network-online.target
Wants=network-online.target

[Service]
User=amp
Group=amp
EnvironmentFile=$ENV_FILE
ExecStart=$AMP serve --migrate
Restart=on-failure
RestartSec=5
NoNewPrivileges=true
ProtectSystem=full
ReadWritePaths=$DATA_DIR

[Install]
WantedBy=multi-user.target
EOF
		systemctl daemon-reload
		systemctl enable amp.service >/dev/null 2>&1
		systemctl restart amp.service
	else
		log "Installing the amp launchd agent"
		plist="$HOME/Library/LaunchAgents/com.wso2.amp.plist"
		mkdir -p "$HOME/Library/LaunchAgents" "$(dirname "$LOG_FILE")"
		cat > "$plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>com.wso2.amp</string>
  <key>ProgramArguments</key>
  <array>
    <string>/bin/sh</string>
    <string>-c</string>
    <string>set -a; . "\$0"; set +a; exec "\$1" serve --migrate</string>
    <string>$ENV_FILE</string>
    <string>$AMP</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
  <key>StandardOutPath</key><string>$LOG_FILE</string>
  <key>StandardErrorPath</key><string>$LOG_FILE</string>
</dict>
</plist>
EOF
		launchctl bootout "gui/$(id -u)/com.wso2.amp" >/dev/null 2>&1 || true
		launchctl bootstrap "gui/$(id -u)" "$plist"
	fi
}

# One bounded health request. curl's -m caps the whole request; wget's -T only
# caps idle time, so it gets one try and, where the timeout command exists
# (Linux), a hard limit too.
health_ok() {
	url="http://localhost:$API_PORT/health"
	if command -v curl >/dev/null 2>&1; then
		curl -fs -m 3 -o /dev/null "$url" 2>/dev/null
	elif command -v timeout >/dev/null 2>&1; then
		timeout 5 wget -q --tries=1 -T 3 -O /dev/null "$url" 2>/dev/null
	else
		wget -q --tries=1 -T 3 -O /dev/null "$url" 2>/dev/null
	fi
}

wait_healthy() {
	log "Waiting for amp to start"
	deadline=$(($(date +%s) + 60))
	while [ "$(date +%s)" -lt "$deadline" ]; do
		if health_ok; then
			return 0
		fi
		sleep 1
	done
	fail "amp did not start on port $API_PORT within 60 seconds. Check the log: $LOG_HINT"
}

start_gateway() {
	log "Starting the AI Gateway (Docker)"
	cat > "$GATEWAY_DIR/compose.yaml" <<EOF
# Written by the AMP installer; rewritten on every run.
name: amp-gateway
services:
  gateway-controller:
    image: ghcr.io/wso2/api-platform/gateway-controller:$GATEWAY_VERSION
    command: ["-config", "/amp/gw/config.toml"]
    environment:
      GATEWAY_CONTROLLER_HOST: gateway-controller
    extra_hosts: ["host.docker.internal:host-gateway"]
    volumes:
      - "$GATEWAY_DIR:/amp/gw:ro"
      - gateway-data:/app/data
    healthcheck:
      test: ["CMD-SHELL", "wget -qO- http://localhost:9092/api/admin/v1/health >/dev/null"]
      interval: 3s
      retries: 40
    restart: unless-stopped
  gateway-runtime:
    image: ghcr.io/wso2/api-platform/gateway-runtime:$GATEWAY_VERSION
    command: ["--pol.config", "/amp/gw/config.toml"]
    ports: ["$GATEWAY_PORT:19080"]
    environment:
      GATEWAY_CONTROLLER_HOST: gateway-controller
      ROUTER_ADMIN_ENABLED: "false"
    extra_hosts: ["host.docker.internal:host-gateway"]
    volumes:
      - "$GATEWAY_DIR:/amp/gw:ro"
      - "$GATEWAY_DIR/model_prices.json:/etc/policy-engine/llm-pricing/model_prices.json:ro"
    depends_on:
      gateway-controller:
        condition: service_healthy
    healthcheck:
      test: ["CMD-SHELL", "nc -z localhost 19080"]
      interval: 3s
      retries: 40
    restart: unless-stopped
volumes:
  gateway-data:
EOF
	docker compose -f "$GATEWAY_DIR/compose.yaml" up -d --wait --remove-orphans >"$TMP/gateway.log" 2>&1 ||
		{ cat "$TMP/gateway.log" >&2; fail "the AI Gateway did not start"; }
}

summary() {
	run_as=""
	[ "$OS" = linux ] && run_as="sudo -u amp "
	cat <<EOF

AMP $VERSION is running.

  Console:   $PUBLIC_URL   (sign in as admin)
  Password:  ${run_as}env AMP_CONFIG="$CONFIG" AMP_DATA_DIR="$DATA_DIR" "$AMP" secret show admin-password
  Gateway:   port $GATEWAY_PORT, for agent traffic
  Settings:  $CONFIG
  Logs:      $LOG_HINT

Run this script again to upgrade; your settings and data are kept.
EOF
	case ":$PATH:" in
		*":$BIN_DIR:"*) ;;
		*) printf '\nAdd %s to your PATH to run amp directly.\n' "$BIN_DIR" ;;
	esac
}

main() {
	detect_platform
	check_prereqs
	check_ports
	set_layout
	resolve_public_url
	check_ports_free
	resolve_version
	download
	install_files
	write_config
	write_env
	run_init
	install_service
	wait_healthy
	start_gateway
	summary
}

main "$@"
