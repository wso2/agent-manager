#!/bin/sh
# Renders ThunderID's own configuration from this service's environment, then
# either runs ThunderID's setup (--setup) or starts the server:
#   THUNDER_PORT          the port it listens on (8080)
#   THUNDER_PUBLIC_URL    where browsers reach it, the token issuer
#   THUNDER_CORS_ORIGINS  origins browsers may call it from, comma-separated
#   THUNDER_ADMIN_USERNAME, _EMAIL, _GIVEN_NAME, _FAMILY_NAME  its admin
#
# The setup also applies the bootstrap resources amp-init generated for Agent
# Manager's clients, users and resources. It runs whenever those or the ones
# rendered here differ from what the last successful setup applied.
# Re-running it is additive: it creates or updates the resources and keeps
# everything else in the database. It also sets the admin password to
# ADMIN_PASSWORD again. Additional users (users/) are imported only once
# each: ThunderID refuses to write a credential twice.
set -eu

THUNDER_HOME=/opt/thunderid
HERE=$(dirname "$0")
CONF=${AMP_THUNDER_CONFIG:-/amp/thunder-config}
STAMP="$THUNDER_HOME/database/.amp-bootstrap.sha256"
CREATED_USERS="$THUNDER_HOME/database/.amp-users"

THUNDER_PORT=${THUNDER_PORT:-8080}
THUNDER_PUBLIC_URL=${THUNDER_PUBLIC_URL:-http://thunder.amp.localhost:$THUNDER_PORT}
THUNDER_PUBLIC_URL=${THUNDER_PUBLIC_URL%/}
THUNDER_CORS_ORIGINS=${THUNDER_CORS_ORIGINS:-http://localhost:9000,http://localhost:3000}
THUNDER_ADMIN_USERNAME=${THUNDER_ADMIN_USERNAME:-admin}
THUNDER_ADMIN_EMAIL=${THUNDER_ADMIN_EMAIL:-admin@example.com}
THUNDER_ADMIN_GIVEN_NAME=${THUNDER_ADMIN_GIVEN_NAME:-Admin}
THUNDER_ADMIN_FAMILY_NAME=${THUNDER_ADMIN_FAMILY_NAME:-User}

# amp-init's bootstrap resources carry secrets, so only their owner may read
# them. Started as root, the setup takes a copy ThunderID's user owns,
# continues as that user, and removes the copy when it ends.
if [ "${1:-}" = "--setup" ] && [ "$(id -u)" = 0 ]; then
    stage=$(mktemp -d)
    trap 'rm -rf "$stage"' EXIT
    cp -R "$CONF"/. "$stage"/
    chown -R thunderid:thunderid "$stage"
    export AMP_THUNDER_CONFIG="$stage"
    su -p -s /bin/sh thunderid -c "exec /bin/sh '$0' --setup"
    exit
fi

fail() {
    echo "thunder: $*" >&2
    exit 1
}

case $THUNDER_PORT in
    '' | *[!0-9]*) fail "THUNDER_PORT: '$THUNDER_PORT' is not a port" ;;
esac
case $THUNDER_PUBLIC_URL in
    http://* | https://*) ;;
    *) fail "THUNDER_PUBLIC_URL: '$THUNDER_PUBLIC_URL' is not an http(s) URL" ;;
