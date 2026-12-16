#!/bin/bash
# Provisions the SQL Server integration-test database the way
# deployments/compose/db/sqlserver/README.md tells an operator to: a database
# with row versioning on, an owner user that applies schema.sql, and an app
# user that may only read and write data.
#
# Usage: sqlserver_provision.sh SCHEMA_SQL
# Reads TEST_DB_HOST, TEST_DB_PORT, TEST_DB_NAME, TEST_DB_USER and
# TEST_DB_PASSWORD (the admin login), OWNER_USER, OWNER_PASSWORD, APP_USER and
# APP_PASSWORD. sqlcmd runs inside $MSSQL_CONTAINER (a
# mcr.microsoft.com/mssql/server container) when it is set, else on the host.

set -euo pipefail

SCHEMA_SQL="$1"

# sqlcmd_exec USER PASSWORD DATABASE [sqlcmd args...] runs sqlcmd, stopping at the first error.
sqlcmd_exec() {
    local user="$1" password="$2" database="$3"
    shift 3
    if [ -n "${MSSQL_CONTAINER:-}" ]; then
        docker exec -i "$MSSQL_CONTAINER" /opt/mssql-tools18/bin/sqlcmd \
            -S localhost -U "$user" -P "$password" -d "$database" -C -b -I "$@"
        return
    fi
    if ! command -v sqlcmd >/dev/null 2>&1; then
        echo "✗ FAILED - set MSSQL_CONTAINER to a SQL Server container, or install sqlcmd." >&2
        return 127
    fi
    sqlcmd -S "${TEST_DB_HOST},${TEST_DB_PORT}" -U "$user" -P "$password" -d "$database" -C -b -I "$@"
}

echo "→ Recreating $TEST_DB_NAME and its users..."
sqlcmd_exec "$TEST_DB_USER" "$TEST_DB_PASSWORD" master <<SQL
IF DB_ID(N'$TEST_DB_NAME') IS NOT NULL
BEGIN
    ALTER DATABASE [$TEST_DB_NAME] SET SINGLE_USER WITH ROLLBACK IMMEDIATE;
    DROP DATABASE [$TEST_DB_NAME];
END;
CREATE DATABASE [$TEST_DB_NAME];
ALTER DATABASE [$TEST_DB_NAME] SET READ_COMMITTED_SNAPSHOT ON WITH ROLLBACK IMMEDIATE;
ALTER DATABASE [$TEST_DB_NAME] SET ALLOW_SNAPSHOT_ISOLATION ON;
IF SUSER_ID(N'$OWNER_USER') IS NOT NULL DROP LOGIN [$OWNER_USER];
IF SUSER_ID(N'$APP_USER') IS NOT NULL DROP LOGIN [$APP_USER];
CREATE LOGIN [$OWNER_USER] WITH PASSWORD = N'$OWNER_PASSWORD', CHECK_POLICY = OFF;
CREATE LOGIN [$APP_USER] WITH PASSWORD = N'$APP_PASSWORD', CHECK_POLICY = OFF;
SQL
sqlcmd_exec "$TEST_DB_USER" "$TEST_DB_PASSWORD" "$TEST_DB_NAME" <<SQL
CREATE USER [$OWNER_USER] FOR LOGIN [$OWNER_USER];
ALTER ROLE db_ddladmin ADD MEMBER [$OWNER_USER];
GRANT INSERT ON SCHEMA::dbo TO [$OWNER_USER];
CREATE USER [$APP_USER] FOR LOGIN [$APP_USER];
SQL

echo "→ Applying $SCHEMA_SQL as $OWNER_USER..."
sqlcmd_exec "$OWNER_USER" "$OWNER_PASSWORD" "$TEST_DB_NAME" < "$SCHEMA_SQL" >/dev/null

echo "→ Granting $APP_USER its data privileges..."
sqlcmd_exec "$TEST_DB_USER" "$TEST_DB_PASSWORD" "$TEST_DB_NAME" <<SQL
GRANT SELECT, INSERT, UPDATE, DELETE ON SCHEMA::dbo TO [$APP_USER];
SQL
echo "✓ $TEST_DB_NAME provisioned"
