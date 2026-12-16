#!/bin/bash

# Run tests with isolated test database
# This script sets up test database, creates its tables, and executes tests.
# The database is a fresh SQLite file unless DB_DRIVER is postgres or
# sqlserver, which use the server named in .env.test. There the tables come
# from schema.sql, applied by an owner, and the tests connect as a user that
# can only read and write data, as a production install does.

set -e

PROJECT_ROOT=$(pwd)
ENV_TEST_FILE="${ENV_TEST_FILE:-$PROJECT_ROOT/.env.test}"

if [ "${DB_DRIVER:-sqlite}" = "sqlite" ]; then
    mkdir -p localdata
    LOG_FILE="$PROJECT_ROOT/localdata/test_output_isolated.log"
    : > "$LOG_FILE"
    exec > >(tee -a "$LOG_FILE") 2>&1
    export DB_DRIVER=sqlite
    export DB_PATH="$PROJECT_ROOT/localdata/integration-test.db"
    export ENCRYPTION_KEY="${ENCRYPTION_KEY:-0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef}"
    export JWT_SIGNING_PRIVATE_KEY_PATH="$PROJECT_ROOT/keys/private.pem"
    export JWT_SIGNING_PUBLIC_KEYS_CONFIG="$PROJECT_ROOT/keys/public-keys-config.json"
    rm -f "$DB_PATH" "$DB_PATH-wal" "$DB_PATH-shm"
    echo "Running integration tests on SQLite ($DB_PATH)"
    bash scripts/gen_keys.sh
    go run ./cmd/migratedb
    # One package at a time: every test binary opens the same file.
    COVERAGE_OUT="${COVERAGE_OUT:-$PROJECT_ROOT/localdata/coverage-integration.out}"
    go test -v --race -p 1 -count=1 -tags=integration \
        -covermode=atomic \
        -coverpkg=./... \
        -coverprofile="$COVERAGE_OUT" \
        ./...
    exit $?
fi

# Check if .env.test exists
if [ ! -f "$ENV_TEST_FILE" ]; then
    echo "Error: $ENV_TEST_FILE not found"
    echo "Please create .env.test with test database configuration"
    exit 1
fi

# Load test database credentials from .env.test. Its values win over the
# environment's: this runner drops and recreates the database it names, so
# an inherited DB_NAME must never point it at another database.
. "$PROJECT_ROOT/scripts/dotenv.sh"
load_dotenv "$ENV_TEST_FILE" override

# Test database credentials from .env.test. That user is the admin: it
# creates the database and the two roles below.
TEST_DB_HOST="${DB_HOST}"
TEST_DB_PORT="${DB_PORT}"
TEST_DB_USER="${DB_USER}"
TEST_DB_PASSWORD="${DB_PASSWORD}"
TEST_DB_NAME="${DB_NAME}"
SCHEMA_SQL="$PROJECT_ROOT/../deployments/compose/db/postgres/schema.sql"
OWNER_ROLE="${TEST_DB_NAME}_owner"
OWNER_PASSWORD="owner-test-password"
APP_ROLE="${TEST_DB_NAME}_app"
APP_PASSWORD="app-test-password"

# SQL Server: provisioned by scripts/sqlserver_provision.sh as an operator would
# (deployments/compose/db/sqlserver/README.md), then the tests run as the app
# user. The .env.test user is the admin.
if [ "${DB_DRIVER:-}" = "sqlserver" ]; then
    mkdir -p localdata
    LOG_FILE="$PROJECT_ROOT/localdata/test_output_isolated.log"
    : > "$LOG_FILE"
    exec > >(tee -a "$LOG_FILE") 2>&1
    echo "Running integration tests on SQL Server ($TEST_DB_HOST:$TEST_DB_PORT/$TEST_DB_NAME)"
    bash scripts/gen_keys.sh
    TEST_DB_HOST="$TEST_DB_HOST" TEST_DB_PORT="$TEST_DB_PORT" TEST_DB_NAME="$TEST_DB_NAME" \
        TEST_DB_USER="$TEST_DB_USER" TEST_DB_PASSWORD="$TEST_DB_PASSWORD" \
        OWNER_USER="$OWNER_ROLE" OWNER_PASSWORD="Owner-$OWNER_PASSWORD-1" \
        APP_USER="$APP_ROLE" APP_PASSWORD="App-$APP_PASSWORD-1" \
        bash scripts/sqlserver_provision.sh "$PROJECT_ROOT/../deployments/compose/db/sqlserver/schema.sql"
    export JWT_SIGNING_PRIVATE_KEY_PATH="$PROJECT_ROOT/keys/private.pem"
    export JWT_SIGNING_PUBLIC_KEYS_CONFIG="$PROJECT_ROOT/keys/public-keys-config.json"
    export TEST_DB_ADMIN_USER="$TEST_DB_USER"
    export TEST_DB_ADMIN_PASSWORD="$TEST_DB_PASSWORD"
    export DB_USER="$APP_ROLE"
    export DB_PASSWORD="App-$APP_PASSWORD-1"
    COVERAGE_OUT="${COVERAGE_OUT:-$PROJECT_ROOT/localdata/coverage-integration.out}"
    go test -v --race -p 1 -count=1 -tags=integration \
        -covermode=atomic \
        -coverpkg=./... \
        -coverprofile="$COVERAGE_OUT" \
        ./...
    exit $?
