# SQL Server schema

Agent Manager supports SQL Server 2025, and SQL Server 2022 as the oldest version. It never creates or changes tables there: you create them from [`schema.sql`](schema.sql), and Agent Manager connects with a login that only reads and writes data. At startup it checks the database settings below and that the database matches its build, and refuses to start if they don't.

`schema.sql` is generated from Agent Manager's migrations. Don't edit it.

## Create the database

1. Create the database and turn on row versioning. Agent Manager needs both settings, and refuses to start without them:

   ```sql
   CREATE DATABASE agent_manager;
   ALTER DATABASE agent_manager SET READ_COMMITTED_SNAPSHOT ON WITH ROLLBACK IMMEDIATE;
   ALTER DATABASE agent_manager SET ALLOW_SNAPSHOT_ISOLATION ON;
   ```

   `READ_COMMITTED_SNAPSHOT` lets readers see the last committed version of a row instead of waiting for writers; without it, Agent Manager's concurrent writes can block and deadlock. `ALLOW_SNAPSHOT_ISOLATION` is needed for the reads that must see one consistent snapshot.

   The database's default collation doesn't matter: every text column in `schema.sql` sets its own case-sensitive collation.

2. Create the user that applies the schema. It creates the tables, and inserts their seed rows and the record of the migrations it applied:

   ```sql
   CREATE LOGIN amp_owner WITH PASSWORD = '...';
   USE agent_manager;
   CREATE USER amp_owner FOR LOGIN amp_owner;
   ALTER ROLE db_ddladmin ADD MEMBER amp_owner;
   GRANT INSERT ON SCHEMA::dbo TO amp_owner;
   ```

   Tables a `db_ddladmin` member creates belong to the schema's owner (`dbo`), so creating them doesn't let it insert rows: the `INSERT` grant does.

3. Apply `schema.sql` as that user, to the empty database:

   ```bash
   sqlcmd -S <host>,1433 -d agent_manager -U amp_owner -b -I -i schema.sql
   ```

   The file is one transaction. If it fails, nothing is left behind and you can run it again. It fails on a database that already has the tables. `-b` makes `sqlcmd` stop and exit non-zero on the first error, and `-I` turns on quoted identifiers.

4. Give Agent Manager's login its privileges (below). The user that applied the file has only `INSERT` on the tables, so it needs them too if Agent Manager uses it.

## Agent Manager's login

Agent Manager needs these privileges, and no others:

- `SELECT, INSERT, UPDATE, DELETE` on the schema the tables are in.

The recommended setup is a separate owner: a DBA applies the file, and Agent Manager's login gets only the privileges above. For example, with tables in `dbo`:

```sql
CREATE LOGIN amp_app WITH PASSWORD = '...';
USE agent_manager;
CREATE USER amp_app FOR LOGIN amp_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON SCHEMA::dbo TO amp_app;
```

Don't add Agent Manager's user to `db_owner`, `db_ddladmin` or any role that can create or change tables. Check that it can't (the result must be `0`):

```sql
EXECUTE AS USER = 'amp_app';
SELECT HAS_PERMS_BY_NAME(DB_NAME(), 'DATABASE', 'CREATE TABLE');
REVERT;
```

For a development database you can instead apply `schema.sql` with Agent Manager's own login. It still needs the grants above: tables a `db_ddladmin` member creates belong to `dbo`, so creating them gives it no `SELECT`, `UPDATE` or `DELETE` on them. That login can change the schema, so don't use it in production.

Tables are created unqualified, in the default schema of the user that applies `schema.sql` (`dbo` unless set otherwise). Agent Manager finds them through its own user's default schema, so both must be the same. To use another schema, create it and set it for both users, for example `ALTER USER amp_app WITH DEFAULT_SCHEMA = amp`, and grant on that schema instead of `dbo`.

## Configure Agent Manager

Set the `db:` block in `amp.yaml` (or the matching `DB_*` environment variables):

```yaml
db:
  driver: sqlserver         # required: a bare host means PostgreSQL
  host: db.example.internal
  port: 1433
  name: agent_manager
  user: amp_app
  password: "${file:/run/secrets/amp-db-password}"
  ssl_mode: verify-full
  ssl_root_cert: /etc/amp/db-ca.pem
```

`driver`, `host`, `name`, `user` and `password` are required. `port` defaults to 1433. The configuration reference lists the pool and timeout settings.

`ssl_mode` sets how the connection is encrypted:

| `ssl_mode` | Connection |
|---|---|
| (empty) | The driver's default: the login is encrypted, the rest only if the server requires it. |
| `disable` | Not encrypted. |
| `require` | Encrypted, without checking the server's certificate. |
| `verify-full` | Encrypted, and the server's certificate and host name are checked. Recommended. |
| `strict` | TDS 8.0 strict encryption, with certificate and host name checks. |

`ssl_root_cert` is the CA certificate (PEM) that signed the server's certificate, when the system trust store doesn't have it.

A `${file:...}` path is read inside the container, so the file must exist there. With Docker Compose, mount it read-only into both services that read `amp.yaml`, `amp-init` and `amp-api`, as the [PostgreSQL guide](../postgres/README.md#configure-agent-manager) shows.

## Upgrades

A release that changes the schema says in its release notes what to apply to an existing database. Apply it before starting the new version: Agent Manager refuses to start against a database whose schema doesn't match its build.
