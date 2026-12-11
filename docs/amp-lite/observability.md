# Traces

The observability module stores your agents' traces and shows them in the console. It is split the way the AI Gateway is: Agent Manager keeps only the control part, and everything that touches span content runs outside it, in the observability data plane.

- **The control part**, in `amp-api`: it tells agents where to send spans and the console where to read them (`GET /api/v1/observability/setup`), mints short-lived read tokens for one agent's traces (`POST /api/v1/observability/read-token`), and queues a deleted agent's span delete. It never opens the trace store and holds none of its passwords.
- **The data plane**, from the `amp-observability` image and two stock images:
  - the **OTel collector** receives spans over OTLP/HTTP, checks each agent key itself and writes the spans to the trace store;
  - **observability-query** serves traces to read tokens, checked against Agent Manager's public keys, deletes a deleted agent's spans and reports the store's health;
  - the **key refresher** copies Agent Manager's public keys into the keys file the collector and observability-query read;
  - `amp-observability init` writes each container's files, and `amp-observability migrate` applies the trace store's schema.

The trace store is ClickHouse. There are two ways to run it:

- **The bundled ClickHouse, for development only**: one ClickHouse on your machine (`make up-observability`). It is not for production.
- **Your own ClickHouse, for real installs**: the data plane reads and writes a ClickHouse you run and back up ([Real installs](#real-installs)).

## Start it (development)

From a source checkout, at the repository root:

```bash
make up-observability       # make up, plus the observability data plane
make dev-up-observability   # make dev-up, plus the same
```

Both add [`docker-compose.observability.yml`](../../deployments/standalone/docker-compose.observability.yml) and the bundled ClickHouse, [`docker-compose.observability-clickhouse.yml`](../../deployments/standalone/docker-compose.observability-clickhouse.yml), in the `observability` profile. They start the stack with the observability module on: `AMP_MODULES` is `ai-gateway,observability` unless `.env` or the environment sets it. One that leaves `observability` out keeps the module off, and a stack whose query credential was never minted then stops at `observability-credential`. When `MODULE_OBSERVABILITY_CLICKHOUSE_URL` is set in `deployments/standalone/.env` or the environment, they leave the bundled ClickHouse out and use that one, as in [Real installs](#real-installs) (step 3); `STORE=own` refuses to start without it, and `STORE=bundled` refuses to start with it.

| Service | What it does |
|---|---|
| `observability-init` | Runs `amp-observability init`: writes each reader's passwords, settings and files into a volume only that reader mounts, then exits |
| `observability-migrate` | Applies the trace schema as the migrator login, then exits |
| `observability-credential` | Mints observability-query's workload credential into a volume only observability-query reads, then exits; a credential already there is kept while `amp-api` still holds it, and replaced when it doesn't (after a database reset, for example) |
| `observability-query` | Serves traces to read tokens on `http://localhost:9098` (`AMP_QUERY_PORT`, on `127.0.0.1` only) |
| `otel-collector` | Receives spans over OTLP/HTTP on `http://localhost:4318` (`AMP_OTLP_PORT`, on `127.0.0.1` only) |
| `key-refresher` | Copies Agent Manager's public keys into the keys file every 5 minutes |
| `clickhouse` | The bundled trace store, on internal networks only |

`observability-init` runs on every start and keeps what an earlier run generated, so the passwords stay valid. Running containers keep the files they started with: after changing a setting, run `make down`, then the command you started with, with the same options (for example `make up-observability STORE=own`). The bundled ClickHouse needs Docker Engine 26 or later (it mounts one file of a volume with `subpath`).

`make smoke-observability` checks a running stack; `make smoke-observability KEY_CHECKS=1` also checks the key refresher (about 9 minutes; it stops and recreates `amp-api`). With your own ClickHouse, `STORE_CONTAINER=<its container>` lets it count spans there with `clickhouse-client` as that container's default user; otherwise it skips those checks.

## Real installs

Run the release bundle against your own ClickHouse. The bundle ships `docker-compose.observability.yml` and the `amp-observability` image reference, but not the bundled ClickHouse. Use an `https://` URL: TLS is verified for https URLs; an http store or keys URL sends data unencrypted, so use http only on a private network, such as the bundled ClickHouse's. `init`, `migrate` and observability-query each log a warning when the store's URL is http, and `init` when the keys URL is. From the bundle's `standalone` folder:

1. Declare the stack once in `.env`:

   ```bash
   MODULE_OBSERVABILITY_CLICKHOUSE_URL=https://clickhouse.example.com:8443
   COMPOSE_FILE=docker-compose.yml:docker-compose.observability.yml
   COMPOSE_PROFILES=observability
   ```

   `MODULE_OBSERVABILITY_CLICKHOUSE_DATABASE` (`otel` unless set) and `MODULE_OBSERVABILITY_CLICKHOUSE_TTL_DAYS` (30 unless set) can go there too. No password goes in `.env`: `observability-init` generates the store's.

2. Start `amp-api`. The overlay turns the module on (`AMP_MODULES` is `ai-gateway,observability` unless `.env` or the environment sets it), and `amp.yaml` already carries its settings:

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

Each password is generated once and kept in its reader's volume, so the SQL stays valid across restarts. Print and apply the SQL again (step 3) before restarting when a password file was deleted, since a new one is generated, and after changing `MODULE_OBSERVABILITY_CLICKHOUSE_DATABASE`, since the SQL grants on that database. Then redo any `HOST` edits (below): the printed SQL resets them.

Each login logs in only from loopback or a private network (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`). A ClickHouse on another network may see the stack's public address instead (behind NAT, for example) and refuse every login. Then change the `HOST` list of each `CREATE USER` in your copy of the SQL to the address it sees, such as `HOST IP '203.0.113.7'`, before applying it. The printed SQL uses `OR REPLACE`, so applying it again resets the hosts: keep your edited copy and apply that instead.

The collector, `observability-migrate` and `observability-query` reach your ClickHouse through networks of their own with a route out. The collector shares no network with `amp-api`; the key refresher and observability-query each share one internal network with `amp-api` alone.

### The data plane on another host

The data plane can run apart from Agent Manager. Give it:

- `query.heartbeat-url`: `amp-api`'s internal port as the data plane reaches it, `https://<amp-host>:9243/api/internal/v1/workloads/heartbeat`;
- `refresher.jwks-url`: `https://<amp-host>/auth/external/jwks.json`, Agent Manager's public keys;
- `query.credential-file`: a credential minted on Agent Manager's side with `amp module credential observability observability-query --out FILE`, copied as a `0600` file owned by observability-query's user;
- a real certificate on `amp-api`'s internal port, one the data plane trusts for `<amp-host>`, with `query.core-insecure-skip-verify` left off ([TLS to amp-api's internal port](#tls-to-amp-apis-internal-port)).

Set `otlp-endpoint` and `query-url` under `config:` in the observability module's entry in `amp.yaml` to the collector's and observability-query's addresses as agents and browsers reach them.

## Data-plane settings

`amp-observability` reads its settings from `MODULE_OBSERVABILITY_<KEY>` or `MODULE_OBSERVABILITY_<KEY>_FILE` (the file's content), which win, and from the YAML file `--config` names. Passwords are set only through `_FILE`, never in the settings file. `init` copies each reader's settings into its folder (`query/settings.yaml`, `migrate/settings.yaml`), without passwords. The Compose overlay sets the ones it needs on `observability-init`, and `query.core-insecure-skip-verify` on observability-query itself; `.env` sets the store's URL, database and TTL.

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
| `collector.file-owner` | `MODULE_OBSERVABILITY_COLLECTOR_FILE_OWNER` |  | init: uid:gid the OTel collector's folder and files and its empty keys folder are given, the user its image and the key refresher run as; unset, they are left as created. |
| `collector.agent-key-issuer` | `MODULE_OBSERVABILITY_COLLECTOR_AGENT_KEY_ISSUER` | `agent-manager-service` | init: the issuer of the agent keys the collector accepts. Must match the core's JWT_SIGNING_ISSUER. |
| `refresher.jwks-url` | `MODULE_OBSERVABILITY_REFRESHER_JWKS_URL` |  | init: the core's public key set (/auth/external/jwks.json) as the key refresher fetches it, every 5 minutes, into the keys file; the collector never fetches keys itself. Required when the store has a collector exporter. Over HTTPS its certificate is verified. |
| `query.listen` | `MODULE_OBSERVABILITY_QUERY_LISTEN` | `:8080` | serve: the address observability-query listens on, host:port. |
| `query.allowed-origins` | `MODULE_OBSERVABILITY_QUERY_ALLOWED_ORIGINS` |  | serve: the console origins, comma separated (scheme://host[:port]), that may read traces from a browser; unset, no browser may. |
| `query.keys-file` | `MODULE_OBSERVABILITY_QUERY_KEYS_FILE` | `/amp/keys/jwks.json` | serve: the keys file the key refresher writes, read-only; read tokens are checked against it alone. |
| `query.heartbeat-url` | `MODULE_OBSERVABILITY_QUERY_HEARTBEAT_URL` |  | serve: the core's workload heartbeat URL on its internal port, https only (https://amp-api:9243/api/internal/v1/workloads/heartbeat); observability-query heartbeats, leases span deletes and reports the store's health there. |
| `query.credential-file` | `MODULE_OBSERVABILITY_QUERY_CREDENTIAL_FILE` |  | serve: the file holding observability-query's workload credential (amp module credential observability observability-query --out). |
| `query.core-insecure-skip-verify` | `MODULE_OBSERVABILITY_QUERY_CORE_INSECURE_SKIP_VERIFY` | `false` | serve: true or false. true skips checking the core's internal certificate and logs a warning at start: only for a core whose certificate is self-signed, as in the Compose stack. false checks it against the system's trust store and the heartbeat URL's host. |

Only the control part's own settings, `otlp-endpoint` and `query-url`, go in `amp.yaml`, under `config:` in the module's `modules:` entry; the [configuration reference](configuration.md#module-observability) lists them. In the Compose stack they follow `AMP_OTLP_PORT` and `AMP_QUERY_PORT` in `.env`, which the overlay passes to `amp-api`. The data plane's settings above never go there: `amp-api` doesn't read them.

## Send traces

Agents send spans over **OTLP/HTTP** (protobuf) to `http://localhost:4318/v1/traces`, with their agent key as `Authorization: Bearer <agent-key>`. gRPC is not open. The console's **Setup Agent** panel on an agent's page shows the endpoint (the module's `otlp-endpoint` setting, from `GET /api/v1/observability/setup`) and generates the key.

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

`localhost:4318` is the host's. An agent in a container joins the collector's network, `<project>_observability-otlp` (`amp-lite_observability-otlp` by default), and sends to `http://otel-collector:4318`. Only the collector is on that network.

```yaml
services:
  my-agent:
    environment:
      OTEL_EXPORTER_OTLP_ENDPOINT: http://otel-collector:4318
      OTEL_EXPORTER_OTLP_PROTOCOL: http/protobuf
    networks: [amp-otlp]
networks:
  amp-otlp:
    name: amp-lite_observability-otlp
    external: true
```

Pass the key from a secret or an env file, not in the Compose file.

## Read traces

Open the agent in the console and choose **Traces**, or run `amctl agent traces <agent>`. Both read from observability-query with a read token:

1. `POST /api/v1/observability/read-token` with `{"project": "...", "agent": "...", "environment": "..."}` (the environment is optional) and the `observability:trace:read` permission returns `{token, expiresAt, queryUrl}`. The names are resolved in the caller's organization, and an unknown one answers 404. Each mint is audited (`observability:read_token:issue`).
2. `GET <queryUrl>/traces?startTime=...&endTime=...` with `Authorization: Bearer <token>`, and the other trace routes of observability-query's [API document](../../agent-manager-service/modules/observability/query/api/openapi.yaml). It reads only the token's organization, project and agent (and environment, when the token names one); a query parameter naming another answers 403. The trace list and export take the observer's trace filters (`status`, `minDurationMs`, `minTokens`, `minSpanCount`, `model`, `conversationId`, `tool`, `toolError`, `mcpServer`, `missing`), and the list pages by `pagination.nextCursor`: a cursor works only with a token for the same organization, project, agent and environment and with the filters it was issued for, and any other answers 400. Each trace in the list and export has `models`, `tools`, `failedTools` and `mcpServers`: the names the `model`, `tool`, `toolError` and `mcpServer` filters match, sorted, at most 10 each, and empty lists when it has none. Each span in the span list, a span read and the export has `source`: `gateway` for a span an AI gateway sent through the gateway intake (`amp.span.source = gateway`), else `agent`; the console shows a **Gateway** chip on gateway spans. Gateway spans name only the organization: the span list, a span read and the export also take the organization's gateway spans with the trace's ID, in the same time window, whose parent is a span of the trace or another such gateway span. The trace list, its span counts, token totals and filters read only the agent's spans.

A read token lasts 15 minutes and is signed by Agent Manager's key. observability-query checks it against the keys file alone: it never calls `amp-api` to read, so reads go on while `amp-api` is down, until the token expires. A sign-in token, an agent key and a workload's heartbeat token are refused. The console keeps read tokens in memory only, one per organization, project, agent and environment, renews each at two-thirds of its lifetime and once more after a 401, and drops them all on sign-out and when the user or organization changes. amctl mints one per command and writes none.

observability-query answers browsers only from the origins in `query.allowed-origins` (in the Compose overlay, the console's, as `make up` and `make console` serve it). It takes a read token from the `Authorization` header only, never from a cookie, and the console sends it none.

## How the key is checked

- `amp-api` publishes Agent Manager's public keys at `/auth/external/jwks.json`. The key refresher fetches them when it starts and then every 5 minutes, as the AI Gateway does, and replaces the keys file only with a key set that holds a key; otherwise it keeps the last file and logs one line. The collector and observability-query reload the file when it changes. Neither fetches keys itself, so no request to them makes them call `amp-api`.
- A key is accepted when one of those public keys verifies its signature (the collector tries each; it doesn't pick one by `kid`), its issuer is exactly `collector.agent-key-issuer` (`agent-manager-service`, which must match the core's `JWT_SIGNING_ISSUER`), and it hasn't expired. The audience isn't checked. Anything else, such as a sign-in token or a read token, gets 401.
- The span's organization, project, agent and environment come only from the key. The collector deletes those labels (`agent-manager/org-id`, `project-uid`, `agent-uid`, `environment-uid`, `organization`, `project`, `agent`) wherever the sender set them, on the resource and on each span, and drops spans whose key names no organization, project or agent. Other `agent-manager/*` attributes, such as `agent-manager/agent-version`, are kept. observability-query scopes reads by `agent-manager/org-id`, `project-uid`, `agent-uid` and `environment-uid` as stored, so whatever writes spans to the trace store, this collector or a gateway in its place, must set them from the verified key and drop what the sender set.
- The collector never logs request headers and caps a request at 20 MiB.

### Rotating the signing key

Do it in this order, so the collector and observability-query always know the key a token was signed with. The files are in `amp-api`'s `/var/lib/agent-manager/secrets/jwt/`. From `deployments/standalone`, with `COMPOSE_FILE` and `COMPOSE_PROFILES` set as in [Real installs](#real-installs):

1. Add the new key and restart `amp-api`:

   ```bash
   docker compose exec amp-api sh -c 'cd /var/lib/agent-manager/secrets/jwt && umask 077 &&
     openssl genrsa -out private-key-2.pem 2048 && openssl rsa -in private-key-2.pem -pubout -out public-key-2.pem'
   ```

   Add `{"kid": "key-2", "algorithm": "RS256", "publicKeyPath": "public-key-2.pem"}` to `keys` in `public-keys-config.json` there, then `docker compose restart amp-api`.
2. Wait 5 minutes for the key refresher, or fetch now with `docker compose restart key-refresher`.
3. Sign new keys with it: set `jwt.signing_private_key_path: /var/lib/agent-manager/secrets/jwt/private-key-2.pem` and `jwt.signing_active_key_id: key-2` in `amp.yaml`, and restart `amp-api`.
4. When keys signed by the old key should stop working (agent keys last 90 days by default), remove the old entry from `public-keys-config.json` and restart `amp-api`. The collector and observability-query refuse them after the key refresher's next fetch, or at once after `docker compose restart key-refresher`.

## Gateway spans

When an agent calls its LLM through the AI Gateway, the gateway's policy engine records the call, and those spans show in the agent's trace, under the agent's LLM span, with a **Gateway** chip.

- With observability on, `gateway-runtime` reads its own settings file, `gateway-runtime.toml`, which `gateway-config` renders with the policy engine's tracing on. The shared `config.toml` keeps tracing off, so the router sends no spans. The policy engine sends its spans over OTLP/gRPC to the collector's port 4319, on the internal `observability-gateway` network, which is never published.
- Each gateway has a gateway key: a token that names the gateway and its organization. The AI Gateway module makes a key pair, signs the key, throws the private key away, and writes the public key to the gateways' keys file (`/amp/gateway-keys/jwks.json`), which the collector reads. `amp-api` makes the bundled gateway's key when it starts, if there is none or it was cancelled, and writes it where `gateway-runtime` reads it at start, as `OTEL_EXPORTER_OTLP_TRACES_HEADERS`. Cancelling a key, or deleting its gateway, takes its public key out of the file, and the collector refuses that gateway's spans from then on. A gateway key can only send spans.
- Port 4319 accepts only a gateway key: its issuer (`agent-manager-ai-gateway`) and audience (`amp-gateway-spans`) must match, and an agent key is refused. The collector deletes the identity labels and the gateway mark the gateway sent, sets the organization from the key, and marks the span as the gateway's (`amp.span.source = gateway`). It keeps only the top span of each call (`external_processing.process`), without its events or status message; of its attributes only the route and API names, the operation path and the status code; and of the sender's resource only its service name and version. No header or body is stored.
- A gateway span names no agent. It joins a trace by the trace ID the agent's call carried: reading a trace also reads the organization's gateway spans with that trace ID in the trace's time window, and keeps one only if its parent is a span of the trace, or another kept gateway span. Calls that carry no trace ID show nowhere. Trace lists, filters and token totals read only the agent's own spans.
- Gateway spans stay until the trace store's TTL removes them, also after their agent is deleted.

## Deleted agents

Deleting an agent queues a delete of its spans in Agent Manager's database: the core records `agent.deleted` with the delete and redelivers it to the module until the delete is queued. observability-query leases queued deletes over its heartbeat session (a lease lasts 2 minutes), deletes the agent's spans with the cleaner login and marks the delete done; one that fails, or whose lease runs out, is leased again, after the deletes not yet tried. While no observability-query is connected, deletes wait in the queue. Without a cleaner login, a deleted agent's spans stay until the TTL removes them.

## Health

`amp module health observability` is degraded while no observability-query is connected. The collector and the key refresher send no heartbeat, so they aren't listed as workloads; the detail names them from observability-query's last report, the collector by its newest span (`"otel-collector": "newest span 12 s ago"`) and the key refresher by the keys file's age (`"key-refresher": "keys file 3 min old"`), or says there is no report yet. The rest of the detail is that report, sent every 30 seconds: the store, whether it answered, its newest span of the last day and how old the keys file is, with a note when the report or the keys file is stale, or when no span arrived for a day. Reports hold aggregates only, never span content or a store's error text.

## TLS to amp-api's internal port

observability-query reaches `amp-api`'s internal port (`9243`) over HTTPS only, for its heartbeats, delete leases and reports, and refuses an `http://` heartbeat URL. It checks `amp-api`'s certificate against the system's trust store and the host the heartbeat URL names, unless `query.core-insecure-skip-verify` is `true`.

`amp-api` makes its own internal certificate, self-signed for `localhost`. So the Compose overlay sets `MODULE_OBSERVABILITY_QUERY_CORE_INSECURE_SKIP_VERIFY` on observability-query to `true` unless `.env` sets it, and skips the check, as the AI Gateway does; observability-query logs a warning once at start when it skips it. The traffic stays encrypted, but observability-query can't tell `amp-api` from another server at that address.

If observability-query logs that `amp-api` doesn't accept its credential (after a database reset, for example), rerun the credential step, then restart observability-query: `docker compose up -d observability-credential && docker compose restart observability-query`.

In production:

- Put a CA-signed certificate that names the host in `MODULE_OBSERVABILITY_QUERY_HEARTBEAT_URL` into `amp-api`'s `INTERNAL_SERVER_CERT_DIR` (`cert.pem`, with any intermediates, and its key in `key.pem`), and turn the check back on: `MODULE_OBSERVABILITY_QUERY_CORE_INSECURE_SKIP_VERIFY=false` in `.env`. Setting it to `false` needs that real certificate: with `amp-api`'s own self-signed one, observability-query can't connect and stands by.
- For a certificate from your company's CA, mount the CA bundle into observability-query and set `SSL_CERT_FILE` to it there.
- A data plane on another host must use a real certificate.

## Before exposing the data plane beyond localhost

The collector and observability-query listen on `127.0.0.1` only. Before agents or browsers on other machines reach them, put TLS in front of both, since every request carries an agent key or a read token as a bearer token, and rate limit them: the collector caps request size but not request rate, and observability-query has no rate limit. Add the console's origin to `query.allowed-origins`.

## Accepted gaps

- Expiry is checked with no clock leeway: a 90-day key can be refused up to 30 seconds early when the clocks differ.
- While `amp-api` is down, the collector and observability-query keep the last keys they got: spans are accepted, and reads go on with read tokens minted before, until they expire.
- A key removed from the core stops working within 5 minutes of `amp-api` serving the new list, as with the AI Gateway; a new signing key must be added at least 5 minutes before keys are signed with it (step 2 above).
- A read token works until it expires (15 minutes), even after the user loses access to the agent.
- A deleted agent's key works until it expires; spans it sends after the delete are kept until the TTL removes them; nobody can read them, since no read token names a deleted agent.
- In the Compose stack, observability-query doesn't check `amp-api`'s internal certificate unless `.env` turns the check on ([TLS to amp-api's internal port](#tls-to-amp-apis-internal-port)).
- Turning the module off stops new read tokens and delete tasks, but the collector keeps storing spans sent with valid agent keys while it runs: it checks keys on its own, and `amp-api` never calls the data plane. To stop ingest, stop the data plane (see [Turn it off](#turn-it-off)).

## The trace store

The store is ClickHouse. Its users are defined in [`store/clickhouse/users.xml`](../../agent-manager-service/modules/observability/store/clickhouse/users.xml) and log in only from loopback or a private network. `amp-observability init` writes a copy for the bundled ClickHouse, and the setup SQL for your own, from that file: both grant on `clickhouse.database` and hold password hashes only. Each login is held by one container: the reader and the cleaner by observability-query, the writer by the collector and the migrator by the schema step.

## Turn it off

To stop the data plane, run `make down`, then `make up` (or `make dev-up`). That also turns the module off: `make up` leaves the observability overlay out, so `AMP_MODULES` is `docker-compose.yml`'s `ai-gateway` unless `.env` or the environment sets it, as `make up-observability`'s is the overlay's `ai-gateway,observability`. With `AMP_MODULES` in `.env` still listing `observability`, the module stays on, degraded, with no observability-query connected, and `make up` says so; deletes wait in its queue.

In a real install, remove `docker-compose.observability.yml` from `COMPOSE_FILE` and `observability` from `COMPOSE_PROFILES`, then run `docker compose up -d --wait --remove-orphans`; that turns the module off as well, unless `.env` sets `AMP_MODULES`.

Turning the module off makes its operations answer `501 module_disabled` and shows the console's traces pages locked. In the Compose stack, stopping the data plane as above does it; elsewhere, leave it out of `amp.yaml`'s `modules:` list (or `AMP_MODULES`) and restart `amp-api`.

observability-query then stands by: `amp-api` refuses its heartbeats until the module is on again. The collector keeps storing spans sent with valid agent keys until you stop the data plane, as above. The module's queued deletes and observability-query's credential stay while it is off. Spans stay in ClickHouse until the span TTL (`clickhouse.ttl-days`, 30 days) removes them; `make reset` deletes them with the rest of the stack's data (the bundled ClickHouse's only).
