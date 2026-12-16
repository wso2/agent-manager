# Traces

The observability module stores your agents' traces and shows them in the console. It is split the way the AI Gateway is: Agent Manager keeps only the control part, and everything that touches span content runs outside it, in the observability data plane.

- **The control part**, in `amp-api`: it tells agents where to send spans, and the console and amctl where to read them (`GET /api/v1/observability/setup`), asks the data plane for span keys ([Span keys](#span-keys)), tells it of a deleted agent over [the channel](#the-channel-to-amp-api), and holds the evaluation settings ([Evaluation settings](#evaluation-settings)). It never opens the trace store, holds none of its passwords and signs no span key.
- **The data plane**, from the `amp-observability` image and the OTel collector's:
  - the **OTel collector** receives spans over OTLP/HTTP, checks each span key itself against observability-query's public keys and writes the spans to the trace store;
  - **observability-query** signs agents' span keys and serves their public keys to the collector, serves traces to signed-in users, whose tokens it checks itself, deletes a deleted agent's spans and reports the store's health;
  - `amp-observability init` writes each container's files, and `amp-observability migrate` applies the trace store's schema.

Each organization's spans go to one data plane: the install's **shared plane**, which serves every organization with no plane of its own, or a plane the organization connected or joined ([An organization's own plane](#an-organizations-own-plane)). An install may have no shared plane.

The trace store is ClickHouse. There are two ways to run it:

- **The bundled ClickHouse**, the default: one ClickHouse in the stack, so traces work on a first run. It keeps its data in a Docker volume you back up yourself.
- **Your own ClickHouse**: the data plane reads and writes a ClickHouse you run and back up ([Your own ClickHouse](#your-own-clickhouse)).

## Start it

Name the module in `COMPOSE_PROFILES` in `deployments/compose/.env`, and start the stack as usual:

```bash
COMPOSE_PROFILES=observability   # in .env, with any other optional modules, comma-separated
```

```bash
docker compose up -d --wait      # from the release bundle's folder (<dist>-<version>/)
make up                          # from a source checkout; make dev-up works the same
```

The `observability` profile starts the data plane and the bundled ClickHouse, and turns the observability module on in `amp-api` (its `AMP_MODULES` is `ai-gateway,observability`). The data plane's settings are in [`observability.yaml`](../../deployments/compose/observability.yaml); the module's own, where agents send spans and where traces are read, are in `amp.yaml`. From a source checkout, `COMPOSE_PROFILES=observability make up` works without editing `.env`.

| Service | What it does |
|---|---|
| `observability-init` | Runs `amp-observability init`: writes each reader's passwords, settings and files into a volume only that reader mounts, then exits |
| `observability-migrate` | Applies the trace schema as the migrator login, then exits |
| `observability-credential` | Mints observability-query's workload credential into a volume only observability-query reads, then exits; a credential already there is kept while `amp-api` still holds it, and replaced when it doesn't (after a database reset, for example) |
| `observability-query` | Serves traces to signed-in users on `http://localhost:9098` (`AMP_QUERY_PORT`, on `127.0.0.1` only), signs agents' span keys with a private key it keeps in its own volume, `observability-signing`, and serves their public keys to the collector |
| `otel-collector` | Receives spans over OTLP/HTTP on `http://localhost:4318` (`AMP_OTLP_PORT`, on `127.0.0.1` only); starts once observability-query is healthy |
| `clickhouse` | The bundled trace store, on internal networks only |

`observability-init` runs on every start and keeps what an earlier run generated, so the passwords stay valid. Running containers keep the files they started with: after changing `observability.yaml`, run `make down` (or `docker compose down`) and start again. The bundled ClickHouse needs Docker Engine 26 or later (it mounts one file of a volume with `subpath`).

`make smoke-observability` checks a running stack; `make smoke-observability KEY_CHECKS=1` also checks span keys and user tokens with `amp-api` down, and a rotation of `amp-api`'s signing key, which signs user tokens (about 3 minutes; it stops and recreates `amp-api`). With your own ClickHouse, `STORE_CONTAINER=<its container>` lets it count spans there with `clickhouse-client` as that container's default user; otherwise it skips those checks.

## Your own ClickHouse

The release bundle runs the bundled ClickHouse unless you turn it off. To use your own, use an `https://` URL: TLS is verified for https URLs; an http store URL sends data unencrypted, so use http only on a private network, such as the bundled ClickHouse's. `init`, `migrate` and observability-query each log a warning when the store's URL is http. From the bundle's folder:

1. Name your ClickHouse in `observability.yaml`, and leave the bundled one out in `.env`:

   ```yaml
   # observability.yaml
   clickhouse.url: https://clickhouse.example.com:8443
   ```

   ```bash
   # .env
   COMPOSE_PROFILES=observability
   BUNDLED_CLICKHOUSE=0
   ```

   `clickhouse.database` (`otel` unless set) and `clickhouse.ttl-days` (30 unless set) go in `observability.yaml` too. No password goes in either file: `observability-init` generates the store's.

2. Start `amp-api`. The profile turns the module on, and `amp.yaml` already carries its settings:

   ```bash
   docker compose up -d --wait amp-api
   ```

3. Print the setup SQL and apply it once as your ClickHouse's admin. It creates the reader's settings profile, the four logins with their password hashes (no password is in it), their hosts and their grants on the database. It is safe to rerun, but it re-creates the logins, so a running stack may have a few reads or writes refused while it runs. A ClickHouse cluster needs replicated access storage, or the SQL applied on every node:

   ```bash
   docker compose run --rm observability-init
   docker compose run --rm --entrypoint cat observability-init /out/store/setup.sql > observability-setup.sql
   clickhouse-client --host clickhouse.example.com --secure --user <admin> --ask-password --multiquery < observability-setup.sql
   ```

   From a source checkout, `make observability-store-setup` prints it.

4. Start it, the same way every time:

   ```bash
   docker compose up -d --wait
   ```

Each password is generated once and kept in its reader's volume, so the SQL stays valid across restarts. Print and apply the SQL again (step 3) before restarting when a password file was deleted, since a new one is generated, and after changing `clickhouse.database`, since the SQL grants on that database. Then redo any `HOST` edits (below): the printed SQL resets them.

Each login logs in only from loopback or a private network (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`). A ClickHouse on another network may see the stack's public address instead (behind NAT, for example) and refuse every login. Then change the `HOST` list of each `CREATE USER` in your copy of the SQL to the address it sees, such as `HOST IP '203.0.113.7'`, before applying it. The printed SQL uses `OR REPLACE`, so applying it again resets the hosts: keep your edited copy and apply that instead.

The collector, `observability-migrate` and `observability-query` reach your ClickHouse through networks of their own with a route out. The collector shares no network with `amp-api`; observability-query shares one internal network with `amp-api` alone, and none with ThunderID.

### Hybrid mode

In hybrid mode the data plane runs apart from Agent Manager, on a machine of its own, from a folder of its own: [`observability/`](../../deployments/compose/observability) in the bundle's folder, with its own `docker-compose.yml` and `.env`, on your own ClickHouse. It reads the same `observability.yaml`, one folder up: on the data plane's machine, copy the `observability` folder and `observability.yaml` beside it, as they are in the bundle. It opens both connections between the two: [the channel](#the-channel-to-amp-api), one WebSocket to `amp-api`'s internal port with a credential, which carries its work, such as span key requests, and, with file login, the downloads of Agent Manager's public keys, which check users' tokens. `amp-api` never calls the data plane.

On Agent Manager's machine, from the bundle's folder:

1. Serve Agent Manager over HTTPS at the host name the data plane reaches it at (`query.core-host` in step 5), on both of `amp-api`'s ports:

   - Its public port: put HTTPS on port 443 in front of `AMP_API_PORT` (9000), and set `server.public_url` in `amp.yaml` and `THUNDER_CORS_ORIGINS` in `.env` to `https://<host>`, as behind any reverse proxy ([Modules and bundled workloads](../../deployments/compose/README.md#modules-and-bundled-workloads)). The data plane downloads Agent Manager's public keys from there, and the console there reads traces.
   - Its internal port, 9243: a CA-signed certificate that names the host, `cert.pem`, with any intermediates, and its key in `key.pem`, in `amp-api`'s `INTERNAL_SERVER_CERT_DIR`. In the Compose stack that folder is `/var/lib/agent-manager/certs`, in the `amp-data` volume. `amp-api` reads the two files when it starts, and makes its own certificate, self-signed for `localhost`, only when it can't load them ([TLS to amp-api's internal port](#tls-to-amp-apis-internal-port)).

2. Turn the module on without its containers: leave `observability` out of `COMPOSE_PROFILES` in `.env`, and add

   ```bash
   AMP_MODULES=ai-gateway,observability
   ```

   which replaces the list the profiles give `amp-api`. In `amp.yaml`, set the observability entry's `otlp-endpoint` and `query-url` to the collector's and observability-query's addresses as agents and browsers reach them, and `gateway-otlp-endpoint` to the collector's gateway port as AI gateways reach it:

   ```yaml
   - name: observability
     config:
       otlp-endpoint: https://otel.example.com
       query-url: https://traces.example.com
       gateway-otlp-endpoint: https://gateway-otel.example.com:4319
   ```

3. Start:

   ```bash
   docker compose --profile observability rm -sf observability-query otel-collector clickhouse
   docker compose up -d --wait
   docker compose restart amp-api
   ```

   The first line stops a one-machine data plane that is running: a plain `up` leaves it running beside the new one, with a credential `amp-api` still accepts, since Compose stops no service of a profile that is off ([Turn it off](#turn-it-off)). It names the data plane's services alone, since the gateway controller keeps budget spend in memory and counts from zero when it restarts ([Spend and restarts](../../deployments/compose/README.md#spend-and-restarts)). `amp-api` reads the certificate and `amp.yaml` only when it starts, so the last line restarts it. `query-url` must be https unless its host is this machine (`localhost`, a name ending in `.localhost`, or a loopback address), since browsers and amctl send the user's sign-in token to it: with plain http to another host, `amp-api` does not start, and logs `failed to start the modules` with `MODULE_OBSERVABILITY_QUERY_URL` as the reason.

4. Make observability-query's credential. It is printed once, and `amp-api` keeps only its hash:

   ```bash
   docker compose exec amp-api amp module credential observability observability-query
   ```

   The credential is the line after the one ending `it is shown only once:`; the lines around it are `amp-api`'s logs.

On the data plane's machine, from the bundle's `observability` folder:

5. Edit `../observability.yaml`. Set two keys:

   ```yaml
   clickhouse.url: https://clickhouse.example.com:8443
   query.core-host: amp.example.com
   ```

   - `clickhouse.url` is your ClickHouse, https as in [Your own ClickHouse](#your-own-clickhouse).
   - `query.core-host` is Agent Manager's host name alone, with no scheme, port or path. It stands for three addresses:

     | Key | With `query.core-host: amp.example.com` |
     |---|---|
     | `query.channel-url` | `wss://amp.example.com:9243/api/internal/v1/ws/observability/connect`, [the channel](#the-channel-to-amp-api) on `amp-api`'s internal port |
     | `query.keys-url` | `https://amp.example.com/auth/external/jwks.json`, Agent Manager's public keys, used with file login. Whoever answers there decides which user tokens are accepted |
     | `query.allowed-origins` | `https://amp.example.com`, the console's origin |

   - observability-query checks `amp-api`'s internal certificate, the one from step 1: only the one-machine stack's `docker-compose.yml` skips the check.
   - Any of the three keys set in the file wins over `query.core-host`. When the internal port has its own host name, or another port, that is one more line:

     ```yaml
     query.channel-url: wss://amp-internal.example.com:9243/api/internal/v1/ws/observability/connect
     ```

   With an identity provider, set its keys too ([With an identity provider](#with-an-identity-provider)).

6. Copy `.env.example` to `.env` and paste the credential:

   ```bash
   OBSERVABILITY_QUERY_CREDENTIAL=<printed in step 4>
   ```

   It reaches observability-query alone, as a Compose secret; keep `.env` readable by you only.

7. Print the setup SQL and apply it once as your ClickHouse's admin; the notes on rerunning it and on `HOST` in [Your own ClickHouse](#your-own-clickhouse) apply:

   ```bash
   docker compose run --rm observability-setup-sql > observability-setup.sql
   clickhouse-client --host clickhouse.example.com --secure --user <admin> --ask-password --multiquery < observability-setup.sql
   ```

Optional: when a certificate of step 1 is from your company's CA, observability-query has to trust that CA: until then it can't reach `amp-api`, so it signs no span key and answers 503 to every read. Put the CA's PEM file in a folder and name the folder in `.env` as `OBSERVABILITY_CORE_CA_DIR`, such as `./ca`: observability-query trusts it beside the system's CAs, as a standalone AI Gateway does with `GATEWAY_CONTROLPLANE_CA_DIR`.

8. Start:

   ```bash
   docker compose up -d --wait
   ```

9. Put TLS in front of the collector's two ports and observability-query's port, which listen on `127.0.0.1` only, at the addresses `amp.yaml` names in step 2 ([Before exposing the data plane beyond localhost](#before-exposing-the-data-plane-beyond-localhost)).

The folder runs no credential step and no bundled ClickHouse. observability-query's root filesystem is writable there, since Compose gives a secret from `.env` only to such a container; it still runs as user 1000 with no capabilities. After changing `observability.yaml`, run `docker compose down` and `docker compose up -d --wait` in this folder. This folder's collector also publishes its gateway port, 4319 (`AMP_GATEWAY_OTLP_PORT`), on `127.0.0.1` only and without TLS, as it does 4318, so AI gateways on other machines can send it spans ([Gateway spans](#gateway-spans)).

Check it connected, on Agent Manager's machine: in `docker compose exec amp-api amp module health observability`, observability-query's line lists an instance and the report's `channel` line says `connected` ([Health](#health)).

## An organization's own plane

An organization can send its spans to a data plane it runs itself, on its own machine and ClickHouse, from the same `observability` folder as [hybrid mode](#hybrid-mode). Other organizations can join that plane. Each organization is served by one plane:

1. the plane it connected or joined, once that plane has opened its channel;
2. else the shared plane, if the install has one;
3. else none: a span key can't be made (409, which the console shows), gateways get no gateway key and send no spans, and the console hides the trace pages.

`GET /api/v1/observability/setup` says which one: `plane` is `own`, `shared` or `none`, with the plane's addresses for the first two.

**A shared plane or none.** The install has a shared plane when the module's `otlp-endpoint` and `query-url` are both set in `amp.yaml`. The Compose stack sets both, so one machine and hybrid mode keep their shared plane as before. For none, remove the two lines, and `gateway-otlp-endpoint`, from the observability entry in `amp.yaml` and restart `amp-api`. `amp-api` doesn't start with only one of the two, or with `gateway-otlp-endpoint` alone. With no shared plane the module's health stays `ok`, and its `channel` line says `no shared plane`.

**In the console.** Open **Infrastructure**, then **Observability plane**. The page says which plane serves the organization. An admin sees **Connect your own**, which opens the four steps below (download, configure with **Create credential**, start, wait until it shows **Connected**), and **Join a plane another organization runs**. Once the organization is on a plane, the page shows it, with **Add an organization**, **New credential** and **Disconnect** for the owner and **Leave** for a member. With no plane, agents have no **Traces** tab and the **Set up agent** drawer has no trace steps.

**Connect a plane.** An admin of the organization does it; the routes need `observability:plane:manage`, which only Agent Manager Admin has:

1. Connect the plane: `POST /api/v1/observability/plane` with its name and its addresses as agents, AI gateways and browsers reach them, `otlpEndpoint`, `queryUrl` and, optionally, `gatewayOtlpEndpoint`, under the same rules as the module's three settings. The answer holds the plane's credential, shown once; `amp-api` keeps only its hash. An organization connects one plane.
2. On the plane's machine, set up the `observability` folder as in hybrid mode's steps 5 to 9, with that credential as `OBSERVABILITY_QUERY_CREDENTIAL` in `.env`.
3. Start it. When its observability-query first opens its channel, the organization moves onto the plane. Until then the organization stays where it was.

**Share it.** Joining is for organizations that trust each other, such as two of one company: the people who run a plane can read the traces of every organization on it, and they receive its users' sign-in tokens, which browsers send to the plane's read address. The owner makes a join code, `POST /api/v1/observability/plane/join-codes`, once the plane has opened its channel. The code is shown once, works for an hour and once, and a new one ends the last. An admin of another organization joins with it, `POST /api/v1/observability/plane/join`, and that organization moves onto the plane at once. An organization that connected a plane of its own can't join another. A member leaves with `DELETE /api/v1/observability/plane`; the owner removes one with `DELETE /api/v1/observability/plane/organizations/{orgId}`. Either moves the organization back at once.

**Disconnect it.** The owner disconnects with `DELETE /api/v1/observability/plane` once no other organization is on it. That moves the owner back, deletes the plane's waiting messages and revokes its credential, which closes its channel. `POST /api/v1/observability/plane/credential` makes a new credential and revokes the old one.

**What a move changes.** Only where new spans go and where reads go:

- Traces stay on the plane that stored them. The console reads only the plane that serves the organization now.
- Agents need the new plane's endpoint and a span key it signs: get both from the agent's **Configure instrumentation** panel again. A span key the old plane signed keeps working there until it expires.
- The old plane is told to cancel all of the organization's gateway keys. `amp-api` drops them and asks the new plane for new ones, and tells each gateway whose controller accepts it the new address, or that tracing is off when no plane serves the organization. Restart the bundled `gateway-runtime` to pick up its new key.

**On the plane.** A connected plane serves only its organizations. The full copy on its channel lists them, a `plane.orgs` message tells it of each change, and observability-query keeps the list in `query.orgs-file` (`/amp/state/plane-orgs.json`, in the `observability-state` volume), so a restart keeps it. When that file can't be written, it holds the list in memory and logs a warning; after a restart, reads then wait until `amp-api` answers. Each copy of a plane keeps its own list, so `amp-api` sends `plane.orgs` to every connection of the plane. It refuses a user token, a span key request and an agent delete for any other organization: a read answers 403, and every read answers 503 until it has the list. It still takes a gateway key cancel for an organization that left. The shared plane serves every organization.

The keys of a connected plane:

| Key | Made by | Kept | Changed |
|---|---|---|---|
| The plane's credential, which opens its channel | `amp-api`, when the admin connects the plane; shown once | `amp-api` keeps a hash only; the plane keeps it in its folder's `.env`, which only observability-query gets, as a file | A new credential: the old one stops at once, and the next ping closes the channel. Put the new one in `.env` and recreate observability-query. Messages wait meanwhile, and spans and reads go on |
| The plane's signing key, which signs span keys and gateway keys | observability-query, on its first start | In a volume only observability-query mounts. Its public half is at the plane's keys URL, which only its own collector reads | Not changed. A new one ends every key signed before it, so back up the volume |
| A span key or a gateway key | The plane that serves the organization, asked over the channel | With the agent or gateway; nowhere on Agent Manager's side | A new key. After a move each agent and gateway needs a new address and a new key |
| The keys that check users' tokens | Agent Manager's signing key with file login, or the identity provider | The plane downloads the public keys every 5 minutes | As in [Rotating Agent Manager's signing key](#rotating-agent-managers-signing-key) |

| Route | What it does |
|---|---|
| `GET /api/v1/observability/setup` | The plane that serves the caller's organization and its addresses. Any signed-in user |
| `GET /api/v1/observability/plane` | The organization's plane, never its credential: its addresses, whether its channel is open, when it was last seen, who connected it and when, and its newest health report; for the owner also the credential's ID and the organizations on it. 404 with none |
| `POST /api/v1/observability/plane` | Connect a plane; returns its credential once |
| `DELETE /api/v1/observability/plane` | A member leaves; the owner disconnects |
| `POST /api/v1/observability/plane/credential` | The owner makes a new credential; the old one is revoked |
| `POST /api/v1/observability/plane/join-codes` | The owner makes a join code |
| `POST /api/v1/observability/plane/join` | Join a plane with a join code |
| `DELETE /api/v1/observability/plane/organizations/{orgId}` | The owner removes an organization |

All but the first need `observability:plane:manage`. Each change is written to the audit log before it is made, and refused when it can't be; a record holds the credential's ID, never the credential or a join code ([audit actions](../../agent-manager-service/docs/audit-logging.md#action-reference)).

## Data-plane settings

`amp-observability` reads its settings from `MODULE_OBSERVABILITY_<KEY>` or `MODULE_OBSERVABILITY_<KEY>_FILE` (the file's content), which win, and from the YAML file `--config` names. Passwords are set only through `_FILE`, never in the settings file. `init` copies each reader's settings into its folder (`query/settings.yaml`, `migrate/settings.yaml`), without passwords. In the Compose stack, `observability-init` reads [`observability.yaml`](../../deployments/compose/observability.yaml), where you set these keys, and `docker-compose.yml` sets the ones only Compose knows (file owners, where `amp-api` is, its consoles' origins and the skipped check of its self-signed certificate) on its environment.

| Key | Environment | Default | Description |
|---|---|---|---|
| `clickhouse.url` | `MODULE_OBSERVABILITY_CLICKHOUSE_URL` |  | ClickHouse HTTP URL the trace store is at: an http(s) URL with no login, query or fragment. Its certificate is verified for https; http sends the logins' passwords and spans unencrypted, so use it only on a private network. |
| `clickhouse.database` | `MODULE_OBSERVABILITY_CLICKHOUSE_DATABASE` | `otel` | The database the span table is in: letters, digits and underscores. The collector init configures writes to it, and the users file init writes grants on it. |
| `clickhouse.user` | `MODULE_OBSERVABILITY_CLICKHOUSE_USER` |  | The reader login, which observability-query reads traces as; required with url. |
| `clickhouse.password` | `MODULE_OBSERVABILITY_CLICKHOUSE_PASSWORD` |  | The reader login's password. **Secret.** |
| `clickhouse.cleaner-user` | `MODULE_OBSERVABILITY_CLICKHOUSE_CLEANER_USER` |  | The login observability-query deletes a deleted agent's spans as; unset, they are kept until the TTL. |
| `clickhouse.cleaner-password` | `MODULE_OBSERVABILITY_CLICKHOUSE_CLEANER_PASSWORD` |  | The cleaner login's password. **Secret.** |
| `clickhouse.migrator-user` | `MODULE_OBSERVABILITY_CLICKHOUSE_MIGRATOR_USER` |  | The login that applies the schema; used only by `amp-observability migrate`. |
| `clickhouse.migrator-password` | `MODULE_OBSERVABILITY_CLICKHOUSE_MIGRATOR_PASSWORD` |  | The migrator login's password. **Secret.** |
| `clickhouse.ttl-days` | `MODULE_OBSERVABILITY_CLICKHOUSE_TTL_DAYS` | `30` | Days ClickHouse keeps spans; applied by `amp-observability migrate`. A change applies only to spans written or merged after the next migrate. |
| `query.file-owner` | `MODULE_OBSERVABILITY_QUERY_FILE_OWNER` |  | init: uid:gid observability-query's folder and files are given, the user it runs as; unset, they are left as created. |
| `migrate.file-owner` | `MODULE_OBSERVABILITY_MIGRATE_FILE_OWNER` |  | init: uid:gid the schema step's folder and files are given, the user it runs as; unset, they are left as created. |
| `store.file-owner` | `MODULE_OBSERVABILITY_STORE_FILE_OWNER` |  | init: uid:gid the trace store's folder and files are given, the user its image runs as; unset, they are left as created. |
| `collector.file-owner` | `MODULE_OBSERVABILITY_COLLECTOR_FILE_OWNER` |  | init: uid:gid the OTel collector's folder and files are given, the user its image runs as; unset, they are left as created. |
| `collector.keys-url` | `MODULE_OBSERVABILITY_COLLECTOR_KEYS_URL` | `http://observability-query:8080/keys` | init: observability-query's public keys address as the collector reaches it, http or https; the collector checks agent keys and gateway keys against it and keeps the keys for 5 minutes. The default is observability-query's service name in Compose. |
| `query.listen` | `MODULE_OBSERVABILITY_QUERY_LISTEN` | `:8080` | serve: the address observability-query listens on, host:port. |
| `query.core-host` | `MODULE_OBSERVABILITY_QUERY_CORE_HOST` |  | serve: Agent Manager's host name alone, with no scheme, port or path (amp.example.com). A shortcut: where they are unset, with amp.example.com, query.channel-url is wss://amp.example.com:9243/api/internal/v1/ws/observability/connect, query.keys-url is https://amp.example.com/auth/external/jwks.json and query.allowed-origins is https://amp.example.com. |
| `query.allowed-origins` | `MODULE_OBSERVABILITY_QUERY_ALLOWED_ORIGINS` |  | serve: the console origins, comma separated (scheme://host[:port]), that may read traces from a browser; unset, the origin query.core-host stands for when that is set, else no browser may. |
| `query.signing-key-file` | `MODULE_OBSERVABILITY_QUERY_SIGNING_KEY_FILE` | `/amp/signing/signing-key.pem` | serve: observability-query's private key, which signs agents' span keys: made on the first start, mode 0600, and kept. The gateway keys' public halves are kept beside it, in gateway-keys. Its folder must be observability-query's to write and no other container's to read. Back up the folder: a new key makes every span key signed before it fail, and a lost gateway-keys folder every gateway key. A restored backup brings back the gateway keys cancelled since it was made: after restoring it, cancel and remake every gateway key. |
| `query.orgs-file` | `MODULE_OBSERVABILITY_QUERY_ORGS_FILE` | `/amp/state/plane-orgs.json` | serve: the file that keeps the organizations amp-api says this plane serves, so after a restart reads go on before amp-api answers. Its folder must be observability-query's to write; when it can't be written, the list is held in memory only, a warning is logged, and after a restart reads wait for amp-api. |
| `query.keys-url` | `MODULE_OBSERVABILITY_QUERY_KEYS_URL` |  | serve: the core's public keys address, http or https (http://amp-api:8080/auth/external/jwks.json), which checks user tokens with file login; unused with an identity provider. observability-query downloads them every 5 minutes, with no credential, and keeps the last good ones in memory. Use https beyond one machine: whoever answers here decides which user tokens are accepted. |
| `query.key-manager-jwks-url` | `MODULE_OBSERVABILITY_QUERY_KEY_MANAGER_JWKS_URL` |  | serve: the identity provider's public keys address, http or https, as observability-query reaches it. Unset, it is the jwks_uri of the discovery document of the issuer in query.key-manager-issuer; set it when that address can't be reached from here. |
| `query.key-manager-issuer` | `MODULE_OBSERVABILITY_QUERY_KEY_MANAGER_ISSUER` | `amp-file-auth` | serve: the issuers of the user tokens that may read traces, comma separated, as the core's KEY_MANAGER_ISSUER. The default is file login's, whose tokens the core's public keys check. An http or https URL is an identity provider's issuer: its tokens are checked with the keys its discovery document (/.well-known/openid-configuration) names, so file login's issuer must not be one. |
| `query.key-manager-audience` | `MODULE_OBSERVABILITY_QUERY_KEY_MANAGER_AUDIENCE` | `urn:wso2:amp` | serve: the audiences of the user tokens that may read traces, comma separated, as the core's KEY_MANAGER_AUDIENCE; a token needs one of them. The default is file login's. |
| `query.channel-url` | `MODULE_OBSERVABILITY_QUERY_CHANNEL_URL` |  | serve: amp-api's channel address on its internal port, wss only (wss://amp-api:9243/api/internal/v1/ws/observability/connect); observability-query opens one WebSocket there, with its credential in a header, and gets the span keys and gateway keys to sign, the gateway keys to cancel and the agents whose spans to delete, and sends the store's health over it. |
| `query.credential-file` | `MODULE_OBSERVABILITY_QUERY_CREDENTIAL_FILE` |  | serve: the file holding observability-query's workload credential (amp module credential observability observability-query --out), which opens the channel. |
| `query.core-insecure-skip-verify` | `MODULE_OBSERVABILITY_QUERY_CORE_INSECURE_SKIP_VERIFY` | `false` | serve: true or false. true skips checking the core's internal certificate and logs a warning at start: only for a core whose certificate is self-signed, as in the Compose stack. false checks it against the system's trust store and the channel URL's host. |

Only the control part's own settings, `otlp-endpoint`, `query-url` and `gateway-otlp-endpoint`, go in `amp.yaml`, under `config:` in the module's `modules:` entry; the [configuration reference](configuration.md#module-observability) lists them. In the Compose stack the first two follow `AMP_OTLP_PORT` and `AMP_QUERY_PORT` in `.env`, which the overlay passes to `amp-api`, and `gateway-otlp-endpoint` is the collector's port 4319 on the `observability-gateway` network, `http://otel-collector:4319`. The data plane's settings above never go there: `amp-api` doesn't read them.

## Send traces

Agents send spans over **OTLP/HTTP** (protobuf) to `http://localhost:4318/v1/traces`, with their span key as `Authorization: Bearer <agent-key>`. gRPC is not open. The console's **Configure instrumentation** panel on an agent's page shows the endpoint of the plane that serves the organization (from `GET /api/v1/observability/setup`: the module's `otlp-endpoint` setting for the shared plane) and gets the key ([Span keys](#span-keys)).

### Span keys

An agent's span key is signed by observability-query, not by `amp-api`. The console's **Configure instrumentation** panel, `amctl agent create --provisioning external` and the MCP tool `create_external_agent` get one from `amp-api`:

```
POST /api/v1/observability/agents/{agentName}/span-key?project=<project>
{"expires_in": "720h"}
```

- It needs the `agent:token_manage` permission, takes the organization from the caller's token, and answers 404 for an agent not in that organization's project. The body is optional and holds only `expires_in`: 90 days by default, at most 10 years. The answer (`token`, `expires_at`, `issued_at`, `token_type`) is shown once and stored nowhere.
- The observability module writes a key request, a row in `mod_observability_key_requests`, and waits up to 10 seconds. It asks observability-query over [the channel](#the-channel-to-amp-api) with a `key.sign` message. observability-query signs the key and answers with a `key.signed` message that holds it sealed to a one-time public key only the waiting call holds, so the database never holds a key it could read; whichever copy of `amp-api` the answer comes back to, the waiting call opens it. The row and the message are deleted when the key is read or the wait ends, so nothing is left behind: `amp-api` doesn't send a request whose wait has ended, and ignores an answer nobody waits for.
- The key names the agent's organization, project and agent, and the default environment, by name and ID, which stored spans are labelled with; its issuer is `amp-obs-plane`.
- The plane that serves the agent's organization signs it ([An organization's own plane](#an-organizations-own-plane)). With no plane the route answers 409.
- When observability-query doesn't answer in time, such as while it is stopped, the route answers 503, and the console says the data plane didn't answer, with **Try again**. `create_external_agent` and `amctl agent create` each wait 5 seconds and return the agent without a key, with one line on how to get one later. An organization with 20 requests waiting gets 429: try again. With the module off the route answers 501; the console says observability is off, and `create_external_agent` and `amctl` create the agent with no key.
- Keys signed before keep working after observability-query restarts, as long as its signing key is kept. While it is stopped, the collector accepts them only on the public keys it already holds, for at most 5 minutes.

### From your own OpenTelemetry SDK

Set the standard exporter variables:

```bash
export OTEL_EXPORTER_OTLP_ENDPOINT="http://localhost:4318"
export OTEL_EXPORTER_OTLP_PROTOCOL="http/protobuf"
export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer%20<agent-key>"
```

The variable's values are percent-encoded, so the space after `Bearer` is `%20`; a literal space makes some SDKs drop the header. Set the protocol explicitly: some SDKs, such as Python's `opentelemetry-distro`, default to gRPC. Spans following the OpenTelemetry GenAI semantic conventions get the full trace view.

### From amp-instrumentation

```bash
pip install --upgrade amp-instrumentation
export AMP_OTEL_ENDPOINT="http://localhost:4318"
export AMP_AGENT_API_KEY="<agent-key>"
amp-instrument python app.py
```

`amp-instrument` and `init_otel()` both send spans over OTLP/HTTP to `<AMP_OTEL_ENDPOINT>/v1/traces`, with the key as `Authorization: Bearer` and as `x-amp-api-key` (which the cloud gateway reads). See the [amp-instrumentation README](../../libs/amp-instrumentation/README.md) and the [manual instrumentation sample](../../samples/manual-instrumentation-agent/README.md).

### From another container

`localhost:4318` is the host's. An agent in a container joins the collector's network, `<project>_observability-otlp` (`amp_observability-otlp` by default), and sends to `http://otel-collector:4318`. Only the collector is on that network.

```yaml
services:
  my-agent:
    environment:
      OTEL_EXPORTER_OTLP_ENDPOINT: http://otel-collector:4318
      OTEL_EXPORTER_OTLP_PROTOCOL: http/protobuf
    networks: [amp-otlp]
networks:
  amp-otlp:
    name: amp_observability-otlp
    external: true
```

Pass the key from a secret or an env file, not in the Compose file.

## Read traces

Open the agent in the console and choose **Traces**, or run `amctl agent traces <agent>`. Both read from observability-query with the token you got when you signed in. Reading needs `observability:trace:read`, `project:read` and `agent:read`, and the console's agent pages also need `environment:read`.

1. Agent Manager says where to read: `GET /api/v1/observability/setup` returns observability-query's address, `queryUrl`.
2. The project's and the agent's IDs are the `metadata.uid` of `GET /api/v1/projects/<project>` and `GET /api/v1/agents/<agent>?project=<project>`, which need `project:read` and `agent:read`. The console uses the IDs of the project and agent it has loaded, and amctl looks them up.
3. `GET <queryUrl>/traces?projectId=...&agentId=...&startTime=...&endTime=...` with `Authorization: Bearer <token>`, and the other trace routes of observability-query's [API document](../../agent-manager-service/modules/observability/query/api/openapi.yaml). It reads only that project's agent, and only in the token's organization, whatever the request says. The trace list and export take the observer's trace filters (`status`, `minDurationMs`, `minTokens`, `minSpanCount`, `model`, `conversationId`, `tool`, `toolError`, `mcpServer`, `missing`), and the list pages by `pagination.nextCursor`: a cursor works only for the organization, project, agent and filters it was issued for, and any other answers 400. Each trace in the list and export has `models`, `tools`, `failedTools` and `mcpServers`: the names the `model`, `tool`, `toolError` and `mcpServer` filters match, sorted, at most 10 each, and empty lists when it has none. Each span in the span list, a span read and the export has `source`: `gateway` for a span an AI gateway sent through the gateway intake (`amp.span.source = gateway`), else `agent`; the console shows a **Gateway** chip on gateway spans. Gateway spans name only the organization: the span list, a span read and the export also take the organization's gateway spans with the trace's ID, in the same time window, whose parent is a span of the trace or another such gateway span. The trace list, its span counts, token totals and filters read only the agent's spans.

observability-query checks the token itself: its signature, issuer, audience and expiry, and the permission to read traces. A span key and a workload's credential are refused. It never calls `amp-api` to read.

observability-query answers browsers only from the origins in `query.allowed-origins` (on one machine, `THUNDER_CORS_ORIGINS` in `.env`: the console's, as `make up` and `make console` serve it; in hybrid mode, the one `query.core-host` stands for). It takes a token from the `Authorization` header only, never from a cookie, and the console sends it none.

### With an identity provider

With file login there is nothing to set, unless `amp.yaml` changes `file.auth_issuer` or `file.auth_audience`: then set `query.key-manager-issuer` or `query.key-manager-audience` to the same in `observability.yaml`, and restart as below. Keep that issuer a plain name, such as the default `amp-file-auth`: observability-query takes an http or https issuer as an identity provider's and looks for its discovery document. When users sign in with an identity provider (`auth.mode: idp` in `amp.yaml`), give observability-query its issuer and audiences too, in `observability.yaml`, then run `make down` and `make up` (`docker compose down` and `docker compose up -d --wait` from a release bundle). For the bundled ThunderID:

```yaml
query.key-manager-jwks-url: http://host.docker.internal:8080/oauth2/jwks
query.key-manager-issuer: http://thunder.amp.localhost:8080
query.key-manager-audience: urn:wso2:amp,localhost,amp-api-client,amp-console-client,amctl,am-mcp
```

observability-query shares no network with ThunderID, so it reaches ThunderID's published port through this machine, which it knows as `host.docker.internal` on any Docker; with `THUNDER_PORT` set, use that port. With the data plane on another host, set `query.key-manager-jwks-url` to an address of ThunderID's keys that host can reach, over https. These are the audiences `amp-api` accepts from the bundled ThunderID; if you set `IDP_CLIENT_ID` or `AMP_CONSOLE_CLIENT_ID`, put those in place of `amp-api-client` and `amp-console-client`. For another provider, set its issuer and audiences: observability-query finds its public keys as `amp-api` does, from the `jwks_uri` of the issuer's discovery document (`<issuer>/.well-known/openid-configuration`), which must name the same issuer, and reads it again after a download from that address fails. `query.key-manager-jwks-url` is only for a provider whose keys observability-query reaches at another address than the document names, such as the bundled ThunderID, whose issuer name only this machine's browsers resolve; set, the document isn't read. Either way, if `amp.yaml` sets `key.manager_audience` or `idp.audience`, set `query.key-manager-audience` to the audiences `amp-api` then accepts: `key.manager_audience`, or `idp.audience` when that is unset. Use https beyond one machine.

## How the key is checked

- observability-query makes an ECDSA P-256 key pair on its first start and saves the private key at `query.signing-key-file` (`/amp/signing/signing-key.pem`), mode 0600 in a 0700 folder, in the `observability-signing` volume, which no other container mounts, `observability-init` included. The image makes that folder owned by uid 1000, the user Compose runs observability-query as, so a new volume starts with that owner and mode; run it as another user and give the folder to that user. Later starts load it, and refuse a file others may read or its group may change. The private key is never logged, sent or served. The gateway keys' public keys are in the same volume, in `gateway-keys` beside the signing key ([Gateway spans](#gateway-spans)). **Back up that volume**: with a new signing key, every span key signed before it is refused, and each agent needs a new one; without its `gateway-keys` folder, every gateway key is refused. A restored backup brings back the public keys of the gateway keys cancelled since it was made, and the collector accepts those keys again: after restoring it, cancel and remake every gateway key ([Gateway keys](ai-gateway.md#gateway-keys)).
- A plane has one signing key, and every copy of observability-query in it must load the same file: the collector reads `/keys` from whichever copy answers, so a span key signed by a copy with another key gets 401. With Compose there is one copy, and the volume keeps its key. On Kubernetes, make the key once (`openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out signing-key.pem`), keep it in a Secret, and mount that Secret read-only at `/amp/signing` in every copy, with `defaultMode: 0440` and the pod's `fsGroup: 1000`, so the user observability-query runs as can read it. A copy that finds no key in that read-only folder can't make one, so it doesn't start.
- observability-query serves the public key, and each gateway key's, as a JWK Set with no sign-in, at `http://observability-query:8080/keys`, on the internal `observability-keys` network that only it and the collector join; it is never published. While the module is off it serves no key.
- The collector reads that URL (`collector.keys-url`) when it first checks a key, keeps the keys for 5 minutes, and reads it again sooner for a key whose `kid` it doesn't know. It has no other copy: while observability-query is down, the collector refuses every span once its keys are 5 minutes old, until observability-query is back. Nothing a request does makes observability-query or the collector call `amp-api`.
- A key is accepted when one of those public keys verifies its signature (ES256), its issuer is `amp-obs-plane`, and it hasn't expired. The audience isn't checked. Anything else, such as a user token or a key `amp-api` signed, gets 401.
- The span's organization, project, agent and environment come only from the key. The collector deletes those labels (`agent-manager/org-id`, `project-uid`, `agent-uid`, `environment-uid`, `organization`, `project`, `agent`), and those only gateway spans carry (`agent-manager/gateway-id`, `gateway-key-id` and `amp.span.source`), wherever the sender set them, on the resource and on each span, and drops spans whose key names no organization, project or agent. Other `agent-manager/*` attributes, such as `agent-manager/agent-version`, are kept. observability-query scopes reads by `agent-manager/org-id`, `project-uid` and `agent-uid` as stored, so whatever writes spans to the trace store, this collector or a gateway in its place, must set them from the verified key and drop what the sender set.
- The collector never logs request headers and caps a request at 20 MiB.

### Rotating Agent Manager's signing key

With file login, Agent Manager's signing key signs users' tokens, which observability-query checks with the public keys it downloads from `amp-api` (`query.keys-url`) every 5 minutes, and 10 seconds after a failed download, with no credential, keeping the last good ones in memory. The collector doesn't use them. Rotate it in this order, so observability-query always knows the key a token was signed with. The files are in `amp-api`'s `/var/lib/agent-manager/secrets/jwt/`. From `deployments/compose`, with `COMPOSE_PROFILES=observability` in `.env` as in [Start it](#start-it):

1. Add the new key and restart `amp-api`:

   ```bash
   docker compose exec amp-api sh -c 'cd /var/lib/agent-manager/secrets/jwt && umask 077 &&
     openssl genrsa -out private-key-2.pem 2048 && openssl rsa -in private-key-2.pem -pubout -out public-key-2.pem'
   ```

   Add `{"kid": "key-2", "algorithm": "RS256", "publicKeyPath": "public-key-2.pem"}` to `keys` in `public-keys-config.json` there, then `docker compose restart amp-api`.
2. Restart observability-query so it downloads the new key now: `docker compose restart observability-query` (otherwise it does within 5 minutes).
3. Sign new tokens with it: set `jwt.signing_private_key_path: /var/lib/agent-manager/secrets/jwt/private-key-2.pem` and `jwt.signing_active_key_id: key-2` in `amp.yaml`, and restart `amp-api`.
4. When tokens signed by the old key should stop working, remove the old entry from `public-keys-config.json`, restart `amp-api`, then restart observability-query. It refuses them once it has the new list: at once after that restart, or within 5 minutes without it; while its downloads fail, it keeps the old list.

## Gateway spans

When an agent calls its LLM through the AI Gateway, the gateway's policy engine records the call, and those spans show in the agent's trace, under the agent's LLM span, with a **Gateway** chip.

- With the `observability` profile, `gateway-runtime` reads its own settings file, `gateway-runtime.toml`, which `gateway-config` renders with the policy engine's tracing on, and waits up to a minute for its gateway key. With no key by then, it starts with `config.toml`, tracing off, as without the profile, logs that gateway spans are off until it is restarted, and serves LLM calls as usual; once `amp-api` has written the key, a restart of `gateway-runtime` picks it up. The shared `config.toml` keeps tracing off, so the router sends no spans. The policy engine sends its spans over OTLP/gRPC to the collector's port 4319, on the internal `observability-gateway` network, which is never published. Without the profile, `gateway-runtime` reads `config.toml` and sends no spans.
- Each gateway has a gateway key: a token that names the gateway and its organization. The AI Gateway module asks the observability module for it, which queues the request as it does a span key's; observability-query makes a key pair for that key alone, signs the key, throws the private key away and keeps the public key in `gateway-keys` beside its signing key, which it serves at the keys URL with its own. `amp-api` makes the bundled gateway's key shortly after it starts and every 30 seconds, if there is none or it was cancelled, and writes it where `gateway-runtime` reads it at start, as `OTEL_EXPORTER_OTLP_TRACES_HEADERS`. Only `amp-api` and its group can read that file, and `gateway-runtime` joins the group. While observability-query doesn't answer, `amp-api` logs that once and tries again 3 seconds after each try, so on a fresh start the key is written soon after observability-query is up, within the minute `gateway-runtime` waits for it. Cancelling a key queues a cancel that waits until observability-query takes it, also if it is down when you cancel; it then stops serving the public key, and the collector refuses spans sent with that key once its 5 minutes of cached keys run out, while the gateway's other keys keep working; deleting the gateway cancels all of its keys within 30 seconds. After a cancel, wait for `amp-api` to write the new key, within 30 seconds, which it logs as `Made the registered gateway's gateway key` with the key's ID only, and restart `gateway-runtime`: restarted before that, it reads the cancelled key. A gateway key can only send spans.
- Port 4319 accepts only a gateway key, checked against the same keys URL as agent keys: its issuer (`agent-manager-ai-gateway`) and audience (`amp-gateway-spans`) must match, and an agent key is refused; port 4318 refuses a gateway key by its issuer. The collector deletes the identity labels and the gateway mark the gateway sent, sets the organization (`agent-manager/org-id`), the gateway's ID (`agent-manager/gateway-id`) and the key's ID (`agent-manager/gateway-key-id`) from the key, so a stored span records which gateway and which key sent it, and marks the span as the gateway's (`amp.span.source = gateway`). It keeps only the top span of each call (`external_processing.process`), without its events or status message; of its attributes only `route_name`, `api_name`, `api_version`, `api_context`, `operation_path`, `http.response.status_code`, and `terminal.reason` and `terminal.error_id`, which say how the call ended, such as a policy refusing it; and of the sender's resource only its service name and version. No header or body is stored.
- A gateway span names no agent. It joins a trace by the trace ID the agent's call carried: reading a trace also reads the organization's gateway spans with that trace ID in the trace's time window, and keeps one only if its parent is a span of the trace, or another kept gateway span. Calls that carry no trace ID show nowhere. Trace lists, filters and token totals read only the agent's own spans.
- Gateway spans stay until the trace store's TTL removes them, also after their agent is deleted.
- Port 4319 is in every collector's config. The main `docker-compose.yml` lets only the bundled gateway reach it, on the internal `observability-gateway` network, and never publishes it. The data plane on its own, from the `observability` folder, publishes it on `127.0.0.1` only (`AMP_GATEWAY_OTLP_PORT`, 4319 by default), for gateways on other machines. The port has no TLS of its own, and each export carries the gateway key as a bearer token, so put TLS in front of it before a gateway on another machine sends to it, as for 4318; the proxy must pass gRPC (HTTP/2). Such a gateway names that address in its own settings file, `[tracing] endpoint = "gateway-otel.example.com:4319"` with `insecure = false` for TLS, and its gateway key in `OTEL_EXPORTER_OTLP_TRACES_HEADERS=Authorization=Bearer <gateway key>` ([Gateway keys](ai-gateway.md#gateway-keys)). A gateway whose controller accepts it needs neither: set `gateway-otlp-endpoint` to that address as gateways reach it, and `amp-api` sends it, with a new gateway key, to each such controller when it connects and when you cancel the key sent to it ([Gateway keys](ai-gateway.md#gateway-keys)); the settings file is then only the fallback. With the observability module off there are no gateway keys, the keys URL serves none, and `gateway-runtime` starts without spans after waiting a minute for its key.
- If the `observability-signing` volume is lost, every gateway key is refused: cancel the bundled gateway's key (`DELETE /gateways/{gatewayID}/span-keys/{keyID}`), wait for `amp-api` to write a new one, and restart `gateway-runtime`; make new keys for your own gateways.

## The channel to amp-api

observability-query keeps one WebSocket open to `amp-api`, the way an AI Gateway controller does. Everything `amp-api` tells the data plane, and everything the data plane tells `amp-api`, goes over it. observability-query makes no timed calls to `amp-api` for work.

1. **Connect.** observability-query opens `query.channel-url` (`GET /api/internal/v1/ws/observability/connect` on `amp-api`'s internal port) with its credential in the `Authorization: Bearer` header, never in the URL. `amp-api` checks the credential before it upgrades the connection: a wrong one, none, another workload's, or a disconnected plane's is answered `401`. The credential says which plane is connecting: the shared plane's observability-query credential, or a connected plane's own. It checks the credential again every 20 seconds while the connection is open, so a revoked credential closes it. Each plane's messages are its own, and each plane has its own sender, so a slow plane holds up no other.
2. **Full copy.** The first message on every connection is a full copy of what the data plane must hold, so a data plane that was away never works from old data. Today the copy holds the organizations the plane serves: all of them for the shared plane. Deletes, key requests and gateway key cancels are single messages.
3. **Messages.** A message has an ID, a kind and a number. `amp-api` writes each message for the data plane into its database, in the transaction of the change it tells of or, as for [a deleted agent](#deleted-agents), when it handles the change's event, and keeps it until the data plane confirms it by ID. The data plane confirms a message only after the work is done.
4. **Away.** While no observability-query is connected, messages wait in the table. When it connects they are sent in order. After a reconnect, every message not yet confirmed is sent again; observability-query remembers the IDs it has handled and confirms a repeat without doing the work twice.
5. **More than one `amp-api`.** Any copy of `amp-api` can write a message. The copy the data plane is connected to reads the table every second and sends it.
6. **Reconnect.** When the connection drops, observability-query opens it again, waiting 2 seconds at first and up to a minute after failures in a row. `amp-api` pings every 20 seconds; observability-query opens a new connection when it hears nothing for 45 seconds.

The message kinds:

| Kind | From | What it says |
|---|---|---|
| `copy` | `amp-api` | The full copy, first on every connection |
| `agent.deleted` | `amp-api` | An agent was deleted: delete its spans |
| `key.sign` | `amp-api` | A call waits for an agent's span key or a gateway key: sign it. Dropped unsent once the call's wait has ended |
| `key.signed` | observability-query | The signed key, sealed to the waiting call |
| `key.cancel` | `amp-api` | Cancel one gateway key, all of a gateway's keys, or all of an organization's when it leaves the plane: stop serving their public keys. Waits until it is confirmed |
| `plane.orgs` | `amp-api` | The organizations a connected plane serves now, after a change, to every connection of the plane. The plane handles it before the next message |
| `health.report` | observability-query | The trace store's health, every 30 seconds |
| `confirm` | either | The message with this ID was handled |

`amp-api` allows a data plane 30 connections a minute and 8 open connections to each `amp-api` copy, refusing the next with `429` before it opens, and refuses a message from the data plane over 64 KiB.

## Evaluation settings

Evaluation scores an agent's traces with evaluators. Its settings are the evaluators, the monitors that use them on an agent, and the judge connection. `amp-api` owns these settings: they are changed only through its API, with its permissions and its audit log, and are kept in its database.

Nothing runs them yet. Running monitors and scoring traces comes with the observability data plane, which will work from a copy of these settings. Until then a monitor only stores whether it is started or stopped, and there are no runs and no scores.

- **Evaluators** (`/api/v1/observability/evaluators`): the built-in evaluators, which are compiled into Agent Manager, and the organization's custom evaluators. A custom evaluator is an LLM judge's prompt (`llm_judge`) or Python code (`code`). While a monitor uses a custom evaluator, it can't be deleted and its settings (`configSchema`) can't change.
- **Monitors** (`/api/v1/observability/agents/<agent>/monitors?project=<project>`): a saved choice of evaluators for one agent, each with its settings. A `future` monitor is for every interval from now on; it is created started, and `POST .../<monitor>/stop` and `.../start` change that. A `past` monitor is for one past time window, within the last 30 days. Deleting an agent deletes its monitors.
- **The judge connection** (`/api/v1/observability/judge-connection`): the address and model the organization's LLM judges call, and the key they send. The key is kept in the module's secret store, and is never returned, logged or written to the audit log. A change without `apiKey` keeps the stored key; when the address moves to another scheme, host or port, the key must be sent again.

| Permission | Allows | Roles that have it |
|---|---|---|
| `observability:evaluator:read` | List and read evaluators | Agent Manager Admin, AI Lead, Developer, Platform Engineer |
| `observability:evaluator:create`, `observability:evaluator:update`, `observability:evaluator:delete` | Create, change and delete custom evaluators | Agent Manager Admin, AI Lead |
| `observability:evaluator:write_code` | Needed as well to create, change or delete a `code` evaluator | Agent Manager Admin |
| `observability:monitor:read`, `observability:monitor:create`, `observability:monitor:update`, `observability:monitor:delete` | List, read, create, change and delete monitors | Agent Manager Admin, AI Lead, Developer, Platform Engineer |
| `observability:monitor:execute` | Start and stop monitors | Agent Manager Admin, AI Lead, Developer, Platform Engineer |
| `observability:judge:manage` | Read and set the judge connection | Agent Manager Admin |

Every change is written to the audit log. A custom evaluator's record has its kind and a hash of its source, never the source; the judge connection's record says whether the key changed, never the key. A change to a custom evaluator or to the judge connection is refused when it can't be recorded.

## Deleted agents

Deleting an agent deletes its monitors in the same transaction, also while the module is off; if that step fails, the module deletes them when it handles `agent.deleted`. It also writes an `agent.deleted` message for the data plane: the core records `agent.deleted` with the delete and redelivers it to the module up to 10 times and drops a delivery still pending or failed after 7 days ([events](modules.md#events)); once written, the message waits for the data plane however long it is away. observability-query gets the message over [the channel](#the-channel-to-amp-api), deletes the agent's spans with the cleaner login and confirms the message; a delete that fails is tried again, after 5 seconds at first and up to every 5 minutes, and stays unconfirmed until it works. While no observability-query is connected, the messages wait. Without a cleaner login, observability-query handles no `agent.deleted` message: the messages wait in `amp-api` until a cleaner login is set, and a deleted agent's spans stay until then or until the TTL removes them.

## Health

`amp module health observability` shows the shared plane. Neither of its workloads, `observability-query` for the shared plane and `observability-plane` for connected planes, is required, so the status stays `ok` while no plane is connected; its `channel` line says whether the shared plane's [channel](#the-channel-to-amp-api) is open: `connected`, or `not connected` with the number of messages that wait, or `no shared plane`. A connected plane's report is kept with that plane and shows on `GET /api/v1/observability/plane`, with whether its channel is open; it never changes the shared plane's health. The collector opens no channel, so it isn't listed as a workload; the detail names it from observability-query's last report by its newest span (`"otel-collector": "newest span 12 s ago"`), says when observability-query last downloaded good the public keys that check user tokens, Agent Manager's with file login or the identity provider's, counting from observability-query's start until the first download (`"keys": "fetched, or observability-query started, 4 s ago"`), or says there is no report yet. Until those keys arrive, reads answer 503. The rest of the detail is that report, sent over the channel every 30 seconds: the store, whether it answered, its newest span of the last day and how long ago the keys were last fetched (`keysFileAgeSeconds`), with a note when the report is stale, when the keys weren't fetched in the last 10 minutes, or when no span arrived for a day. Reports hold aggregates only, never span content or a store's error text.

## TLS to amp-api's internal port

observability-query reaches `amp-api`'s internal port (`9243`) over TLS only, for [the channel](#the-channel-to-amp-api), and refuses a channel URL that is not `wss://`. It checks `amp-api`'s certificate against the system's trust store and the host the channel URL names, unless `query.core-insecure-skip-verify` is `true`.

`amp-api` makes its own internal certificate, self-signed for `localhost`. So on one machine, the stack's `docker-compose.yml` sets `query.core-insecure-skip-verify` to `true` on `observability-init`, and observability-query skips the check, as the AI Gateway does; observability-query logs a warning once at start when it skips it. The traffic stays encrypted, but observability-query can't tell `amp-api` from another server at that address.

If observability-query logs that `amp-api` doesn't accept its credential (after a database reset, for example), rerun the credential step, then restart observability-query: `docker compose up -d observability-credential && docker compose restart observability-query`. Hybrid mode has no credential step: make a new credential on Agent Manager's machine, put it in the folder's `.env`, and run `docker compose up -d --wait --force-recreate observability-query` there.

In [hybrid mode](#hybrid-mode), where the channel leaves the machine, the check is on:

- Put a CA-signed certificate that names the host in observability-query's channel URL (`query.channel-url`, or `query.core-host` when that stands for it) into `amp-api`'s `INTERNAL_SERVER_CERT_DIR` (`cert.pem`, with any intermediates, and its key in `key.pem`), in step 1. With `amp-api`'s own self-signed one, observability-query can't connect and stands by.
- For a certificate from your company's CA, put the CA's PEM file in a folder and name it in the folder's `.env` as `OBSERVABILITY_CORE_CA_DIR`.

## Before exposing the data plane beyond localhost

The collector's two ports and observability-query listen on `127.0.0.1` only. Before agents, gateways or browsers on other machines reach them, put TLS in front of all three, since every request carries a span key, a gateway key or a user token as a bearer token, and rate limit them: the collector caps request size but not request rate, and observability-query has no rate limit. Add the console's origin to `THUNDER_CORS_ORIGINS` in `.env`, which observability-query's allowed origins follow on one machine.

## Accepted gaps

- Expiry is checked with no clock leeway: a 90-day key can be refused up to 30 seconds early when the clocks differ.
- While `amp-api` is down, spans are accepted, also after the collector or observability-query restarts: span keys are checked with observability-query's own public key. No new span key can be made. observability-query keeps the keys that check user tokens in memory only, so after it restarts while `amp-api` is down reads answer 503 until it downloads them; reading needs `amp-api` anyway, since the console and amctl ask it where an agent's traces are.
- While observability-query is down, spans are refused once the collector's keys are 5 minutes old.
- A span key can't be revoked: it works until it expires, or until observability-query's signing key changes, which ends every span key.
- The collector keeps observability-query's public keys for 5 minutes: a key the keys URL stops serving, such as while the module is off, is accepted until then, or until `otel-collector` restarts.
- A user token reads traces until it expires (8 hours with file login), even after the user loses the permission to.
- A deleted agent's key works until it expires; spans it sends after the delete are kept until the TTL removes them, and only someone who may read the organization's traces and knows the agent's ID can read them.
- On one machine, observability-query doesn't check `amp-api`'s internal certificate: the stack's `docker-compose.yml` skips the check, and only hybrid mode makes it ([TLS to amp-api's internal port](#tls-to-amp-apis-internal-port)).
- After an organization moves to another plane, the plane it left keeps its traces and accepts the span keys it signed until they expire. A connected plane stops serving the organization's reads when it hears of the move; the shared plane serves every organization, so it still serves the traces left there to a user of that organization who knows its address. Deleting an agent deletes its spans only on the plane that serves its organization now: a delete queued for the old plane just before the move may be dropped there, and spans on a plane the organization left stay until that plane's TTL removes them.
- After the module is turned off, a running data plane serves reads until `amp-api` has refused observability-query's channel twice in a row, a few seconds after it starts with the module off, and the collector accepts span keys for up to 5 minutes more; while `amp-api` is down or can't be reached, nothing is refused, since only its answer says the module is off.

## The trace store

The store is ClickHouse. Its users are defined in [`store/clickhouse/users.xml`](../../agent-manager-service/modules/observability/store/clickhouse/users.xml) and log in only from loopback or a private network. `amp-observability init` writes a copy for the bundled ClickHouse, and the setup SQL for your own, from that file: both grant on `clickhouse.database` and hold password hashes only. Each login is held by one container: the reader and the cleaner by observability-query, the writer by the collector and the migrator by the schema step.

## Turn it off

Take `observability` out of `COMPOSE_PROFILES` in `.env` and run `make down` and `make up` (from a release bundle, `docker compose --profile observability down`, then `docker compose up -d --wait`): that stops the data plane and turns the module off, since both follow the same list. A plain `docker compose up --remove-orphans` leaves the data plane running, since Compose doesn't count a service of a profile that is off as an orphan. With `AMP_MODULES` in `.env` still listing `observability`, the module stays on with no observability-query connected; its `channel` line says `not connected`, and its messages wait.

Turning the module off makes its operations answer `501 module_disabled` and shows the console's traces pages locked. In the Compose stack, taking it out of `COMPOSE_PROFILES` as above does it; elsewhere, leave it out of `amp.yaml`'s `modules:` list (or `AMP_MODULES`) and restart `amp-api`.

A data plane that keeps running, such as one on another host, refuses: `amp-api` refuses observability-query's channel while the module is off (the channel's address answers `404`, which observability-query logs, since a wrong `query.channel-url` gets the same answer), and after two refusals in a row, a few seconds after `amp-api` starts, observability-query's keys URL serves no key, so the collector answers 401 to every span key once its keys are 5 minutes old, or at once after `docker compose restart otel-collector`, and observability-query answers 503 to every read. Once `amp-api` opens the channel again, which observability-query tries at least every 10 seconds, both serve again with no restart. observability-query refuses the same way while `amp-api` doesn't accept its credential, such as after a database reset. The module's waiting messages and observability-query's credential stay while it is off. Spans stay in ClickHouse until the span TTL (`clickhouse.ttl-days`, 30 days) removes them; `make reset` deletes them with the rest of the stack's data (the bundled ClickHouse's only).
