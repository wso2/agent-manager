# PostgreSQL schema

Agent Manager uses SQLite by default and creates its tables itself. On PostgreSQL it never creates or changes tables: you create them from [`schema.sql`](schema.sql), and Agent Manager connects with a login that only reads and writes data. At startup it checks that the database matches its build, and refuses to start if it doesn't.

`schema.sql` is generated from Agent Manager's migrations. Don't edit it.

## Create the database

1. Create the database, and the role that will own the tables.
2. Apply `schema.sql` as that role, to the empty database:

   ```bash
   psql "host=<host> port=5432 dbname=agent_manager user=<owner>" -v ON_ERROR_STOP=1 -f schema.sql
   ```

   The file is one transaction. If it fails, nothing is left behind and you can run it again. It fails on a database that already has the tables.

3. Give Agent Manager's login its privileges (below), unless it is the role that applied the file.

## Agent Manager's login

Agent Manager needs these privileges, and no others:

- `USAGE` on the schema the tables are in.
- `SELECT, INSERT, UPDATE, DELETE, TRUNCATE` on those tables. `TRUNCATE` is used by `amp module uninstall --purge`.

You can apply `schema.sql` with Agent Manager's own login, and then no grants are needed. The recommended setup is a separate owner: a DBA applies the file, and Agent Manager's login gets only the privileges above. For example, with tables in `public`:

```sql
GRANT USAGE ON SCHEMA public TO amp_app;
GRANT SELECT, INSERT, UPDATE, DELETE, TRUNCATE ON ALL TABLES IN SCHEMA public TO amp_app;
```

Tables are created unqualified, in the first schema of the applying role's `search_path` (`public` by default). Agent Manager finds them through its own login's `search_path`, so both must resolve to the same schema. To use another schema, set it for both roles, for example `ALTER ROLE amp_app SET search_path = amp`.

## Configure Agent Manager

Set the `db:` block in `amp.yaml` (or the matching `DB_*` environment variables):

```yaml
db:
  driver: postgres          # implied when db.host is set
  host: db.example.internal
  port: 5432
  name: agent_manager
  user: amp_app
  password: "${file:/run/secrets/amp-db-password}"
  ssl_mode: verify-full
  ssl_root_cert: /etc/amp/db-ca.pem   # or "system"
```

`host`, `name`, `user` and `password` are required. The configuration reference lists the pool and timeout settings.

## Upgrades

A release that changes the schema says in its release notes what to apply to an existing database. Apply it before starting the new version: Agent Manager refuses to start against a database whose schema doesn't match its build.