fi

# psql_exec runs a one-off SQL command against the server. It prefers a psql
# binary on the host; if none exists (common on dev machines that only run
# Postgres via Docker), it falls back to executing psql inside the running
# Postgres container. Set PG_CONTAINER to override container auto-detection.
# Args: <extra-psql-flags...> -c "<sql>"  — passed straight through to psql.
# PSQL_USER and PSQL_PASSWORD connect as another role (default: the admin).
PG_CONTAINER="${PG_CONTAINER:-}"

detect_pg_container() {
    [ -n "$PG_CONTAINER" ] && { echo "$PG_CONTAINER"; return; }
    command -v docker >/dev/null 2>&1 || return
    # Find every Postgres container publishing the test port. We refuse to guess
    # when more than one matches: psql_exec drives destructive DROP/CREATE DATABASE
    # commands, so picking the wrong instance could wipe the wrong database.
    local matches
    matches="$(docker ps --filter "publish=${TEST_DB_PORT}" --format '{{.Names}} {{.Image}}' 2>/dev/null \
        | awk 'tolower($2) ~ /postgres/ {print $1}')"

    local count
    count="$(printf '%s\n' "$matches" | grep -c .)"
    if [ "$count" -gt 1 ]; then
        echo "✗ FAILED - Multiple Postgres containers publish port ${TEST_DB_PORT}; refusing to guess which to use." >&2
        echo "  Matching containers:" >&2
        printf '%s\n' "$matches" | sed 's/^/    /' >&2
        echo "  Set PG_CONTAINER=<name> to disambiguate." >&2
        return 1
    fi
    if [ "$count" -eq 0 ]; then
        # No match: let the caller (psql_exec) emit its install/PG_CONTAINER hint.
        return
    fi
    printf '%s\n' "$matches"
}

psql_exec() {
    if command -v psql >/dev/null 2>&1; then
        PGPASSWORD="${PSQL_PASSWORD:-$TEST_DB_PASSWORD}" psql \
            -h "$TEST_DB_HOST" -p "$TEST_DB_PORT" -U "${PSQL_USER:-$TEST_DB_USER}" "$@"
        return $?
    fi
    local container detect_rc
    container="$(detect_pg_container)"
    detect_rc=$?
    # detect_pg_container returns non-zero only when the match is ambiguous; it has
    # already printed the matching containers and the PG_CONTAINER hint to stderr.
    if [ "$detect_rc" -ne 0 ]; then
        return "$detect_rc"
    fi
    if [ -z "$container" ]; then
        echo "✗ FAILED - psql not found on host and no Postgres container detected." >&2
        echo "  Install psql (brew install libpq) or set PG_CONTAINER=<name>." >&2
        return 127
    fi
    # Inside the container, connect over the local socket as the configured user.
    docker exec -e PGPASSWORD="${PSQL_PASSWORD:-$TEST_DB_PASSWORD}" -i "$container" \
        psql -U "${PSQL_USER:-$TEST_DB_USER}" "$@"
}

# Set up log file early so ALL output (including migration failures) is captured
mkdir -p localdata
LOG_FILE="$PROJECT_ROOT/localdata/test_output_isolated.log"
: > "$LOG_FILE"

# Tee all subsequent stdout/stderr to the log file while still showing on terminal
exec > >(tee -a "$LOG_FILE") 2>&1

echo "========================================"
echo "Running tests with isolated test database"
echo "========================================"
echo ""
echo "Test Database Configuration (from .env.test):"
echo "  Host: $TEST_DB_HOST"
echo "  Port: $TEST_DB_PORT"
echo "  Database: $TEST_DB_NAME"
echo "  User: $TEST_DB_USER"
echo ""

# Step 1: Setup test database
echo "Step 1: Setting up test database"
echo "→ Checking PostgreSQL connection..."
if ! psql_exec -q -d postgres -c "SELECT 1" >/dev/null 2>&1; then
    echo "✗ FAILED - Cannot connect to PostgreSQL"
    echo ""
    echo "Please check:"
    echo "  1. PostgreSQL is running: pg_isready -h $TEST_DB_HOST -p $TEST_DB_PORT"
    echo "  2. Credentials are correct in .env.test"
    echo "  3. Main database user '$TEST_DB_USER' exists"
    echo "  4. If psql is not on the host, a Postgres container is running (or set PG_CONTAINER)"
    exit 1
fi
echo "✓ PostgreSQL connection verified"

