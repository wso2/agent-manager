# Traces

The observability module stores your agents' traces and shows them in the console. It is split the way the AI Gateway is: ACP keeps only the control part, and everything that touches span content runs outside it, in the observability data plane.

- **The control part**, in `acp`: it tells agents where to send spans, and the console and amctl where to read them (`GET /api/v2/observability/setup`), asks the data plane for span keys ([Span keys](#span-keys)), tells it of a deleted agent over [the channel](#the-channel-to-acp), and holds the evaluation settings ([Evaluation settings](#evaluation-settings)). It never opens the trace store, holds none of its passwords and signs no span key.
- **The data plane**, from the `observability-controller` image and the OTel collector's:
  - the **OTel collector** receives spans over OTLP/HTTP, checks each span key itself against observability-controller's public keys and writes the spans to the trace store;
  - **observability-controller** signs agents' span keys and serves their public keys to the collector, serves traces to signed-in users, whose tokens it checks itself, deletes a deleted agent's spans and reports the store's health;
  - `observability-controller init` writes each container's files, and `observability-controller migrate` applies the trace store's schema.

Each organization's spans go to one data plane: the install's **shared plane**, which serves every organization with no plane of its own, or a plane the organization connected or joined ([An organization's own plane](#an-organizations-own-plane)). An install may have no shared plane.

The trace store is ClickHouse. There are two ways to run it:

- **Your own ClickHouse**, the default: the data plane reads and writes a ClickHouse you run and back up ([Your own ClickHouse](#your-own-clickhouse)).
- **The bundled ClickHouse**, for a trial: one ClickHouse in the stack, which runs only when you ask for it with `BUNDLED_CLICKHOUSE=1`. It keeps its data in a Docker volume you back up yourself.

## Start it

Name the module in `COMPOSE_PROFILES` in `deployments/compose/.env`, and start the stack as usual. For a trial, add `BUNDLED_CLICKHOUSE=1` to run the bundled ClickHouse; otherwise name your own first ([Your own ClickHouse](#your-own-clickhouse)):

```bash
COMPOSE_PROFILES=observability   # in .env, with any other optional modules, comma-separated
BUNDLED_CLICKHOUSE=1             # in .env, for a trial
```

```bash
docker compose up -d --wait      # from the release bundle's folder (<dist>-<version>/)
make up                          # from a source checkout; make dev-up works the same
```

The `observability` profile starts the data plane, with the bundled ClickHouse when `BUNDLED_CLICKHOUSE=1`, and turns the observability module on in `acp` (its `ACP_MODULES` is `ai-gateway,observability`). The data plane's settings are in [`observability.yaml`](../../deployments/compose/observability.yaml); the module's own, where agents send spans and where traces are read, are in `config.yaml`. From a source checkout, `COMPOSE_PROFILES=observability make up` works without editing `.env`: `make` runs the bundled ClickHouse unless `.env` sets `BUNDLED_CLICKHOUSE`.

| Service | What it does |
|---|---|
| `observability-init` | Runs `observability-controller init`: writes each reader's passwords, settings and files into a volume only that reader mounts, then exits |
| `observability-migrate` | Applies the trace schema as the migrator login, then exits |
| `observability-credential` | Mints observability-controller's workload credential into a volume only observability-controller reads, then exits; a credential already there is kept while `acp` still holds it, and replaced when it doesn't (after a database reset, for example) |
| `observability-controller` | Serves traces to signed-in users on `http://localhost:9098` (`ACP_OBSERVABILITY_CONTROLLER_PORT`, on `127.0.0.1` only), signs agents' span keys with a private key it keeps in its own volume, `observability-signing`, and serves their public keys to the collector. It also schedules monitor runs and serves them, from [a database of its own](#observability-controllers-own-database) in the `observability-data` volume |
| `otel-collector` | Receives spans over OTLP/HTTP on `http://localhost:4318` (`ACP_OTLP_PORT`, on `127.0.0.1` only); starts once observability-controller is healthy |
| `clickhouse` | The bundled trace store, with `BUNDLED_CLICKHOUSE=1`, on internal networks only |

`observability-init` runs on every start and keeps what an earlier run generated, so the passwords stay valid. Running containers keep the files they started with: after changing `observability.yaml`, run `make down` (or `docker compose down`) and start again. The bundled ClickHouse needs Docker Engine 26.0 or later and Docker Compose v2.26.0 or later (it mounts one file of a volume with `subpath`).

`make smoke-observability` checks a running stack; `make smoke-observability KEY_CHECKS=1` also checks span keys and user tokens with `acp` down, and a rotation of `acp`'s signing key, which signs user tokens (about 3 minutes; it stops and recreates `acp`). With your own ClickHouse, `STORE_CONTAINER=<its container>` lets it count spans there with `clickhouse-client` as that container's default user; otherwise it skips those checks.

## Your own ClickHouse

The release bundle runs no ClickHouse of its own unless `BUNDLED_CLICKHOUSE=1`. Name yours with an `https://` URL: TLS is verified for https URLs; an http store URL sends data unencrypted, so use http only on a private network, such as the bundled ClickHouse's. `init`, `migrate` and observability-controller each log a warning when the store's URL is http. From the bundle's folder:

1. Name your ClickHouse in `observability.yaml`, and turn the module on in `.env`:

   ```yaml
   # observability.yaml
   clickhouse:
     url: https://clickhouse.example.com:8443
   ```

   ```bash
   # .env
   COMPOSE_PROFILES=observability
   ```

   `clickhouse.database` (`otel` unless set) and `clickhouse.ttl_days` (30 unless set) go in `observability.yaml` too. No password goes in either file: `observability-init` generates the store's.

2. Start `acp`. The profile turns the module on, and `config.yaml` already carries its settings:

   ```bash
   docker compose up -d --wait acp
   ```

3. Print the setup SQL and apply it once as your ClickHouse's admin. It creates the reader's settings profile, the five logins with their password hashes (no password is in it), their hosts and their grants on the database. It is safe to rerun, but it re-creates the logins, so a running stack may have a few reads or writes refused while it runs. A ClickHouse cluster needs replicated access storage, or the SQL applied on every node:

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

The collector, `observability-migrate` and `observability-controller` reach your ClickHouse through networks of their own with a route out. The collector shares no network with `acp`; observability-controller shares one internal network with `acp` alone, and none with ThunderID when its overlay runs.

### Hybrid mode

In hybrid mode the data plane runs apart from ACP, on a machine of its own, from a folder of its own: [`observability/`](../../deployments/compose/observability) in the bundle's folder, with its own `docker-compose.yml` and `.env`, on your own ClickHouse. It reads the same `observability.yaml`, one folder up: on the data plane's machine, copy the `observability` folder and `observability.yaml` beside it, as they are in the bundle. It opens both connections between the two: [the channel](#the-channel-to-acp), one WebSocket to `acp`'s internal port with a credential, which carries its work, such as span key requests, and, with file login, the downloads of ACP's public keys, which check users' tokens. `acp` never calls the data plane.

On ACP's machine, from the bundle's folder:

1. Serve ACP over HTTPS at the host name the data plane reaches it at (`controller.core_host` in step 5), on both of `acp`'s ports:

   - Its public port: put HTTPS on port 443 in front of `ACP_API_PORT` (9000), and set `server.public_url` in `config.yaml` and `CONSOLE_ORIGINS` in `.env` to `https://<host>`, as behind any reverse proxy ([Modules and bundled workloads](../../deployments/compose/README.md#modules-and-bundled-workloads)). The data plane downloads ACP's public keys from there, and the console there reads traces.
   - Its internal port, 9243: a CA-signed certificate that names the host, `cert.pem`, with any intermediates, and its key in `key.pem`, in `acp`'s `INTERNAL_SERVER_CERT_DIR`. In the Compose stack, put the two files in a folder and name it in `.env` as `ACP_INTERNAL_TLS_DIR`, such as `./internal-tls`; without it the folder is `/var/lib/agent-manager/certs`, in the `acp-data` volume. `acp` reads the two files when it starts, and makes its own certificate, self-signed for `localhost`, only when it can't load them ([TLS to acp's internal port](#tls-to-acps-internal-port)).

2. Turn the module on without its containers: leave `observability` out of `COMPOSE_PROFILES` in `.env`, and add

   ```bash
   ACP_MODULES=ai-gateway,observability
   ```

   which replaces the list the profiles give `acp`. In `config.yaml`, set the observability entry's `otlp_endpoint` and `controller_url` to the collector's and observability-controller's addresses as agents and browsers reach them, and `gateway_otlp_endpoint` to the collector's gateway port as AI gateways reach it:

   ```yaml
   - name: observability
     config:
       otlp_endpoint: https://otel.example.com
       controller_url: https://traces.example.com
       gateway_otlp_endpoint: https://gateway-otel.example.com:4319
   ```

3. Start:

   ```bash
   docker compose --profile observability rm -sf observability-controller otel-collector clickhouse
   docker compose up -d --wait
   docker compose restart acp
   ```

   The first line stops a one-machine data plane that is running: a plain `up` leaves it running beside the new one, with a credential `acp` still accepts, since Compose stops no service of a profile that is off ([Turn it off](#turn-it-off)). It names the data plane's services alone, since the gateway controller keeps budget spend in memory and counts from zero when it restarts ([Spend and restarts](../../deployments/compose/README.md#spend-and-restarts)). `acp` reads the certificate and `config.yaml` only when it starts, so the last line restarts it. `controller_url` must be https unless its host is this machine (`localhost`, a name ending in `.localhost`, or a loopback address), since browsers and amctl send the user's sign-in token to it: with plain http to another host, `acp` does not start, and logs `failed to start the modules` with `MODULE_OBSERVABILITY_CONTROLLER_URL` as the reason.

4. Make observability-controller's credential. It is printed once, and `acp` keeps only its hash:

   ```bash
   docker compose exec acp acp module credential observability observability-controller
   ```

   The credential is the line after the one ending `it is shown only once:`; the lines around it are `acp`'s logs.

On the data plane's machine, from the bundle's `observability` folder:

5. Edit `../observability.yaml`. Set two keys, each under its section:

   ```yaml
   clickhouse:
     url: https://clickhouse.example.com:8443
   controller:
     core_host: acp.example.com
   ```

   - `clickhouse.url` is your ClickHouse, https as in [Your own ClickHouse](#your-own-clickhouse).
   - `controller.core_host` is ACP's host name alone, with no scheme, port or path. It stands for three addresses:

     | Key | With `controller.core_host: acp.example.com` |
     |---|---|
     | `controller.channel_url` | `wss://acp.example.com:9243/api/internal/v1/ws/observability/connect`, [the channel](#the-channel-to-acp) on `acp`'s internal port |
     | `controller.keys_url` | `https://acp.example.com/auth/external/jwks.json`, ACP's public keys, used with file login. Whoever answers there decides which user tokens are accepted |
     | `controller.allowed_origins` | `https://acp.example.com`, the console's origin |

   - observability-controller checks `acp`'s internal certificate, the one from step 1: only the one-machine stack's `docker-compose.yml` skips the check.
   - Any of the three keys set in the file wins over `controller.core_host`. When the internal port has its own host name, or another port, that is one more line:

     ```yaml
     controller:
       channel_url: wss://acp-internal.example.com:9243/api/internal/v1/ws/observability/connect
     ```

   With an identity provider, set its keys too ([With an identity provider](#with-an-identity-provider)).

6. Copy `.env.example` to `.env` and paste the credential:

   ```bash
   OBSERVABILITY_CONTROLLER_CREDENTIAL=<printed in step 4>
   ```

   It reaches observability-controller alone, as a Compose secret; keep `.env` readable by you only.

7. Print the setup SQL and apply it once as your ClickHouse's admin; the notes on rerunning it and on `HOST` in [Your own ClickHouse](#your-own-clickhouse) apply:

   ```bash
   docker compose run --rm observability-setup-sql > observability-setup.sql
   clickhouse-client --host clickhouse.example.com --secure --user <admin> --ask-password --multiquery < observability-setup.sql
   ```

Optional: when a certificate of step 1 is from your company's CA, observability-controller has to trust that CA: until then it can't reach `acp`, so it signs no span key and answers 503 to every read. Put the CA's PEM file in a folder and name the folder in `.env` as `OBSERVABILITY_CORE_CA_DIR`, such as `./ca`: observability-controller trusts it beside the system's CAs, as a standalone AI Gateway does with `GATEWAY_CONTROLPLANE_CA_DIR`.

8. Start:

   ```bash
   docker compose up -d --wait
   ```

9. Put TLS in front of the collector's two ports and observability-controller's port, which listen on `127.0.0.1` only, at the addresses `config.yaml` names in step 2 ([Before exposing the data plane beyond localhost](#before-exposing-the-data-plane-beyond-localhost)).

The folder runs no credential step and no bundled ClickHouse. observability-controller's root filesystem is writable there, since Compose gives a secret from `.env` only to such a container; it still runs as user 1000 with no capabilities. After changing `observability.yaml`, run `docker compose down` and `docker compose up -d --wait` in this folder. This folder's collector also publishes its gateway port, 4319 (`ACP_GATEWAY_OTLP_PORT`), on `127.0.0.1` only and without TLS, as it does 4318, so AI gateways on other machines can send it spans ([Gateway spans](#gateway-spans)).

Check it connected, on ACP's machine: in `docker compose exec acp acp module health observability`, observability-controller's line lists an instance and the report's `channel` line says `connected` ([Health](#health)).

## An organization's own plane

An organization can send its spans to a data plane it runs itself, on its own machine and ClickHouse, from the same `observability` folder as [hybrid mode](#hybrid-mode). Other organizations can join that plane. Each organization is served by one plane:

1. the plane it connected or joined, once that plane has opened its channel;
2. else the shared plane, if the install has one;
3. else none: a span key can't be made (409, which the console shows), gateways get no gateway key and send no spans, and the console hides the trace pages.

`GET /api/v2/observability/setup` says which one: `plane` is `own`, `shared` or `none`, with the plane's addresses for the first two.

**A shared plane or none.** The install has a shared plane when the module's `otlp_endpoint` and `controller_url` are both set in `config.yaml`. The Compose stack sets both, so one machine and hybrid mode keep their shared plane as before. For none, remove the two lines, and `gateway_otlp_endpoint`, from the observability entry in `config.yaml` and restart `acp`. `acp` doesn't start with only one of the two, or with `gateway_otlp_endpoint` alone. With no shared plane the module's health stays `ok`, and its `channel` line says `no shared plane`.

**In the console.** Open **Infrastructure**, then **Observability plane**. The page says which plane serves the organization. An admin sees **Connect your own**, which opens the four steps below (download, configure with **Create credential**, start, wait until it shows **Connected**), and **Join a plane another organization runs**. Once the organization is on a plane, the page shows it, with **Add an organization**, **New credential** and **Disconnect** for the owner and **Leave** for a member. With no plane, agents have no **Traces** tab and the **Set up agent** drawer has no trace steps.

**Connect a plane.** An admin of the organization does it; the routes need `observability:plane:manage`, which only ACP Admin has:

1. Connect the plane: `POST /api/v2/observability/plane` with an `ObservabilityPlane` document whose `spec` holds its name and its addresses as agents, AI gateways and browsers reach them, `otlpEndpoint`, `controllerUrl` and, optionally, `gatewayOtlpEndpoint`, under the same rules as the module's three settings. The answer holds the plane's credential, shown once; `acp` keeps only its hash. An organization connects one plane, and one on another organization's plane leaves it first.
2. On the plane's machine, set up the `observability` folder as in hybrid mode's steps 5 to 9, with that credential as `OBSERVABILITY_CONTROLLER_CREDENTIAL` in `.env`.
3. Start it. When its observability-controller first opens its channel, the organization moves onto the plane. Until then the organization stays where it was.

**Share it.** Joining is for organizations that trust each other, such as two of one company: the people who run a plane can read the traces of every organization on it and get each one's judge connection key, and they receive its users' sign-in tokens, which browsers send to the plane's read address and which work in ACP as those users until they expire. An organization that leaves a plane should change its judge connection's key. With an LLM provider's own address as the judge connection, the key a plane's operators get is the provider's own; an AI Gateway proxy's key avoids that, since it works only at the proxy. The owner makes a join code, `POST /api/v2/observability/plane/join-codes`, once the plane has opened its channel. The code is shown once, works for an hour and once, and a new one ends the last. An admin of another organization joins with it, `POST /api/v2/observability/plane/join`, and that organization moves onto the plane at once. An organization that connected a plane of its own can't join another. A member leaves with `DELETE /api/v2/observability/plane`; the owner removes one with `DELETE /api/v2/observability/plane/organizations/{orgId}`. Either moves the organization back at once.

**Disconnect it.** The owner disconnects with `DELETE /api/v2/observability/plane` once no other organization is on it. That moves the owner back, deletes the plane's waiting messages and revokes its credential, which closes its channel. `POST /api/v2/observability/plane/credential` makes a new credential and revokes the old one.

**What a move changes.** Only where new spans go and where reads go:

- Traces stay on the plane that stored them. The console reads only the plane that serves the organization now.
- Deleting an agent deletes its spans and scores only on the plane that serves the organization then. What the plane it left holds stays there until that plane's TTL removes it. A delete that was waiting for the old plane when the organization left still runs there.
- Agents need the new plane's endpoint and a span key it signs: get both from the agent's **Configure instrumentation** panel again. A span key the old plane signed keeps working there until it expires.
- The old plane is told to cancel all of the organization's gateway keys, and a gateway key it signs while the organization moves is refused and cancelled there. `acp` drops them and asks the new plane for new ones, and tells each gateway whose controller accepts it the new address. When no plane serves the organization, it names no collector, and the gateway goes back to its own tracing settings. Restart the bundled `gateway-runtime` to pick up its new key.

**On the plane.** A connected plane serves only its organizations. The full copy on its channel lists them, a `plane.orgs` message tells it of each change, and observability-controller keeps the list in `controller.orgs_file` (`/acp/state/plane-orgs.json`, in the `observability-state` volume), so a restart keeps it. When that file can't be written, it holds the list in memory and logs a warning; after a restart, reads then wait until `acp` answers. Each copy of a plane keeps its own list, so `acp` sends `plane.orgs` to every connection of the plane. It refuses a user token and a span key request for any other organization: a read answers 403, and every read answers 503 until it has the list. It still takes a gateway key cancel and an agent delete for an organization that left. The shared plane serves every organization.

The keys of a connected plane:

| Key | Made by | Kept | Changed |
|---|---|---|---|
| The plane's credential, which opens its channel | `acp`, when the admin connects the plane; shown once | `acp` keeps a hash only; the plane keeps it in its folder's `.env`, which only observability-controller gets, as a file | A new credential: the old one stops at once, and the next ping closes the channel. Put the new one in `.env` and recreate observability-controller. Messages wait meanwhile, and spans and reads go on |
| The plane's signing key, which signs span keys and gateway keys | observability-controller, on its first start | In a volume only observability-controller mounts. Its public half is at the plane's keys URL, which only its own collector reads | Not changed. A new one ends every key signed before it, so back up the volume |
| A span key or a gateway key | The plane that serves the organization, asked over the channel | With the agent or gateway; nowhere on ACP's side | A new key. After a move each agent and gateway needs a new address and a new key |
| The keys that check users' tokens | ACP's signing key with file login, or the identity provider | The plane downloads the public keys every 5 minutes | As in [Rotating ACP's signing key](#rotating-agent-managers-signing-key) |

| Route | What it does |
|---|---|
| `GET /api/v2/observability/setup` | The plane that serves the caller's organization and its addresses. Any signed-in user |
| `GET /api/v2/observability/plane` | The organization's plane as a document named by the plane's ID, never with its credential or a join code: its addresses in `spec`, and in `status` whether its channel is open, when it was last seen, who connected it and when, and its newest health report; for the owner also the credential's ID and the organizations on it. 404 with none |
| `POST /api/v2/observability/plane` | Connect a plane; returns its credential once |
| `DELETE /api/v2/observability/plane` | A member leaves; the owner disconnects |
| `POST /api/v2/observability/plane/credential` | The owner makes a new credential; the old one is revoked |
| `POST /api/v2/observability/plane/join-codes` | The owner makes a join code |
| `POST /api/v2/observability/plane/join` | Join a plane with a join code |
| `DELETE /api/v2/observability/plane/organizations/{orgId}` | The owner removes an organization |

All but the first need `observability:plane:manage`. Each change is written to the audit log before it is made, and refused when it can't be; a record holds the credential's ID, never the credential or a join code ([audit actions](../../acp/docs/audit-logging.md#action-reference)).

### On Kubernetes

On Kubernetes the data plane installs from a chart of its own, [`deployments/helm/observability-plane`](../../deployments/helm/observability-plane/README.md), in another namespace or cluster than the product chart's ACP. It is the same data plane as the `observability` folder above, with the same settings and the same one connection to ACP:

1. In the product chart, give the internal server a certificate for the host the data plane connects to (`internalTls.existingSecret`), and turn the module on with the addresses agents and browsers reach (`modules.observability.otlpEndpoint` and `controllerUrl`).
2. Make observability-controller's credential once with `acp module credential observability observability-controller --out <file>` in the running ACP pod, and put it in a Secret in the data plane's namespace; the chart's README has the commands.
3. Install the chart with ACP's internal address (`agentManager.internalUrl`), the CA that signed its certificate (`agentManager.caSecret`), the credential's Secret, and the data-plane settings below under `config`, such as `controller.keys_url` and `controller.allowed_origins`, or `controller.core_host`.

| In the Compose folder | In the chart |
|---|---|
| `observability-init`, which writes each reader's files into its own volume | An init Job before every install, upgrade and rollback, which writes them into a Secret per reader; passwords are kept |
| `observability-migrate` | A schema Job on every install and upgrade |
| `observability-signing`, observability-controller's key volume | One Secret, made once, that every copy of observability-controller mounts |
| `OBSERVABILITY_CONTROLLER_CREDENTIAL` in `.env` | A Secret you make, named by `agentManager.credential.existingSecret` |
| `docker-compose.evaluation.yml`, which adds the evaluation runner | `runner.enabled`, with the release's runner image; the runner port is in a Service of its own, and the runners' copy of the runner token in a Secret only they mount |
| `SSL_CERT_FILE` for a company CA | `agentManager.caSecret` |
| Your own ClickHouse | Your own by default, its URL in `config` and its five passwords in a Secret, or the bundled ClickHouse for trials with `clickhouse.bundled: true` |

The chart's README covers each value, exposing the collector and observability-controller with an Ingress or a LoadBalancer, your own ClickHouse, and the Secrets that stay after `helm uninstall`.

## Data-plane settings

`observability-controller` reads its settings from `MODULE_OBSERVABILITY_<KEY>` or `MODULE_OBSERVABILITY_<KEY>_FILE` (the file's content), which win, and from the YAML file `--config` names, where each key sits under its section, as in `config.yaml`: `clickhouse.url` is `url` under `clickhouse`. Passwords are set only through `_FILE`, never in the settings file. `init` copies each reader's settings into its folder (`controller/settings.yaml`, `migrate/settings.yaml`), without passwords. In the Compose stack, `observability-init` reads [`observability.yaml`](../../deployments/compose/observability.yaml), where you set these keys, and `docker-compose.yml` sets the ones only Compose knows (file owners, where `acp` is, its consoles' origins and the skipped check of its self-signed certificate) on its environment.

| Key | Environment | Default | Description |
|---|---|---|---|
| `clickhouse.url` | `MODULE_OBSERVABILITY_CLICKHOUSE_URL` |  | ClickHouse HTTP URL the trace store is at: an http(s) URL with no login, query or fragment. Its certificate is verified for https; http sends the logins' passwords and spans unencrypted, so use it only on a private network. |
| `clickhouse.database` | `MODULE_OBSERVABILITY_CLICKHOUSE_DATABASE` | `otel` | The database the span and score tables are in: letters, digits and underscores. The collector init configures writes to it, and the users file init writes grants on it. |
| `clickhouse.reader_user` | `MODULE_OBSERVABILITY_CLICKHOUSE_READER_USER` |  | The reader login, which observability-controller reads traces and scores as; required with url. |
| `clickhouse.reader_password` | `MODULE_OBSERVABILITY_CLICKHOUSE_READER_PASSWORD` |  | The reader login's password. **Secret.** |
| `clickhouse.cleaner_user` | `MODULE_OBSERVABILITY_CLICKHOUSE_CLEANER_USER` |  | The login observability-controller deletes a deleted agent's spans and scores as; unset, they are kept until the TTL. |
| `clickhouse.cleaner_password` | `MODULE_OBSERVABILITY_CLICKHOUSE_CLEANER_PASSWORD` |  | The cleaner login's password. **Secret.** |
| `clickhouse.scorer_user` | `MODULE_OBSERVABILITY_CLICKHOUSE_SCORER_USER` |  | The login observability-controller saves monitor runs' scores as; it may only insert into the score table. Required with url. |
| `clickhouse.scorer_password` | `MODULE_OBSERVABILITY_CLICKHOUSE_SCORER_PASSWORD` |  | The scorer login's password. **Secret.** |
| `clickhouse.migrator_user` | `MODULE_OBSERVABILITY_CLICKHOUSE_MIGRATOR_USER` |  | The login that applies the schema; used only by `observability-controller migrate`. |
| `clickhouse.migrator_password` | `MODULE_OBSERVABILITY_CLICKHOUSE_MIGRATOR_PASSWORD` |  | The migrator login's password. **Secret.** |
| `clickhouse.ttl_days` | `MODULE_OBSERVABILITY_CLICKHOUSE_TTL_DAYS` | `30` | Days ClickHouse keeps spans; applied by `observability-controller migrate`. A change applies only to spans and scores written or merged after the next migrate. Scores are kept as long, counted from their trace's start; observability-controller keeps ended runs and their totals 400 days, or as long if that is longer. |
| `controller.file_owner` | `MODULE_OBSERVABILITY_CONTROLLER_FILE_OWNER` |  | init: uid:gid observability-controller's folder and files are given, the user it runs as; unset, they are left as created. |
| `migrate.file_owner` | `MODULE_OBSERVABILITY_MIGRATE_FILE_OWNER` |  | init: uid:gid the schema step's folder and files are given, the user it runs as; unset, they are left as created. |
| `store.file_owner` | `MODULE_OBSERVABILITY_STORE_FILE_OWNER` |  | init: uid:gid the trace store's folder and files are given, the user its image runs as; unset, they are left as created. |
| `collector.file_owner` | `MODULE_OBSERVABILITY_COLLECTOR_FILE_OWNER` |  | init: uid:gid the OTel collector's folder and files are given, the user its image runs as; unset, they are left as created. |
| `runner.file_owner` | `MODULE_OBSERVABILITY_RUNNER_FILE_OWNER` |  | init: uid:gid the evaluation runners' folder and their copy of the runner token are given, the user the runner runs as; unset, they are left as created. |
| `collector.keys_url` | `MODULE_OBSERVABILITY_COLLECTOR_KEYS_URL` | `http://observability-controller:8080/keys` | init: observability-controller's public keys address as the collector reaches it, http or https; the collector checks agent keys and gateway keys against it and keeps the keys for 5 minutes. The default is observability-controller's service name in Compose. |
| `controller.listen` | `MODULE_OBSERVABILITY_CONTROLLER_LISTEN` | `:8080` | serve: the address observability-controller listens on, host:port. |
| `controller.runner_listen` | `MODULE_OBSERVABILITY_CONTROLLER_RUNNER_LISTEN` | `:8081` | serve: the address of the runner port, host:port, where evaluation runners ask for work. It serves the three runner routes and nothing else, each needing the runner token, and must differ from controller.listen. Never publish it or put it behind what carries the user API: only the runners' own network reaches it. |
| `controller.runner_token_file` | `MODULE_OBSERVABILITY_CONTROLLER_RUNNER_TOKEN_FILE` | `/acp/controller/runner-token` | serve: the file holding the runner token, which init makes once and keeps, with a copy in the runners' folder. To change the token, delete both files and restart the plane. |
| `controller.runner_batch_traces` | `MODULE_OBSERVABILITY_CONTROLLER_RUNNER_BATCH_TRACES` | `20` | serve: the most traces in one batch handed to a runner, 1 to 1000; the runner's own limit (EVALUATION_RUNNER_MAX_TRACES) must not be lower. |
| `controller.runner_batch_mb` | `MODULE_OBSERVABILITY_CONTROLLER_RUNNER_BATCH_MB` | `8` | serve: the most MiB of JSON in one batch handed to a runner, 1 to 64; the runner's own limit (EVALUATION_RUNNER_MAX_BODY_MB) must not be lower. |
| `controller.judge_hosts` | `MODULE_OBSERVABILITY_CONTROLLER_JUDGE_HOSTS` |  | serve: the hosts LLM judges may be called at, comma separated. Each entry is host:port as the judge connection names it, an LLM provider's (api.openai.com:443) or an AI Gateway proxy's (gateway.example.com:443); *.example.com:443, any subdomain of example.com on that port but not example.com itself or an IP address; or * alone, every host, only on a plane that serves one organization. Names are compared as typed, lower-cased, never looked up; an address with no port has its scheme's, 80 or 443. A run whose judge connection names another host fails. Unset, every LLM judge fails; code evaluators still run. observability.yaml lists the bundled AI Gateway, api.openai.com:443 and api.anthropic.com:443. |
| `controller.core_host` | `MODULE_OBSERVABILITY_CONTROLLER_CORE_HOST` |  | serve: ACP's host name alone, with no scheme, port or path (acp.example.com). A shortcut: where they are unset, with acp.example.com, controller.channel_url is wss://acp.example.com:9243/api/internal/v1/ws/observability/connect, controller.keys_url is https://acp.example.com/auth/external/jwks.json and controller.allowed_origins is https://acp.example.com. |
| `controller.allowed_origins` | `MODULE_OBSERVABILITY_CONTROLLER_ALLOWED_ORIGINS` |  | serve: the console origins, comma separated (scheme://host[:port]), that may read traces from a browser; unset, the origin controller.core_host stands for when that is set, else no browser may. |
| `controller.signing_key_file` | `MODULE_OBSERVABILITY_CONTROLLER_SIGNING_KEY_FILE` | `/acp/signing/signing-key.pem` | serve: observability-controller's private key, which signs agents' span keys: made on the first start, mode 0600, and kept. Its folder must be observability-controller's to write and no other container's to read. Back it up: a new key makes every span key signed before it fail. The gateway keys' public halves are in observability-controller's own database. |
| `controller.orgs_file` | `MODULE_OBSERVABILITY_CONTROLLER_ORGS_FILE` | `/acp/state/plane-orgs.json` | serve: the file that keeps the organizations acp says this plane serves, so after a restart reads go on before acp answers. Its folder must be observability-controller's to write; when it can't be written, the list is held in memory only, a warning is logged, and after a restart reads wait for acp. |
| `controller.encryption_key_file` | `MODULE_OBSERVABILITY_CONTROLLER_ENCRYPTION_KEY_FILE` | `/acp/signing/encryption-key` | serve: the key observability-controller encrypts the judge connection's key with in its own database: with Compose, made on the first start, mode 0600, and kept; on Kubernetes, kept in a Secret beside the signing key. Back it up, but not to the same place as the database: whoever holds both can read the stored judge keys. When it is lost, acp sends the judge key again the next time the channel opens. |
| `controller.database_file` | `MODULE_OBSERVABILITY_CONTROLLER_DATABASE_FILE` | `/acp/data/observability.db` | serve: observability-controller's own database as a SQLite file, used unless controller.database_url is set: made on the first start with its tables. It holds the copy of the evaluation settings acp sends, when each monitor runs next, the runs and their totals (kept 400 days, or as long as the traces if that is longer) and the run reports acp has not confirmed, and the gateway keys' public halves; the scores are in the trace store. Its folder must be observability-controller's to write and no other container's to read. Back it up. One observability-controller only: several copies need controller.database_url. |
| `controller.database_url` | `MODULE_OBSERVABILITY_CONTROLLER_DATABASE_URL` |  | serve: observability-controller's own database as PostgreSQL, postgres://host[:port]/name?sslmode=verify-full with no login; unset, the SQLite file is used. The URL may carry only sslmode, sslrootcert, sslcert, sslkey, connect_timeout and application_name. A database of its own, never ACP's: observability-controller makes its tables there on its first start. Back it up. |
| `controller.database_user` | `MODULE_OBSERVABILITY_CONTROLLER_DATABASE_USER` |  | serve: the PostgreSQL login of controller.database_url; it owns the tables. |
| `controller.database_password` | `MODULE_OBSERVABILITY_CONTROLLER_DATABASE_PASSWORD` |  | serve: the password of controller.database_user. **Secret.** |
| `controller.keys_url` | `MODULE_OBSERVABILITY_CONTROLLER_KEYS_URL` |  | serve: the core's public keys address, http or https (http://acp:8080/auth/external/jwks.json), which checks user tokens with file login; unused with an identity provider. observability-controller downloads them every 5 minutes, with no credential, and keeps the last good ones in memory. Use https beyond one machine: whoever answers here decides which user tokens are accepted. |
| `controller.key_manager_jwks_url` | `MODULE_OBSERVABILITY_CONTROLLER_KEY_MANAGER_JWKS_URL` |  | serve: the identity provider's public keys address, http or https, as observability-controller reaches it. Unset, it is the jwks_uri of the discovery document of the issuer in controller.key_manager_issuer; set it when that address can't be reached from here. |
| `controller.key_manager_issuer` | `MODULE_OBSERVABILITY_CONTROLLER_KEY_MANAGER_ISSUER` | `acp-file-auth` | serve: the issuers of the user tokens that may read traces, comma separated, as the core's KEY_MANAGER_ISSUER. The default is file login's, whose tokens the core's public keys check. An http or https URL is an identity provider's issuer: its tokens are checked with the keys its discovery document (/.well-known/openid-configuration) names, so file login's issuer must not be one. |
| `controller.key_manager_audience` | `MODULE_OBSERVABILITY_CONTROLLER_KEY_MANAGER_AUDIENCE` | `urn:wso2:acp` | serve: the audiences of the user tokens that may read traces, comma separated, as the core's KEY_MANAGER_AUDIENCE; a token needs one of them. The default is file login's. |
| `controller.public_url` | `MODULE_OBSERVABILITY_CONTROLLER_PUBLIC_URL` |  | serve: observability-controller's address as MCP clients reach it, https (http only on localhost), with no path (https://obs.example.com). Its MCP server is this address with /mcp added, and user tokens for that audience are accepted too. |
| `controller.mcp_authorization_server` | `MODULE_OBSERVABILITY_CONTROLLER_MCP_AUTHORIZATION_SERVER` |  | serve: the sign-in server MCP clients get a token for observability-controller's MCP server from, https (http only on localhost), such as the identity provider's issuer; needs controller.public_url. Set, /.well-known/oauth-protected-resource/mcp names it and a 401 from /mcp points there. Unset, an MCP client must bring a token it already has. observability-controller creates no client at the sign-in server. |
| `controller.channel_url` | `MODULE_OBSERVABILITY_CONTROLLER_CHANNEL_URL` |  | serve: acp's channel address on its internal port, wss only (wss://acp:9243/api/internal/v1/ws/observability/connect); observability-controller opens one WebSocket there, with its credential in a header, and gets the span keys and gateway keys to sign, the gateway keys to cancel and the agents whose spans to delete, sends the store's health, and looks up the project and agent names of MCP tool calls over it. |
| `controller.credential_file` | `MODULE_OBSERVABILITY_CONTROLLER_CREDENTIAL_FILE` |  | serve: the file holding observability-controller's workload credential (acp module credential observability observability-controller --out), which opens the channel. |
| `controller.core_insecure_skip_verify` | `MODULE_OBSERVABILITY_CONTROLLER_CORE_INSECURE_SKIP_VERIFY` | `false` | serve: true or false. true skips checking the core's internal certificate and logs a warning at start: only for a core whose certificate is self-signed, as in the Compose stack. false checks it against the system's trust store and the channel URL's host. |

Only the control part's own settings, `otlp_endpoint`, `controller_url` and `gateway_otlp_endpoint`, go in `config.yaml`, under `config:` in the module's `modules:` entry; the [configuration reference](configuration.md#module-observability) lists them. In the Compose stack the first two follow `ACP_OTLP_PORT` and `ACP_OBSERVABILITY_CONTROLLER_PORT` in `.env`, which the overlay passes to `acp`, and `gateway_otlp_endpoint` is the collector's port 4319 on the `observability-gateway` network, `http://otel-collector:4319`. The data plane's settings above never go there: `acp` doesn't read them.

## Send traces

Agents send spans over **OTLP/HTTP** (protobuf) to `http://localhost:4318/v1/traces`, with their span key as `Authorization: Bearer <agent-key>`. gRPC is not open. The console's **Configure instrumentation** panel on an agent's page shows the endpoint of the plane that serves the organization (from `GET /api/v2/observability/setup`: the module's `otlp_endpoint` setting for the shared plane) and gets the key ([Span keys](#span-keys)).

### Span keys

An agent's span key is signed by observability-controller, not by `acp`. The console's **Configure instrumentation** panel, `amctl agent create --provisioning external` and the MCP tool `create_external_agent` get one from `acp`:

```
POST /api/v2/observability/agents/{agentName}/span-key?project=<project>
{"expires_in": "720h"}
```

- It needs the `agent:token_manage` permission, takes the organization from the caller's token, and answers 404 for an agent not in that organization's project. The body is optional and holds only `expires_in`: 90 days by default, at most 10 years. The answer (`token`, `expires_at`, `issued_at`, `token_type`) is shown once and stored nowhere.
- The observability module writes a key request, a row in `mod_observability_key_requests`, and waits up to 10 seconds. It asks observability-controller over [the channel](#the-channel-to-acp) with a `key.sign` message. observability-controller signs the key and answers with a `key.signed` message that holds it sealed to a one-time public key only the waiting call holds, so the database never holds a key it could read; whichever copy of `acp` the answer comes back to, the waiting call opens it. The row and the message are deleted when the key is read or the wait ends, so nothing is left behind: `acp` doesn't send a request whose wait has ended, and ignores an answer nobody waits for.
- The key names the agent's organization, project and agent by name and ID, and the default environment by ID, which stored spans are labelled with; its issuer is `acp-obs-plane` and its audience `acp-agent-spans`.
- The plane that serves the agent's organization signs it ([An organization's own plane](#an-organizations-own-plane)). With no plane the route answers 409.
- When observability-controller doesn't answer in time, such as while it is stopped, the route answers 503, and the console says the data plane didn't answer, with **Try again**. `create_external_agent` and `amctl agent create` each wait 5 seconds and return the agent without a key, with one line on how to get one later. An organization with 20 requests waiting gets 429: try again. With the module off the route answers 501; the console says observability is off, and `create_external_agent` and `amctl` create the agent with no key.
- Keys signed before keep working after observability-controller restarts, as long as its signing key is kept. While it is stopped, the collector accepts them only on the public keys it already holds, for at most 5 minutes.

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

`localhost:4318` is the host's. An agent in a container joins the collector's network, `<project>_observability-otlp` (`acp_observability-otlp` by default), and sends to `http://otel-collector:4318`. Only the collector is on that network.

```yaml
services:
  my-agent:
    environment:
      OTEL_EXPORTER_OTLP_ENDPOINT: http://otel-collector:4318
      OTEL_EXPORTER_OTLP_PROTOCOL: http/protobuf
    networks: [acp-otlp]
networks:
  acp-otlp:
    name: acp_observability-otlp
    external: true
```

Pass the key from a secret or an env file, not in the Compose file.

## Read traces

Open the agent in the console and choose **Traces**, or run `amctl agent traces <agent>`. Both read from observability-controller with the token you got when you signed in. Reading needs `observability:trace:read`, `project:read` and `agent:read`, and the console's agent pages also need `environment:read`.

1. ACP says where to read: `GET /api/v2/observability/setup` returns observability-controller's address, `controllerUrl`.
2. The project's and the agent's IDs are the `metadata.uid` of `GET /api/v2/projects/<project>` and `GET /api/v2/agents/<agent>?project=<project>`, which need `project:read` and `agent:read`. The console uses the IDs of the project and agent it has loaded, and amctl looks them up.
3. `GET <controllerUrl>/api/v1/traces?projectId=...&agentId=...&startTime=...&endTime=...` with `Authorization: Bearer <token>`, and the other trace routes of observability-controller's [API document](../../acp/modules/observability/controller/api/openapi.yaml). It reads only that project's agent, and only in the token's organization, whatever the request says. The trace list and export take these trace filters (`status`, `minDurationMs`, `minTokens`, `minSpanCount`, `model`, `conversationId`, `tool`, `toolError`, `mcpServer`, `missing`), and the list pages by `pagination.nextCursor`: a cursor works only for the organization, project, agent and filters it was issued for, and any other answers 400. Each trace in the list and export has `models`, `tools`, `failedTools` and `mcpServers`: the names the `model`, `tool`, `toolError` and `mcpServer` filters match, sorted, at most 10 each, and empty lists when it has none. Each span in the span list, a span read and the export has `source`: `gateway` for a span an AI gateway sent through the gateway intake (`agent-manager/span-source = gateway`), else `agent`; the console shows a **Gateway** chip on gateway spans. Gateway spans name only the organization: the span list, a span read and the export also take the organization's gateway spans with the trace's ID, in the same time window, whose parent is a span of the trace or another such gateway span. The trace list, its span counts, token totals and filters read only the agent's spans. The list and the export also filter by score, and the list and the span list send scores with `includeScores=true` ([Reading scores](#reading-scores)).

observability-controller checks the token itself: its signature, issuer, audience and expiry, and the permission to read traces. A span key and a workload's credential are refused. It never calls `acp` to read.

observability-controller answers browsers only from the origins in `controller.allowed_origins` (on one machine, `CONSOLE_ORIGINS` in `.env`: the console's, as `make up` and `make console` serve it; in hybrid mode, the one `controller.core_host` stands for). It takes a token from the `Authorization` header only, never from a cookie, and the console sends it none.

### From an MCP client

observability-controller serves the trace tools `list_traces`, `get_traces`, `get_trace_details` and `get_span_details` at `/mcp` on its port, for an MCP client such as an AI coding assistant. Each tool takes `project_name` and `agent_name`, as ACP's own MCP tools do, and runs the trace route it is named after: the same token check, the same permission (`observability:trace:read`) and the same limits. Where observability-controller serves monitor runs and scores, it also serves the score tools: `get_trace_scores` runs `GET /traces/{traceId}/scores`, `list_monitor_runs` lists a monitor's runs or reads one run and its scores, and `get_monitor_scores` reads a monitor's scores as a summary, a time series or a breakdown. They take the monitor by `monitor_name`, and need the routes' permissions as well: `observability:score:read` for scores and `observability:monitor:read` for runs. ACP's own MCP server lists, starts and stops monitors (`list_monitors`, `get_monitor`, `start_monitor`, `stop_monitor`) and lists evaluators (`list_evaluators`, `get_evaluator`). Finding the agent by name also needs `project:read` and `agent:read`, as reading them in ACP does. The organization is always the token's. The tools read the last 24 hours unless `start_time` and `end_time` say otherwise, so ask `get_trace_details` for an older trace with the window it was listed in. The access log has a line for each `/mcp` request and one for each read a tool makes, as for any read.

1. The client sends its user token in the `Authorization` header. A request without one that may read traces is refused as a read is, and also while the module is off.
2. observability-controller asks `acp` over [the channel](#the-channel-to-acp) for the IDs of the project and the agent in the token's organization. Only the organization and the two names go to `acp`, never trace data or the token. It keeps the answer for a minute, and a not found for 10 seconds. `acp` runs at most 8 lookups at once and answers any more with an error to try again.
3. It reads the traces with the IDs and returns them straight to the client.

Find the names with ACP's MCP tools (`list_project_agent_pairs`) or in the console. A name the organization doesn't have is a tool error. For a client to sign in by itself, set `controller.public_url` to observability-controller's address as the client reaches it and `controller.mcp_authorization_server` to your identity provider's issuer, then register the client at the identity provider (observability-controller creates none). Tokens for `<controller.public_url>/mcp` are then accepted when their issuer is in `controller.key_manager_issuer`; give them the scopes `acp:observability:trace:read`, `acp:project:read` and `acp:agent:read`, and for the score tools `acp:observability:score:read` and `acp:observability:monitor:read`. Without these settings, a client must send a token it already has. Trace text is recorded from agents and their users, so the tools tell the client to treat it as untrusted.

### With an identity provider

With file login there is nothing to set, unless `config.yaml` changes `file.auth_issuer` or `file.auth_audience`: then set `controller.key_manager_issuer` or `controller.key_manager_audience` to the same in `observability.yaml`, and restart as below. Keep that issuer a plain name, such as the default `acp-file-auth`: observability-controller takes an http or https issuer as an identity provider's and looks for its discovery document. When users sign in with an identity provider (`auth.mode: idp` in `config.yaml`), give observability-controller its issuer and audiences too, in `observability.yaml`, then run `make down` and `make up` (`docker compose down` and `docker compose up -d --wait` from a release bundle), or `make up THUNDER=1` for the development ThunderID, which plain `make up` leaves out. For the development ThunderID:

```yaml
controller:
  key_manager_jwks_url: http://host.docker.internal:8080/oauth2/jwks
  key_manager_issuer: http://thunder.acp.localhost:8080
  key_manager_audience: urn:wso2:acp,localhost,acp-api-client,acp-console-client,amctl,am-mcp
```

The example is the development ThunderID (`.github/compose/thunder.yml`). observability-controller shares no network with it, so it reaches ThunderID's published port through this machine, which it knows as `host.docker.internal` on any Docker; with `THUNDER_PORT` set, use that port. With the data plane on another host, set `controller.key_manager_jwks_url` to an address of ThunderID's keys that host can reach, over https. These are the audiences `acp` accepts from a ThunderID `acp init` set up; if you set `IDP_CLIENT_ID` or `ACP_CONSOLE_CLIENT_ID`, put those in place of `acp-api-client` and `acp-console-client`. For another provider, set its issuer and audiences: observability-controller finds its public keys as `acp` does, from the `jwks_uri` of the issuer's discovery document (`<issuer>/.well-known/openid-configuration`), which must name the same issuer, and reads it again after a download from that address fails. `controller.key_manager_jwks_url` is only for a provider whose keys observability-controller reaches at another address than the document names, such as the bundled ThunderID, whose issuer name only this machine's browsers resolve; set, the document isn't read. Either way, if `config.yaml` sets `key.manager_audience` or `idp.audience`, set `controller.key_manager_audience` to the audiences `acp` then accepts: `key.manager_audience`, or `idp.audience` when that is unset. Use https beyond one machine.

## How the key is checked

- observability-controller makes an ECDSA P-256 key pair on its first start and saves the private key at `controller.signing_key_file` (`/acp/signing/signing-key.pem`), mode 0600 in a 0700 folder, in the `observability-signing` volume, which no other container mounts, `observability-init` included. The image makes that folder owned by uid 1000, the user Compose runs observability-controller as, so a new volume starts with that owner and mode; run it as another user and give the folder to that user. Later starts load it, and refuse a file others may read or its group may change. The private key is never logged, sent or served. The gateway keys' public keys are in [observability-controller's own database](#observability-controllers-own-database) ([Gateway spans](#gateway-spans)). **Back up that volume**: with a new signing key, every span key signed before it is refused, and each agent needs a new one.
- A plane has one signing key, and every copy of observability-controller in it must load the same file: the collector reads `/keys` from whichever copy answers, so a span key signed by a copy with another key gets 401. Every copy that shares a database must also load the same [encryption key](#observability-controllers-own-database), or it can't read the judge keys another copy stored. With Compose there is one copy, and the volume keeps both keys. On Kubernetes, [the data plane's chart](../../deployments/helm/observability-plane/README.md) makes both keys once, keeps them in one Secret, and mounts that Secret read-only at `/acp/signing`, readable by the user observability-controller runs as. A copy that finds no key in that read-only folder can't make one, so it doesn't start.
- observability-controller serves the public key, and each gateway key's, as a JWK Set with no sign-in, at `http://observability-controller:8080/keys`, on the internal `observability-keys` network that only it and the collector join; it is never published. While the module is off it serves no key.
- The collector reads that URL (`collector.keys_url`) when it first checks a key, keeps the keys for 5 minutes, and reads it again sooner for a key whose `kid` it doesn't know. It has no other copy: while observability-controller is down, the collector refuses every span once its keys are 5 minutes old, until observability-controller is back. Nothing a request does makes observability-controller or the collector call `acp`.
- A key is accepted when one of those public keys verifies its signature (ES256), its issuer is `acp-obs-plane`, its audience is `acp-agent-spans`, and it hasn't expired. Anything else, such as a user token, a gateway key or a key `acp` signed, gets 401.
- The span's organization, project, agent and environment come only from the key. The collector deletes those labels (`agent-manager/org-id`, `project-uid`, `agent-uid`, `environment-uid`, `organization`, `project`, `agent`), and those only gateway spans carry (`agent-manager/gateway-id`, `gateway-key-id` and `span-source`), wherever the sender set them, on the resource and on each span, and drops spans whose key names no organization, project or agent. Other `agent-manager/*` attributes, such as `agent-manager/agent-version`, are kept. observability-controller scopes reads by `agent-manager/org-id`, `project-uid` and `agent-uid` as stored, so whatever writes spans to the trace store, this collector or a gateway in its place, must set them from the verified key and drop what the sender set.
- The collector never logs request headers and caps a request at 20 MiB.

### Rotating ACP's signing key

With file login, ACP's signing key signs users' tokens, which observability-controller checks with the public keys it downloads from `acp` (`controller.keys_url`) every 5 minutes, and 10 seconds after a failed download, with no credential, keeping the last good ones in memory. The collector doesn't use them. Rotate it in this order, so observability-controller always knows the key a token was signed with. The files are in `acp`'s `/var/lib/agent-manager/secrets/jwt/`. From `deployments/compose`, with `COMPOSE_PROFILES=observability` in `.env` as in [Start it](#start-it):

1. Add the new key and restart `acp`:

   ```bash
   docker compose exec acp sh -c 'cd /var/lib/agent-manager/secrets/jwt && umask 077 &&
     openssl genrsa -out private-key-2.pem 2048 && openssl rsa -in private-key-2.pem -pubout -out public-key-2.pem'
   ```

   Add `{"kid": "key-2", "algorithm": "RS256", "publicKeyPath": "public-key-2.pem"}` to `keys` in `public-keys-config.json` there, then `docker compose restart acp`.
2. Restart observability-controller so it downloads the new key now: `docker compose restart observability-controller` (otherwise it does within 5 minutes).
3. Sign new tokens with it: set `jwt.signing_private_key_path: /var/lib/agent-manager/secrets/jwt/private-key-2.pem` and `jwt.signing_active_key_id: key-2` in `config.yaml`, and restart `acp`.
4. When tokens signed by the old key should stop working, remove the old entry from `public-keys-config.json`, restart `acp`, then restart observability-controller. It refuses them once it has the new list: at once after that restart, or within 5 minutes without it; while its downloads fail, it keeps the old list.

## Gateway spans

When an agent calls its LLM through the AI Gateway, the gateway's policy engine records the call, and those spans show in the agent's trace, under the agent's LLM span, with a **Gateway** chip.

- With the `observability` profile, `gateway-runtime` reads its own settings file, `gateway-runtime.toml`, which `gateway-config` renders with the policy engine's tracing on, and waits up to a minute for its gateway key. With no key by then, it starts with `config.toml`, tracing off, as without the profile, logs that gateway spans are off until it is restarted, and serves LLM calls as usual; once `acp` has written the key, a restart of `gateway-runtime` picks it up. The shared `config.toml` keeps tracing off, so the router sends no spans. The policy engine sends its spans over OTLP/gRPC to the collector's port 4319, on the internal `observability-gateway` network, which is never published. Without the profile, `gateway-runtime` reads `config.toml` and sends no spans.
- Each gateway has a gateway key: a token that names the gateway and its organization. The AI Gateway module asks the observability module for it, which queues the request as it does a span key's; observability-controller makes a key pair for that key alone, signs the key, throws the private key away and keeps the public key in its [own database](#observability-controllers-own-database), which it serves at the keys URL with its own. Every observability-controller on that database serves the same gateway keys, and a cancel taken by one reaches them all. `acp` makes the bundled gateway's key shortly after it starts and every 30 seconds, if there is none or it was cancelled, and writes it where `gateway-runtime` reads it at start, as `OTEL_EXPORTER_OTLP_TRACES_HEADERS`. Only `acp` and its group can read that file, and `gateway-runtime` joins the group. While observability-controller doesn't answer, `acp` logs that once and tries again 3 seconds after each try, so on a fresh start the key is written soon after observability-controller is up, within the minute `gateway-runtime` waits for it. Cancelling a key queues a cancel that waits until observability-controller takes it, also if it is down when you cancel; it then stops serving the public key, and the collector refuses spans sent with that key once its 5 minutes of cached keys run out, while the gateway's other keys keep working; deleting the gateway queues the cancel of all of its keys with the delete, and a round every 30 seconds queues any that was missed; observability-controller stops serving the keys once it takes the cancel, and the collector refuses them once its 5 minutes of cached keys run out. After a cancel, wait for `acp` to write the new key, within 30 seconds, which it logs as `Made the registered gateway's gateway key` with the key's ID only, and restart `gateway-runtime`: restarted before that, it reads the cancelled key. A gateway key can only send spans.
- Port 4319 accepts only a gateway key, checked against the same keys URL as agent keys: its issuer (`acp-obs-plane`, as an agent key's) and audience (`acp-gateway-spans`) must match, and an agent key is refused; port 4318 refuses a gateway key by its audience. The collector deletes the identity labels and the gateway mark the gateway sent, sets the organization (`agent-manager/org-id`), the gateway's ID (`agent-manager/gateway-id`) and the key's ID (`agent-manager/gateway-key-id`) from the key, so a stored span records which gateway and which key sent it, and marks the span as the gateway's (`agent-manager/span-source = gateway`). It keeps only the top span of each call (`external_processing.process`), without its events or status message; of its attributes only `route_name`, `api_name`, `api_version`, `api_context`, `operation_path`, `http.response.status_code`, and `terminal.reason` and `terminal.error_id`, which say how the call ended, such as a policy refusing it; and of the sender's resource only its service name and version. No header or body is stored.
- A gateway span names no agent. It joins a trace by the trace ID the agent's call carried: reading a trace also reads the organization's gateway spans with that trace ID in the trace's time window, and keeps one only if its parent is a span of the trace, or another kept gateway span. Calls that carry no trace ID show nowhere. Trace lists, filters and token totals read only the agent's own spans.
- Gateway spans stay until the trace store's TTL removes them, also after their agent is deleted.
- Port 4319 is in every collector's config. The main `docker-compose.yml` lets only the bundled gateway reach it, on the internal `observability-gateway` network, and never publishes it. The data plane on its own, from the `observability` folder, publishes it on `127.0.0.1` only (`ACP_GATEWAY_OTLP_PORT`, 4319 by default), for gateways on other machines. On Kubernetes, [the data plane's chart](../../deployments/helm/observability-plane/README.md) serves it on the collector's Service, `<release>-collector`, port 4319 (`collector.service.gatewayPort`), which any pod in the cluster can reach. The port has no TLS of its own, and each export carries the gateway key as a bearer token, so put TLS in front of it before a gateway on another machine sends to it, as for 4318; the proxy must pass gRPC (HTTP/2). Such a gateway names that address in its own settings file, `[tracing] endpoint = "gateway-otel.example.com:4319"` with `insecure = false` for TLS, and its gateway key in `OTEL_EXPORTER_OTLP_TRACES_HEADERS=Authorization=Bearer <gateway key>` ([Gateway keys](ai-gateway.md#gateway-keys)). A gateway whose controller accepts it needs neither: set `gateway_otlp_endpoint` to that address as gateways reach it, and `acp` sends it, with a new gateway key, to each such controller when it connects and when you cancel the key sent to it ([Gateway keys](ai-gateway.md#gateway-keys)); the settings file is then only the fallback. With the observability module off there are no gateway keys, the keys URL serves none, and `gateway-runtime` starts without spans after waiting a minute for its key.
- If observability-controller's database is lost, every gateway key is refused: cancel the bundled gateway's key (`DELETE /gateways/{gatewayID}/gateway-keys/{keyID}`), wait for `acp` to write a new one, and restart `gateway-runtime`; make new keys for your own gateways.

## The channel to acp

observability-controller keeps one WebSocket open to `acp`, the way an AI Gateway controller does. Everything `acp` tells the data plane, and everything the data plane tells `acp`, goes over it. observability-controller makes no timed calls to `acp` for work.

1. **Connect.** observability-controller opens `controller.channel_url` (`GET /api/internal/v1/ws/observability/connect` on `acp`'s internal port) with its credential in the `Authorization: Bearer` header, never in the URL. `acp` checks the credential before it upgrades the connection: a wrong one, none, another workload's, or a disconnected plane's is answered `401`. The credential says which plane is connecting: the shared plane's observability-controller credential, or a connected plane's own. It checks the credential again every 20 seconds while the connection is open, so a revoked credential closes it. Each plane's messages are its own, and each plane has its own sender, so a slow plane holds up no other.
2. **Full copy.** Every connection starts with a full copy of what the data plane must hold, so a data plane that was away never works from old data. The copy holds the organizations the plane serves, all of them for the shared plane, first, then the [evaluation settings](#evaluation-settings) of those organizations: their custom evaluators, monitors and judge connections. It replaces what the data plane holds, so a setting deleted while it was away is gone. `acp` sends the copy as `copy` messages of about 1 MiB each, one organization after the other, so its size is not limited by what one message holds. The data plane replaces an organization's settings in one step once it has all of them, and drops the organizations the copy doesn't hold when the copy ends; a copy that stops before its end drops nothing. Deletes, key requests and gateway key cancels are single messages.
3. **Messages.** A message has an ID, a kind and a number. `acp` writes each message for the data plane into its database, in the transaction of the change it tells of or, as for [a deleted agent](#deleted-agents), when it handles the change's event, and keeps it until the data plane confirms it by ID. The data plane confirms a message only after the work is done. A run report goes the other way in the same manner: observability-controller keeps it in its own database and sends it until `acp` confirms it by ID.
4. **Away.** While no observability-controller is connected, messages wait in the table. When it connects they are sent in order. After a reconnect, every message not yet confirmed is sent again; observability-controller remembers the IDs it has handled and confirms a repeat without doing the work twice.
5. **More than one `acp`.** Any copy of `acp` can write a message. The copy the data plane is connected to reads the table every second and sends it.
6. **Reconnect.** When the connection drops, observability-controller opens it again, waiting 2 seconds at first and up to a minute after failures in a row. `acp` pings every 20 seconds; observability-controller opens a new connection when it hears nothing for 45 seconds.

The message kinds:

| Kind | From | What it says |
|---|---|---|
| `copy` | `acp` | A piece of the full copy, which every connection starts with |
| `agent.deleted` | `acp` | An agent was deleted: delete its spans |
| `key.sign` | `acp` | A call waits for an agent's span key or a gateway key: sign it. Dropped unsent once the call's wait has ended |
| `key.signed` | observability-controller | The signed key, sealed to the waiting call |
| `key.cancel` | `acp` | Cancel one gateway key, all of a gateway's keys, or all of an organization's when it leaves the plane: stop serving their public keys. Waits until it is confirmed |
| `plane.orgs` | `acp` | The organizations a connected plane serves now, after a change, to every connection of the plane. The plane handles it before the next message |
| `setting.changed` | `acp` | One evaluator, monitor or judge connection was created, changed or deleted. The waiting message names the setting only; `acp` adds the setting as it is, and the judge connection's key, when it sends the message. When the secret store can't give an organization's judge key, the message and the full copy say the judge connection is unread: the data plane keeps the one it has, and every other message goes on |
| `run.report` | observability-controller | A monitor's run ended: its state, time window, error and totals for each evaluator. Sent again until confirmed |
| `run.rerun` | `acp` | A user asked for a run of a monitor again: make a new run over its window, with its evaluators |
| `health.report` | observability-controller | The trace store's health, every 30 seconds |
| `names.lookup` | observability-controller | An MCP tool call's organization, project name and agent name: which IDs are they? Tool calls for the same names while one waits share it. It asks for no confirmation |
| `names.found` | `acp` | The project's and the agent's IDs, `not_found`, or `unavailable` when acp can't look them up just now, on the connection the lookup came on |
| `confirm` | either | The message with this ID was handled |

`acp` allows a data plane 30 connections a minute and 8 open connections to each `acp` copy, refusing the next with `429` before it opens, and refuses a message from the data plane over 64 KiB.

## Evaluation settings

Evaluation scores an agent's traces with evaluators. Its settings are the evaluators, the monitors that use them on an agent, and the judge connection. Each is a document, as the core's resources are: `apiVersion: acp.choreolabs.com/v1`, a `kind` (`Evaluator`, `Monitor` or `JudgeConnection`), `metadata`, `spec` and `status`, which only the server sets. A change is a `PUT` of the whole document, in which an optional field left out keeps its value. A list answers `{count, list, pagination}`, and a refusal the core's `{message, code}`. `acp` owns these settings: they are changed only through its API, with its permissions and its audit log, and are kept in its database.

observability-controller works from a copy of these settings in [its own database](#observability-controllers-own-database). `acp` sends each change over [the channel](#the-channel-to-acp), and the full copy each time observability-controller connects. observability-controller never reads `acp`'s database, and `acp` never reads observability-controller's. From its copy, observability-controller schedules each monitor's runs and keeps them ([Monitor runs](#monitor-runs)), and scores them with the evaluation runners that ask it for work ([How a run is scored](#how-a-run-is-scored)). With no runner, every run ends as failed within 30 minutes.

- **Evaluators** (`/api/v2/observability/evaluators`): the built-in evaluators, which are compiled into ACP, and the organization's custom evaluators. `metadata.name` is the evaluator's identifier, and an evaluator has no annotations: it belongs to the organization. A custom evaluator is an LLM judge's prompt (`llm_judge`) or Python code (`code`); its `spec.type` and `spec.level` can't change, and a built-in evaluator can't change at all. While a monitor uses a custom evaluator, it can't be deleted and its settings (`configSchema`) can't change.
- **Monitors** (`/api/v2/observability/agents/<agent>/monitors?project=<project>`): a saved choice of evaluators for one agent, each with its settings. Its `metadata.annotations` name its project (`acp.choreolabs.com/project-id`) and agent (`acp.choreolabs.com/agent`), which must be the route's, and its `spec.type` can't change. A `future` monitor is for every interval from now on; it is created started, and `POST .../<monitor>/stop` and `.../start` change that. A `past` monitor is for one past time window, within the last 30 days. A monitor's settings, with each evaluator's settings filled in, may be at most 1 MiB. Deleting an agent deletes its monitors. A monitor's `status` has `latestRun`, the last run observability-controller reported for it, so a list of monitors shows each one's last run without a call to observability-controller. Its `scores` are empty for a user without `observability:score:read` and `observability:trace:read`. A past monitor's `status.state` is `Failed` once the run over its window failed. `status.nextRunTime` is when a started future monitor runs next, as its plane last reported; it is left out while the monitor is stopped, before its first run ends, and once that time has passed.
- **The judge connection** (`/api/v2/observability/judge-connection`): the address and model the organization's LLM judges call, the key they send and the header it goes in, in one document named `default`. The address is an LLM provider's own, OpenAI- or Anthropic-style (`https://api.openai.com/v1`, `https://api.anthropic.com`), or an AI Gateway proxy's. `spec.apiKeyHeader` is the header the key goes in: `Authorization` for OpenAI, which sends it as a bearer token, `x-api-key` for Anthropic, or for a proxy the **Header Name** the console shows beside an LLM proxy's endpoint; left out, the saved header stays, or it is `api-key`, which the AI Gateway's LLM proxies read by default, when none is saved; the document shows it. A header the HTTP client sets itself, such as `Host` or `Content-Type`, is refused. The key, `spec.apiKey`, is kept in the module's secret store, and is never returned, logged or written to the audit log. A change without `spec.apiKey` keeps the stored key; when the address moves to another scheme, host or port, the key must be sent again. The data plane calls it only at a host its own settings list ([judge hosts](#the-evaluation-runner)).

| Permission | Allows | Roles that have it |
|---|---|---|
| `observability:evaluator:read` | List and read evaluators | ACP Admin, AI Lead, Developer, Platform Engineer |
| `observability:evaluator:create`, `observability:evaluator:update`, `observability:evaluator:delete` | Create, change and delete custom evaluators | ACP Admin, AI Lead |
| `observability:evaluator:write_code` | Needed as well to create, change or delete a `code` evaluator | ACP Admin |
| `observability:monitor:read`, `observability:monitor:create`, `observability:monitor:update`, `observability:monitor:delete` | List and read monitors and their runs; create, change and delete monitors | ACP Admin, AI Lead, Developer, Platform Engineer |
| `observability:monitor:execute` | Start and stop monitors, and run them again | ACP Admin, AI Lead, Developer, Platform Engineer |
| `observability:score:read` | Read scores from observability-controller, with their explanations; needed besides `observability:trace:read` | ACP Admin, AI Lead, Developer, Platform Engineer |
| `observability:judge:manage` | Read and set the judge connection | ACP Admin |

Every change is written to the audit log. A custom evaluator's record has its kind and a hash of its source, never the source; the judge connection's record says whether the key changed, never the key. A change to a custom evaluator or to the judge connection is refused when it can't be recorded.

## observability-controller's own database

observability-controller keeps a database of its own. `acp` never opens it, and it is never ACP's database: observability-controller refuses to start on a database that holds ACP's tables.

| It holds | Tables |
|---|---|
| The copy of the evaluation settings: custom evaluators, monitors with their evaluators and when each runs next, and judge connections | `mod_observability_copy_evaluators`, `mod_observability_copy_monitors`, `mod_observability_copy_judges`, `mod_observability_copy_state` |
| The monitor runs of the last 400 days, or as long as the traces are kept if that is longer, and each run's totals for each evaluator, span label and hour ([Run totals](#run-totals)). An ended run is marked once `acp` confirmed its report | `mod_observability_runs`, `mod_observability_run_totals` |
| The lock that lets one of several observability-controller copies schedule at a time | `mod_observability_locks` |
| The gateway keys' public keys, which the keys URL serves until each key is cancelled ([Gateway spans](#gateway-spans)) | `mod_observability_gateway_keys` |

- **SQLite, the default.** The file `controller.database_file` (`/acp/data/observability.db`), in the `observability-data` volume, which only observability-controller mounts. Use it with one observability-controller.
- **PostgreSQL.** Set `controller.database_url`, `controller.database_user` and, through `MODULE_OBSERVABILITY_CONTROLLER_DATABASE_PASSWORD_FILE`, the password. Give it a database of its own, whose tables that login owns. Several observability-controller copies can share it.
- **On Kubernetes.** [The data plane's chart](../../deployments/helm/observability-plane/README.md) keeps the SQLite file on a PersistentVolumeClaim, with one observability-controller. For more copies, set its `controller.database.url`, `controller.database.user` and `controller.database.existingSecret` to your PostgreSQL.
- **Tables.** observability-controller creates and updates its tables when it starts, with the same migration files and the same `schema_migrations` table as ACP's modules use, rendered from `modules/observability/planedb/schema/` by `make schema`. It refuses a database that is newer than its build.
- **The judge key.** The copy of a judge connection's key is stored encrypted with a key only observability-controller holds: `controller.encryption_key_file` (`/acp/signing/encryption-key`). With Compose it is made on the first start, mode 0600, in the `observability-signing` volume beside the signing key; on Kubernetes, see [the signing key](#how-the-key-is-checked). The key is never in a waiting message or a log line.
- **Back it up.** Back up the database (the `observability-data` volume, or your PostgreSQL) and the encryption key (in the `observability-signing` volume, with the signing key), but not to the same place: whoever holds both can read the stored judge keys. The settings come back from `acp` with the next full copy, but the runs and their totals are only here. The scores are in ClickHouse, with the spans ([Where a score is kept](#where-a-score-is-kept)). Without the encryption key the stored judge keys can't be read; they also come back with the next full copy. After a lost database, a past monitor runs once more and a future monitor starts again from now, and every gateway key is refused ([Gateway spans](#gateway-spans)). A restored backup holds the public keys of the gateway keys cancelled since it was made, which `acp` no longer lists, so they can't be cancelled again and the collector would accept them: before observability-controller starts, delete every row of `mod_observability_gateway_keys`, then cancel and remake every listed gateway key ([Gateway keys](ai-gateway.md#gateway-keys)).

## Monitor runs

observability-controller makes and keeps the runs. `acp` only keeps each monitor's last run report.

1. **The schedule.** Every minute, observability-controller makes a run for each started monitor that is due, from its copy. A future monitor gets a run each interval, over the time since its last run's window; a past monitor gets one run over its window. A future monitor's next run is one interval after the time it was due, so a daily monitor keeps its time of day; when that time has already passed, because observability-controller was away, it is the first such time after now. With several observability-controller copies on one database, the one that holds the lock schedules, and each run is made once.
2. **Changes.** A monitor's change reaches the schedule as a setting change. Stopping a monitor fails its waiting runs and makes no more. Starting it scores no time from before the start: the first run comes one interval later, its window begins at the start, and a run follows each interval. A shorter interval runs the monitor at once; a longer one keeps its next run time. Changing a past monitor's window, sampling rate or evaluators makes a new run.
3. **The queue.** A run waits as `pending`, is `running` while observability-controller scores it, and ends as `success` or `failed`. One run of a monitor runs at a time. A run whose observability-controller stops goes back to waiting, three times at most, or fails if its monitor was stopped meanwhile. A future monitor's run fails 30 minutes after it first started, and a past monitor's run, also a rerun of one, 6 hours after. A run that never started fails 30 minutes after it was made; then the monitor's other runs that never started fail too, and a future monitor's next run takes their windows. observability-controller scores at most 2 past monitors' runs at once, so future monitors' runs don't wait behind a big past window. A monitor has at most 5 runs waiting.
4. **Reading runs.** observability-controller serves a monitor's runs to the user's token, as it serves traces: `GET <controllerUrl>/api/v1/monitors/<monitorId>/runs` and `GET .../runs/<runId>`, each with `projectId` and `agentId` ([API document](../../acp/modules/observability/controller/api/openapi.yaml)). Reading needs `observability:monitor:read`, the permission `acp` checks to read monitors. Each evaluator's totals show only to a token that may also read scores and traces. The organization comes from the token alone, so another organization's monitor answers 404. `acp` doesn't serve runs. The same token reads the scores ([Reading scores](#reading-scores)).
5. **Reruns.** A rerun is an `acp` request, `POST /api/v2/observability/agents/<agent>/monitors/<monitor>/runs/<runId>/rerun?project=<project>`, which needs `observability:monitor:execute` and is written to the audit log as `monitor:rerun`, with the run. `acp` passes it to observability-controller as a `run.rerun` message, which makes a new run over the same window with the same evaluators; the message sent again, as after a restart, makes no second run. observability-controller skips a rerun of a run it doesn't have, of a monitor that already has 5 runs waiting, or of a run that failed without starting once a later run covers part of its window, as that time would count twice, and logs it.
6. **Run reports.** When a run ends, observability-controller sends `acp` a `run.report`: the run, its monitor, how it ended, its time window, the error if any, and for each evaluator how many traces or spans it scored, skipped and failed and the mean score. A report always fits one message: `acp` reads at most 64 KiB from the data plane, which the report of a monitor's 50 evaluators stays under, and totals that would not fit are left out with an error that says so. It sends the report again every 15 seconds until `acp` confirms it, and a report that can't be sent doesn't hold back the others. `acp` keeps the newest report of each monitor and shows it as the monitor's `latestRun`.
7. **The next run time.** A run report also says when its monitor runs next, as observability-controller has it when it sends the report. `acp` keeps that with the last report and shows it as `nextRunTime` on a started future monitor while that time is ahead, never on a stopped or past one. Starting or stopping a monitor, or changing its interval, clears it until the next report. observability-controller owns the schedule; `acp` only shows this copy.

When one side is down:

| Down | What still works | What waits |
|---|---|---|
| `acp` | Spans are taken. Scheduled runs are made on time from the copy. Runs are read with a token that is still valid | Setting changes and reruns can't be made. Run reports wait in observability-controller's database and arrive, once each, when `acp` is back; their [alerts](#monitor-alerts) go out then |
| observability-controller | Settings are changed and reruns asked for in `acp` as usual | No runs are made or read. Each change and each rerun waits as a message; when observability-controller connects it gets the full copy and then the reruns. A future monitor then goes on with one run over the time it missed, at most a day back, or its interval if that is longer |

## Monitor alerts

A monitor can tell people when a run goes wrong. Each of its evaluators can have an alert rule: alert when the run's mean score is under a value. Alerts go to the organization's notification channels, the same channels AI Gateway budget warnings use.

- **A mean under its rule.** When a run's mean score for an evaluator is under that evaluator's rule, one notification goes to the monitor's channels. A mean at or over the rule sends nothing, and so does an evaluator that scored nothing in the run. There is no minimum number of scored traces.
- **A failed run.** A run that ends as `failed` sends one notification with its error, if the monitor has a rule on any evaluator. A run that failed because its monitor was stopped, before or while it ran, sends none. A run no runner started within 30 minutes still sends one: the monitor is on and nothing scores it. The monitor's runs waiting behind it fail with it and send none, so a runner outage sends a monitor at most one notification each 30 minutes, not one per waiting run.
- **No rule, no notification.** A monitor with no rule sends nothing, also when it has channels.
- **Once per run.** Each notification has an ID made from the monitor, the run and the evaluator, and a channel gets an ID once. A report sent again, or taken by two `acp` copies at once, alerts once. A rerun is a new run: if it still breaks the rule, it sends a new notification.
- **As long as it lasts.** A monitor sends one notification per run and evaluator for as long as a mean stays under its rule, and at most one each 30 minutes while no runner scores its runs.

**Where it is decided.** In `acp`, when a [run report](#monitor-runs) arrives. `acp` compares each evaluator's mean with its rule and queues the notifications in the same transaction that keeps the report. observability-controller decides and sends nothing: its copy of a monitor holds no rule and no channel.

**While `acp` is down.** Nothing is sent. The run report waits in observability-controller's database and is sent again every 15 seconds. When `acp` is back, the report arrives and its alerts go out then. A report that arrives after a newer run's report still alerts. Its message shows the run's own time window and end, not the time it arrived.

**What a notification says.** The monitor, the evaluator, the mean and the rule as percents, how many traces (or spans) were scored out of how many, and the run's time window and end, in UTC. The channel also shows the organization, project and agent. For a failed run it shows the error instead of the scores. Names and the error are sent as plain text: `<`, `>` and `&` are escaped, a Markdown link is split and an `@` can't mention anyone. Its event type is `observability.monitor.score_breached` or `observability.monitor.run_failed`.

```text
Subject: ACP · Observability monitor score breached: Answer quality

Monitor: Answer quality
Evaluator: Helpfulness
Mean: 72.5%, under the alert rule of 80%
Scored: 40 of 43 traces (2 skipped, 1 failed)
Traces: 16 Dec 2026, 13:00 to 14:00 UTC
Run ended: 16 Dec 2026, 14:05 UTC
Organization: default · Project: shop · Agent: support-bot
Time: Wed, 16 Dec 2026 14:05:31 UTC
Event: observability.monitor.score_breached (monitor-run:…)
```

`Time` is when `acp` queued the notification; the lines above it carry the run's own time.

### Set up alerts

1. **Add a notification channel.** An organization admin adds one in the console under **Events > Destinations**: a webhook, or a notification service such as Slack, Teams or email. Make it available to every project, or to the monitor's project.
2. **Turn events on.** Notifications are sent by the core's event dispatcher, so `EVENTS_MODE` must be `embedded` or `nats` ([configuration](configuration.md)). With events off nothing is sent and the console hides the alert settings; alerts wait in the core's outbox and go out when events are turned on, possibly late.
3. **Choose the channels and set the rules.** On the monitor's create or edit page, under **Alerts**, choose the channels and set **Alert below**, a percent, for each evaluator that should alert. The monitor's page then lists each rule next to the last run's mean. In the API, a monitor has `alertChannels` (channel names, at most 20) and each of its evaluators `alertBelow` (above 0 and at most 1; left out for no rule).

- **Permissions.** Rules and channels are part of the monitor: changing them needs `observability:monitor:create` or `observability:monitor:update`, and the change is in the monitor's audit record (`alertChannels`, and `alertRules` with each rule's value).
- **Checks.** A rule needs at least one channel. A monitor may name any channel the core's `notifications/v1` lets a module use for the project: one available to all, to the organization, or to that project. A channel deleted later is skipped when an alert is sent, and a save that names it is refused until it is removed.

## How a run is scored

A waiting run is scored by observability-controller and the evaluation runners. A runner holds no database login and opens no port: it calls observability-controller, asks for work and waits. `acp` takes no part.

1. **A runner asks.** Each runner calls `POST /runner/v1/jobs/request` on observability-controller's runner port and waits up to 50 seconds for a batch. observability-controller takes a waiting run only while a runner waits for work, at most 4 runs at once, and of them at most 2 of past monitors. A runner that sends `custom_code: false` gets no batch with a custom code evaluator while a runner that can run custom code asked for work or renewed a batch in the last 60 seconds; with no such runner it gets the batch, and answers those evaluators with an error.
2. **Batches.** observability-controller reads the run's traces from the trace store, keeps the traces the monitor's sampling rate picks (by trace ID, so a rerun picks the same ones while the rate stays the same; a rerun uses the monitor's rate at the time), and hands them out in batches of at most `controller.runner_batch_traces` traces and `controller.runner_batch_mb` MiB. A trace larger than a batch can be, or with more than 1,000 spans, is not sent to a runner: it counts as failed for every evaluator. A batch holds the run's evaluators, the traces and, for an LLM judge, the judge connection with its key. More runners score more batches at once, also of one run: one observability-controller has at most 2 batches of a run out at once, and 4 runs, so it keeps up to 8 runners busy. Because a future monitor's run stops scoring 29 minutes after its first start, and a past monitor's run 5 hours and 59 minutes after, those 2 batches limit its size: with batches of 20 traces that take a minute each, about 1,100 traces for a future monitor's run and about 14,000 for a past monitor's run. A past window with more sampled traces ends `failed` with what it scored; lower the sampling rate, or split the window into several past monitors.
3. **The runner scores.** It runs the batch's evaluators and answers with `POST .../jobs/<job_id>/result`. While it scores it calls `.../jobs/<job_id>/renew` every 30 seconds. A batch that is not renewed for 60 seconds, or that its runner reports as failed, goes to the next runner that asks; after 3 tries its traces count as failed. A renew or a result for a batch that was given to another runner, has ended or was never handed out answers `409` and changes nothing.
4. **Saving the scores.** observability-controller checks the answer, drops every row it didn't ask for (an evaluator, trace or span that wasn't in the batch, a second row for the same span, a score outside 0 to 1), cuts long text, and saves the batch's scores in ClickHouse in one insert ([Where a score is kept](#where-a-score-is-kept)). A trace evaluator that gives nothing back for a trace gets a row with the error, so a rerun replaces the earlier score; a span evaluator that gives nothing back for a trace leaves that trace's earlier span scores. A batch counts only once its scores are saved. When the save fails, it is tried again after 10 and after 30 seconds, and then the run fails.
5. **The end.** observability-controller saves the run's [totals](#run-totals) and its state, and sends `acp` the run report ([Monitor runs](#monitor-runs)). A run ends as `failed` when it had failures and no evaluator scored or skipped anything, when its scores could not be saved in ClickHouse, when it reached its time limit (30 minutes, or 6 hours for a past monitor's run) before its last batch, or when it stops for another reason with nothing scored or skipped. Its error says which, in observability-controller's own words, with counts and evaluator names only.

### Where a score is kept

Each score is a row of the `acp_scores` table in ClickHouse, in the same database as the spans. observability-controller saves it as the scorer login, which may insert into that table and do nothing else. No score is a span, and none goes through the collector. The runners never reach ClickHouse.

| Column | What it holds |
|---|---|
| `org_id`, `agent_id`, `monitor_id`, `evaluator`, `trace_id`, `span_id` | The key: the organization, the agent, the monitor, the evaluator's name in the monitor, the scored trace, and the scored span (empty for the trace's own score). An evaluator's name is its fixed key in the monitor (`latency-performance`); its display name is only a label, so changing it keeps its scores in one series. The score routes show the display name |
| `project_id` | The trace's project, so every read is scoped as a trace read is |
| `run_id`, `run_created_at` | The run that made the score, and when that run was made |
| `level` | `trace`, `agent` or `llm` |
| `score` | The score from 0 to 1; empty when the evaluator skipped or failed |
| `explanation`, `skip_reason` | The evaluator's explanation, at most 10,000 characters, or why it skipped; `error: ...` when it failed on that trace or span |
| `span_label` | The scored span's label, such as the agent's or the model's name |
| `trace_start` | When the trace started |
| `scored_at` | When the score was saved |

- **The newer run wins.** The table is a `ReplacingMergeTree` whose version is `run_created_at`. Of two rows with one key, the one from the run made later is kept, whichever was saved last; of two from one run, the one saved last. So a rerun replaces a run's scores, and a batch saved twice leaves the same rows. This also holds for a run that ended as `failed`: the scores it saved before it stopped stay, and replace the older run's scores of those traces, which the older run's score list then no longer shows. After a past monitor's window changes, traces outside the new window keep their scores, which show on the trace and in the chart per trace and per minute, and not in the summary. ClickHouse merges such rows in the background, and every read uses `FINAL`, so no read sees both.
- **How it is stored.** Rows are sorted by organization, agent, monitor, evaluator, trace and span, which every read narrows by, and stored in one part per day of the trace's start. A bloom filter on `trace_id` finds a trace's scores in the trace list and the trace's details.
- **Deleted monitors.** Every read names the monitors in observability-controller's copy, so a deleted monitor's scores are no longer shown. Its rows stay until they expire.
- **Expiry.** The table's TTL deletes a row `clickhouse.ttl_days` after its trace started, the days the spans are kept. `observability-controller migrate` sets both TTLs.
- **Deleted agents.** A deleted agent's rows are deleted with its spans, as the cleaner login ([Deleted agents](#deleted-agents)).
- **The agent's spans stay the agent's.** Every span in the trace store is counted and listed as the agent sent it, whatever its name or scope. No score is ever read from a span.

### Run totals

While it scores a run, observability-controller counts per evaluator, span label and hour of the trace's start (UTC): how many were scored, skipped and failed, and the mean score. It saves these totals in [its own database](#observability-controllers-own-database) when the run ends. A batch is counted once, after its scores are saved, also when two runners answered it.

The summary, the breakdown and the chart's points per hour, day and week are read from run totals. For one monitor and one window, only the newest run that ended as `success` counts, so a rerun's totals replace the first run's, and a rerun that fails doesn't change the totals (for the scores it saved, see [The newer run wins](#where-a-score-is-kept)). For a past monitor only its newest run that ended as `success` counts, also after its window changed. Run totals are kept with the run, also after its scores expired, for 400 days, or as long as the traces (`clickhouse.ttl_days`) if that is longer. Once an hour, observability-controller deletes the runs made longer ago that ended and whose report `acp` confirmed, with their totals; runs that wait, run or aren't confirmed stay. A window is never more than a day or one interval long, so the next run never needs a deleted one.

### Reading scores

observability-controller serves scores to the user's token, on the routes of its [API document](../../acp/modules/observability/controller/api/openapi.yaml). Each needs `observability:score:read` besides `observability:trace:read`, and answers 403 without it. The organization comes from the token alone. Every read of `acp_scores` is as the reader login and names the organization first, then the project, the agent and the monitors in observability-controller's copy.

| Read | Route | From |
|---|---|---|
| A trace's scores, under the span each scores | `GET <controllerUrl>/api/v1/traces/<traceId>/scores`, or `includeScores=true` on the span list | `acp_scores` |
| The Score column of the trace list | `includeScores=true` on `GET <controllerUrl>/api/v1/traces` | `acp_scores` |
| The trace filter by score | `minScore`, `maxScore`, `evaluator` and `scoreLevel` (`trace` or `span`) on the trace list and the export | The trace list's query, narrowed by `acp_scores` |
| One run's scores: those no later run replaced | `GET <controllerUrl>/api/v1/monitors/<monitorId>/runs/<runId>/scores` | `acp_scores` |
| A monitor's summary | `GET <controllerUrl>/api/v1/monitors/<monitorId>/scores` | Run totals |
| A monitor's chart | `GET .../scores/timeseries`, with points per `trace`, `minute`, `hour`, `day` or `week` | Run totals; points per trace and per minute from `acp_scores` |
| A monitor's breakdown by span label | `GET .../scores/breakdown` | Run totals |

A point per hour, day or week counts the whole hours the window touches, also the part of the first hour before the window; a point per trace or per minute counts only the traces that start in the window. With no `granularity`, the chart has a point per trace while it has at most 50 points, each evaluator a point of its own for each trace, else a point per minute for up to 3 hours, per hour for up to 7 days, per day for up to 28 days, and per week beyond. A window of up to 3 hours whose scores have expired is shown per hour, from the run totals.

The filter by score is part of the trace list's one ClickHouse query: a subquery on `acp_scores` keeps the traces that have a matching score. A list filtered by score pages like any other trace list: every page but the last is full, it has a total, and its cursor works only with the same filters.

### The evaluation runner

The runner is the `evaluation-runner` image ([`evaluation-job/`](../../evaluation-job/README.md)), which each release publishes beside the others. It runs evaluators' code and takes 1 GB of memory, so it is off until you turn it on. In Compose it comes with the file [`docker-compose.evaluation.yml`](../../deployments/compose/docker-compose.evaluation.yml) ([README](../../deployments/compose/README.md)), and in hybrid mode with the one in the `observability` folder: uncomment `COMPOSE_FILE=docker-compose.yml:docker-compose.evaluation.yml` in `.env`, the same line in the release bundle and in a checkout. In a checkout, build the image first, from the repository's root: `make -C evaluation-job docker-build TAG=dev`. One runner starts; `--scale evaluation-runner=3` runs three. On Kubernetes the data plane's chart runs it with `runner.enabled` ([The evaluation runner](../../deployments/helm/observability-plane/README.md#the-evaluation-runner)).

- **The runner port.** `controller.runner_listen` (`:8081`) serves the three runner routes and nothing else, and observability-controller's user port answers 404 for them. No host port publishes it, and it belongs in no Service, Ingress or proxy that carries the user API.
- **The runner token.** Every call carries it, and a wrong or missing one answers 401 with no detail. `observability-init` makes it once and keeps it: one copy in observability-controller's folder (`controller.runner_token_file`), one in the `observability-runner-files` volume that only the runners mount, owned by the runner's user, mode 0600. The runner reads it from `EVALUATION_RUNNER_TOKEN_FILE`; the user custom code runs as can't read it. It is in no `.env` and no log.
- **Changing the runner token.** Delete both token files and restart the plane.
- **A runner on another machine** needs `https` in `EVALUATION_CONTROLLER_URL`: over `http` the runner token and the judge key in each batch travel unencrypted. Inside one Compose project the address is the service name over `http`.
- **What a runner must reach.** The runner port and the judge connection's host, an LLM provider or the AI Gateway, nothing else. The runner port is on an internal network with no route out. The judge network has a route out, so a runner reaches a provider: on one machine it holds the runner and the bundled AI Gateway alone; with the plane on its own machine the gateway is elsewhere. As a second layer, allow the runner out only to the judge hosts in the firewall.
- **Judge hosts.** observability-controller hands a judge connection to the runners only when `controller.judge_hosts` allows its host and port. The list is comma separated, and each entry is one of:

  | Entry | Allows |
  |---|---|
  | `host:port`, such as `api.openai.com:443` | that host on that port |
  | `*.example.com:443` | any subdomain of `example.com`, at any depth, on that port; not `example.com` itself, and never an IP address |
  | `*` | every host and port |

  A `*` anywhere else (`a.*.com:443`, `*a.com:443`, `*:443`, or a wildcard with no port) stops observability-controller at start, naming the entry. The name is compared as typed, lower-cased, and never looked up; an address with no port has its scheme's, 80 or 443. A run whose judge connection names another host fails, and its error names the host to add. Unset, every LLM judge fails; built-in and custom code evaluators still run. Whoever runs the plane sets it, not `acp`: the platform admin on a shared plane, the organization on its own plane. With Compose it is in `observability.yaml`, which lists the bundled gateway, `default-default.gateway.localhost:19080`, `api.openai.com:443` and `api.anthropic.com:443`: add another provider's host there, change the gateway's host when you change `GATEWAY_HOST`, and in hybrid mode name the gateway's host as the plane reaches it. The Helm chart lists OpenAI and Anthropic.
- **Allowing every host.** Use `*` only on a plane that serves one organization; observability-controller logs a warning at start when it is set. Whoever may set a judge connection can then make the runner call any address the runner reaches, internal ones included, and read the answer in the run's errors. Judge calls follow no redirect: a judge address that answers with a redirect fails that item, so a run never calls a host the list doesn't hold.
- **Proxies.** Judge calls don't use `HTTPS_PROXY`: the process that calls the judge starts without the proxy variables. The runner's calls to observability-controller use no proxy either.

### When a part is down

| Down | What happens |
|---|---|
| Every runner | Runs that never started wait, and fail 30 minutes after they were made, or sooner when an older run of their monitor fails that way. A run that started fails at its own deadline: 30 minutes after its first start for a future monitor, 6 hours for a past one. Health says no runner asked for work ([Health](#health)) |
| A runner, during a batch | The batch goes to another runner after 60 seconds. Its scores are counted once |
| observability-controller's database | No run is made or scored. Score reads, the Score column and the filter by score answer 500; traces are still read without scores |
| The trace store | The run stops and is taken again, three times at most; then it fails. A batch whose scores can't be saved is tried three times in 40 seconds; then the run fails with an error that names the store, and no totals double. Rerun it |
| observability-controller | No run is scored. A run it held goes back to waiting when it is back, three times at most, until its time limit from its first start |
| `acp` | Runs are scheduled and scored as usual, with the judge key of the copy. Only the run report waits, and arrives when `acp` is back |

## Deleted agents

Deleting an agent deletes its monitors in the same transaction, also while the module is off; if that step fails, the module deletes them when it handles `agent.deleted`. It also writes an `agent.deleted` message for the data plane: the core records `agent.deleted` with the delete and redelivers it to the module up to 10 times and drops a delivery still pending or failed after 7 days ([events](modules.md#events)); once written, the message waits for the data plane however long it is away. observability-controller gets the message over [the channel](#the-channel-to-acp), deletes the agent's monitors, runs and totals from its own database and the agent's scores and spans with the cleaner login, and confirms the message; a delete that fails is tried again, after 5 seconds at first and up to every 5 minutes, and stays unconfirmed until it works. While no observability-controller is connected, the messages wait. Without a cleaner login, observability-controller still deletes the agent's monitors, runs and totals, but doesn't confirm the message: it waits in `acp` until a cleaner login is set, and a deleted agent's spans and scores stay until then or until they expire, with no score shown once its monitors are gone.

## Health

`acp module health observability` shows the shared plane. Neither of its workloads, `observability-controller` for the shared plane and `observability-plane` for connected planes, is required, so the status stays `ok` while no plane is connected; its `channel` line says whether the shared plane's [channel](#the-channel-to-acp) is open: `connected`, or `not connected` with the number of messages that wait, or `no shared plane`. A connected plane's report is kept with that plane and shows on `GET /api/v2/observability/plane`, with whether its channel is open; it never changes the shared plane's health. The collector opens no channel, so it isn't listed as a workload; the detail names it from observability-controller's last report by its newest span (`"otel-collector": "newest span 12 s ago"`), says when observability-controller last downloaded good the public keys that check user tokens, ACP's with file login or the identity provider's, counting from observability-controller's start until the first download (`"keys": "fetched, or observability-controller started, 4 s ago"`), or says there is no report yet. Until those keys arrive, reads answer 503. The detail also says when an evaluation runner last asked observability-controller for work (`"evaluation-runner": "a runner asked for work 12 s ago"`) and how many runs wait (`runsWaiting`), with a note when runs wait and no runner has asked in the last 2 minutes ([How a run is scored](#how-a-run-is-scored)). The rest of the detail is that report, sent over the channel every 30 seconds: the store, whether it answered, its newest span of the last day and how long ago the keys were last fetched (`keysAgeSeconds`), with a note when the report is stale, when the keys weren't fetched in the last 10 minutes, or when no span arrived for a day. Reports hold aggregates only, never span content or a store's error text.

## TLS to acp's internal port

observability-controller reaches `acp`'s internal port (`9243`) over TLS only, for [the channel](#the-channel-to-acp), and refuses a channel URL that is not `wss://`. It checks `acp`'s certificate against the system's trust store and the host the channel URL names, unless `controller.core_insecure_skip_verify` is `true`.

`acp` makes its own internal certificate, self-signed for `localhost`. So on one machine, the stack's `docker-compose.yml` sets `controller.core_insecure_skip_verify` to `true` on `observability-init`, and observability-controller skips the check, as the AI Gateway does; observability-controller logs a warning once at start when it skips it. The traffic stays encrypted, but observability-controller can't tell `acp` from another server at that address.

If observability-controller logs that `acp` doesn't accept its credential (after a database reset, for example), rerun the credential step, then restart observability-controller: `docker compose up -d observability-credential && docker compose restart observability-controller`. Hybrid mode has no credential step: make a new credential on ACP's machine, put it in the folder's `.env`, and run `docker compose up -d --wait --force-recreate observability-controller` there.

In [hybrid mode](#hybrid-mode), where the channel leaves the machine, the check is on:

- Put a CA-signed certificate that names the host in observability-controller's channel URL (`controller.channel_url`, or `controller.core_host` when that stands for it) into `acp`'s `INTERNAL_SERVER_CERT_DIR` (`cert.pem`, with any intermediates, and its key in `key.pem`), in step 1. With `acp`'s own self-signed one, observability-controller can't connect and stands by.
- For a certificate from your company's CA, put the CA's PEM file in a folder and name it in the folder's `.env` as `OBSERVABILITY_CORE_CA_DIR`.

## Before exposing the data plane beyond localhost

The collector's two ports and observability-controller listen on `127.0.0.1` only. Before agents, gateways or browsers on other machines reach them, put TLS in front of all three, since every request carries a span key, a gateway key or a user token as a bearer token, and rate limit them: the collector caps request size but not request rate, and observability-controller has no rate limit. Add the console's origin to `CONSOLE_ORIGINS` in `.env`, which observability-controller's allowed origins follow on one machine.

## Accepted gaps

- Expiry is checked with no clock leeway: a 90-day key can be refused up to 30 seconds early when the clocks differ.
- While `acp` is down, spans are accepted, also after the collector or observability-controller restarts: span keys are checked with observability-controller's own public key. No new span key can be made. observability-controller keeps the keys that check user tokens in memory only, so after it restarts while `acp` is down reads answer 503 until it downloads them; reading needs `acp` anyway, since the console and amctl ask it where an agent's traces are.
- While observability-controller is down, spans are refused once the collector's keys are 5 minutes old.
- A span key can't be revoked: it works until it expires, or until observability-controller's signing key changes, which ends every span key.
- The collector keeps observability-controller's public keys for 5 minutes: a key the keys URL stops serving, such as while the module is off, is accepted until then, or until `otel-collector` restarts.
- A user token reads traces and runs until it expires (8 hours with file login), even after the user loses the permission to.
- With no evaluation runner, each run fails within 30 minutes of being made, with an error that says no runner started it.
- A runner must reach one observability-controller: a batch is held in the memory of the copy that handed it out, so with several copies behind one address a renew or a result can reach a copy that answers `409`, and the batch is scored again. The data plane's chart refuses `runner.enabled` with `controller.replicas` above 1.
- A monitor's summary and breakdown count whole hours: a window that starts or ends inside an hour takes that hour's totals whole.
- A score's explanation can quote the trace it scores. Whoever has `observability:score:read` reads it; the permission is given with `observability:trace:read` in every built-in role.
- When the secret store can't give a judge key as `acp` sends a judge connection, observability-controller keeps the judge connection it has until that connection is saved again or observability-controller connects again; `acp` logs it once each time.
- A deleted agent's key works until it expires; spans it sends after the delete are kept until the TTL removes them, and only someone who may read the organization's traces and knows the agent's ID can read them.
- On one machine, observability-controller doesn't check `acp`'s internal certificate: the stack's `docker-compose.yml` skips the check, and only hybrid mode makes it ([TLS to acp's internal port](#tls-to-acps-internal-port)).
- After an organization moves to another plane, the plane it left keeps its traces and accepts the span keys it signed until they expire. A connected plane stops serving the organization's reads when it hears of the move; the shared plane serves every organization, so it still serves the traces left there to a user of that organization who knows its address. Deleting an agent deletes its spans only on the plane that serves its organization now: spans on a plane the organization left stay until that plane's TTL removes them.
- After the module is turned off, a running data plane serves reads until `acp` has refused observability-controller's channel twice in a row, a few seconds after it starts with the module off, and the collector accepts span keys for up to 5 minutes more; while `acp` is down or can't be reached, nothing is refused, since only its answer says the module is off.

## The trace store

The store is ClickHouse. Its users are defined in [`store/clickhouse/users.xml`](../../acp/modules/observability/store/clickhouse/users.xml) and log in only from loopback or a private network. `observability-controller init` writes a copy for the bundled ClickHouse, and the setup SQL for your own, from that file: both grant on `clickhouse.database` and hold password hashes only. Each login is held by one container: the reader, the cleaner and the scorer by observability-controller, the writer by the collector and the migrator by the schema step.

| Login | May |
|---|---|
| `acp_migrator` | Create and change the tables |
| `acp_writer` | Insert spans |
| `acp_reader` | Read spans and scores, read-only |
| `acp_scorer` | Insert scores, nothing else |
| `acp_cleaner` | Delete spans and scores |

## Turn it off

Take `observability` out of `COMPOSE_PROFILES` in `.env`, then stop the data plane and start the stack again (`make up` for the second line in a checkout):

```bash
docker compose --profile observability rm -sf observability-controller otel-collector clickhouse
docker compose up -d --wait
```

`up` recreates `acp` with the module off, since both follow the same list. A whole-stack `down` would also restart the gateway controller, which counts budget spend from zero ([Spend and restarts](../../deployments/compose/README.md#spend-and-restarts)). A plain `docker compose up --remove-orphans` leaves the data plane running, since Compose doesn't count a service of a profile that is off as an orphan. With `ACP_MODULES` in `.env` still listing `observability`, the module stays on with no observability-controller connected; its `channel` line says `not connected`, and its messages wait.

Turning the module off makes its operations answer `501 module_disabled` and shows the console's traces pages locked. In the Compose stack, taking it out of `COMPOSE_PROFILES` as above does it; elsewhere, leave it out of `config.yaml`'s `modules:` list (or `ACP_MODULES`) and restart `acp`.

A data plane that keeps running, such as one on another host, refuses: `acp` refuses observability-controller's channel while the module is off (the channel's address answers `404`, which observability-controller logs, since a wrong `controller.channel_url` gets the same answer), and after two refusals in a row, a few seconds after `acp` starts, observability-controller's keys URL serves no key, so the collector answers 401 to every span key once its keys are 5 minutes old, or at once after `docker compose restart otel-collector`, and observability-controller answers 503 to every read. Once `acp` opens the channel again, which observability-controller tries at least every 10 seconds, both serve again with no restart. observability-controller refuses the same way while `acp` doesn't accept its credential, such as after a database reset. The module's waiting messages and observability-controller's credential stay while it is off. Spans and scores stay in ClickHouse until the TTL (`clickhouse.ttl_days`, 30 days) removes them; `make reset` deletes them with the rest of the stack's data (the bundled ClickHouse's only).