esac
public_scheme=${THUNDER_PUBLIC_URL%%://*}
public_hostport=${THUNDER_PUBLIC_URL#*://}
public_hostport=${public_hostport%%/*}
# An IPv6 host keeps its brackets; only a colon after them starts the port.
case $public_hostport in
    \[*\]:*) public_host=${public_hostport%%]*}] public_port=${public_hostport##*]:} ;;
    \[*\]) public_host=$public_hostport public_port= ;;
    *:*) public_host=${public_hostport%:*} public_port=${public_hostport##*:} ;;
    *) public_host=$public_hostport public_port= ;;
esac
if [ -z "$public_port" ]; then
    public_port=80
    [ "$public_scheme" = https ] && public_port=443
fi

# quote prints $1 as a double-quoted YAML and JavaScript string.
quote() {
    printf '"%s"' "$(printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g')"
}

# origins prints the comma-separated $1 as a list of quoted strings.
origins() {
    list=""
    old_ifs=$IFS
    IFS=,
    for o in $1; do
        o=$(printf '%s' "$o" | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//')
        [ -n "$o" ] && list="${list:+$list, }$(quote "$o")"
    done
    IFS=$old_ifs
    printf '[%s]' "$list"
}

# sub escapes $1 for the replacement side of sed's s|||.
sub() {
    printf '%s' "$1" | sed -e 's/[\\&|]/\\&/g'
}

# render writes template $1 to $2 with every @NAME@ filled in.
render() {
    sed -e "s|@THUNDER_PORT@|$THUNDER_PORT|g" \
        -e "s|@THUNDER_PUBLIC_URL@|$(sub "$(quote "$THUNDER_PUBLIC_URL")")|g" \
        -e "s|@THUNDER_MCP_IDENTIFIER@|$(sub "$(quote "$THUNDER_PUBLIC_URL/mcp")")|g" \
        -e "s|@THUNDER_PUBLIC_SCHEME@|$(sub "$(quote "$public_scheme")")|g" \
        -e "s|@THUNDER_PUBLIC_HOST@|$(sub "$(quote "$public_host")")|g" \
        -e "s|@THUNDER_PUBLIC_PORT@|$public_port|g" \
        -e "s|@THUNDER_CORS_ORIGINS@|$(sub "$(origins "$THUNDER_CORS_ORIGINS")")|g" \
        -e "s|@THUNDER_ADMIN_USERNAME@|$(sub "$(quote "$THUNDER_ADMIN_USERNAME")")|g" \
        -e "s|@THUNDER_ADMIN_EMAIL@|$(sub "$(quote "$THUNDER_ADMIN_EMAIL")")|g" \
        -e "s|@THUNDER_ADMIN_GIVEN_NAME@|$(sub "$(quote "$THUNDER_ADMIN_GIVEN_NAME")")|g" \
        -e "s|@THUNDER_ADMIN_FAMILY_NAME@|$(sub "$(quote "$THUNDER_ADMIN_FAMILY_NAME")")|g" \
        "$1" > "$2"
}

# Rewritten in place: the image's deployment.yaml cannot be replaced, only written.
render "$HERE/deployment.yaml" "$THUNDER_HOME/deployment.yaml"
render "$HERE/gate-config.js" "$THUNDER_HOME/apps/gate/config.js"
render "$HERE/console-config.js" "$THUNDER_HOME/apps/console/config.js"

cd "$THUNDER_HOME"
export BACKEND_PORT="$THUNDER_PORT"

if [ "${1:-}" = "--setup" ]; then
    own=$(mktemp -d)
    trap 'rm -rf "$own"' EXIT
    for f in "$HERE"/bootstrap/*.yaml; do
        render "$f" "$own/$(basename "$f")"
    done
    stamp=$(cat "$CONF/bootstrap.sha256" "$own"/*.yaml | sha256sum | cut -d' ' -f1)
    if [ -f "$STAMP" ] && [ "$(cat "$STAMP")" = "$stamp" ]; then
        echo "ThunderID bootstrap is up to date; skipping setup."
        exit 0
    fi
    # The admin password amp-init generated (or was given), from its file.
    if [ -z "${ADMIN_PASSWORD:-}" ] && [ -n "${ADMIN_PASSWORD_FILE:-}" ] && [ -r "$ADMIN_PASSWORD_FILE" ]; then
        ADMIN_PASSWORD=$(cat "$ADMIN_PASSWORD_FILE")
        export ADMIN_PASSWORD
    fi
    : "${ADMIN_PASSWORD:?ADMIN_PASSWORD or ADMIN_PASSWORD_FILE must be set to run the setup}"
    # ThunderID's setup creates its admin as ADMIN_USERNAME.
    export ADMIN_USERNAME="$THUNDER_ADMIN_USERNAME"
    # A restarted container still holds the files of its last run; keep only
    # ThunderID's own (0*), so a user imported then is not imported again.
    find "$THUNDER_HOME/bootstrap" -type f ! -name '0*' -delete
    cp "$CONF"/bootstrap/*.yaml "$own"/*.yaml "$THUNDER_HOME/bootstrap/"
    mkdir -p "$CREATED_USERS"
    new_users=""
    for f in "$CONF"/users/*.yaml; do
        [ -e "$f" ] || continue
        name=$(basename "$f")
        [ -e "$CREATED_USERS/$name" ] && continue
        cp "$f" "$THUNDER_HOME/bootstrap/"
        new_users="$new_users $name"
    done
    ./setup.sh
    for name in $new_users; do
        touch "$CREATED_USERS/$name"
    done
    echo "$stamp" > "$STAMP"
    exit 0
fi

exec ./start.sh