# Drop and recreate the test database and its roles for clean state
echo "→ Recreating test database and roles..."
if ! psql_exec -q -v ON_ERROR_STOP=1 -d postgres <<SQL
DROP DATABASE IF EXISTS $TEST_DB_NAME WITH (FORCE);
DROP ROLE IF EXISTS $OWNER_ROLE;
DROP ROLE IF EXISTS $APP_ROLE;
CREATE ROLE $OWNER_ROLE LOGIN PASSWORD '$OWNER_PASSWORD';
CREATE ROLE $APP_ROLE LOGIN PASSWORD '$APP_PASSWORD';
CREATE DATABASE $TEST_DB_NAME OWNER $OWNER_ROLE;
SQL
then
    echo "✗ FAILED - Could not create test database"
    exit 1
fi
echo "✓ Test database created"
echo ""

# Step 2: Generate RSA keys if needed
echo "Step 2: Checking RSA keys"
bash scripts/gen_keys.sh
echo ""

# Step 3: Create the tables as the owner, then grant the app role its data
# privileges, as deployments/compose/db/postgres/README.md describes.
echo "Step 3: Applying schema.sql as $OWNER_ROLE"
if ! PSQL_USER="$OWNER_ROLE" PSQL_PASSWORD="$OWNER_PASSWORD" \
    psql_exec -q -v ON_ERROR_STOP=1 -d "$TEST_DB_NAME" -f - < "$SCHEMA_SQL" >/dev/null; then
    echo "✗ FAILED - Could not apply $SCHEMA_SQL"
    echo "Full log: $LOG_FILE"
    exit 1
fi
if ! PSQL_USER="$OWNER_ROLE" PSQL_PASSWORD="$OWNER_PASSWORD" psql_exec -q -v ON_ERROR_STOP=1 -d "$TEST_DB_NAME" <<SQL
GRANT USAGE ON SCHEMA public TO $APP_ROLE;
GRANT SELECT, INSERT, UPDATE, DELETE, TRUNCATE ON ALL TABLES IN SCHEMA public TO $APP_ROLE;
SQL
then
    echo "✗ FAILED - Could not grant $APP_ROLE its privileges"
    exit 1
fi
# Test-only modules create their tables through the admin connection
# (TEST_DB_ADMIN_*); the app role may use those too. The admin also needs
# CREATE on the schema the owner holds.
if ! psql_exec -q -v ON_ERROR_STOP=1 -d "$TEST_DB_NAME" <<SQL
GRANT CREATE ON SCHEMA public TO $TEST_DB_USER;
ALTER DEFAULT PRIVILEGES FOR ROLE $TEST_DB_USER IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE, TRUNCATE ON TABLES TO $APP_ROLE;
SQL
then
    echo "✗ FAILED - Could not set default privileges"
    exit 1
fi
echo "✓ Schema applied"
echo ""

# .env.test intentionally omits JWT_SIGNING_PRIVATE_KEY_PATH/JWT_SIGNING_PUBLIC_KEYS_CONFIG
# and falls back to config_loader.go's relative defaults ("keys/private.pem", etc.), which
# only resolve from the repo root. `go test ./...` runs each package's test binary with its
# OWN directory as the working directory (not $PROJECT_ROOT), so any package other than the
# repo root — e.g. ./tests — would fail to find the keys at all. Force absolute paths so every
# package resolves the same real key files regardless of which directory its binary runs from.
export JWT_SIGNING_PRIVATE_KEY_PATH="$PROJECT_ROOT/keys/private.pem"
export JWT_SIGNING_PUBLIC_KEYS_CONFIG="$PROJECT_ROOT/keys/public-keys-config.json"
# The server's login is the app role; tests that create scratch databases or
# test-only tables connect as the admin. Set in the environment, these win
# over .env.test.
export TEST_DB_ADMIN_USER="$TEST_DB_USER"
export TEST_DB_ADMIN_PASSWORD="$TEST_DB_PASSWORD"
export DB_USER="$APP_ROLE"
export DB_PASSWORD="$APP_PASSWORD"

# Step 4: Run tests
echo "Step 4: Running tests"
echo "========================================"
echo ""

# Record start time
start_time=$SECONDS

# Run tests (output already tee'd to log file via exec above)
# -tags=integration includes the database-backed test files.
# One package at a time: the ClickHouse tests share one database.
COVERAGE_OUT="${COVERAGE_OUT:-$PROJECT_ROOT/localdata/coverage-integration.out}"
set +e
go test -v --race -p 1 -count=1 -tags=integration \
    -covermode=atomic \
    -coverpkg=./... \
    -coverprofile="$COVERAGE_OUT" \
    ./...
testExitCode=$?
set -e

elapsed=$(( SECONDS - start_time ))
echo ""
echo "========================================"
echo "Test completed in ${elapsed}s"
echo "========================================"
echo ""

if [ $testExitCode -ne 0 ]; then
    echo "✗ FAILED"
    echo "Full log: $LOG_FILE"
    exit ${testExitCode}
fi

echo "✓ PASSED - Summary:"
echo "========================================"
grep -E "(^ok|^FAIL|^---)" "$LOG_FILE" | tail -20
echo "========================================"
echo ""
echo "Full log: $LOG_FILE"
echo ""
