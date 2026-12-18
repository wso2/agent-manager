# AMP 2.x with Docker Compose

Runs AMP 2.x with Docker Compose, with no Kubernetes, Helm or ingress controller ([deployments/helm/amp](../helm/amp/README.md) is the Kubernetes counterpart). Every service publishes its own port, and the AI Gateway fronts agent traffic.

| Service | What it is | Default URL |
|---|---|---|
| `amp-api` | Agent Manager API and console | http://localhost:9000 |
| `amp-api` (internal) | Gateway control plane (WebSocket, self-signed TLS) | https://localhost:9243 |
| `gateway-runtime` | AI Gateway (agent traffic) | http://default-default.gateway.localhost:19080 |

Startup, in order:

1. `amp-init` (the `amp-api` image, `amp init ai-gateway … fileauth …`) generates the secrets nothing sets (client secrets, the admin password) into the `amp-secrets` volume and writes the file sign-in accounts from `amp.yaml`. On the first run it also creates the gateway's registration token in the `gateway-config` volume, and keeps all of these afterwards.
2. `amp-api` (`amp serve`) migrates the core's and every module's tables on SQLite (on PostgreSQL it checks the schema instead), starts each module that is on, and, with file sign-in, gives the trial organization (`DEFAULT_ORG_*`) its `default` environment if needed. The `ai-gateway` module, on by default, then registers the default gateway (its `default_gateway_*` settings in `amp.yaml`) with the token from step 1 ([how the default gateway registers itself](../../docs/platform/ai-gateway.md#how-the-default-gateway-registers-itself)).
3. `gateway-config` (the `gateway-controller` image, `gateway/render.sh`) renders the gateway's `config.toml` from `gateway/config.toml.tmpl` with that token and its service's environment (`GATEWAY_CONTROLPLANE_URL`, `GATEWAY_CONTROLPLANE_INSECURE`, `GATEWAY_AMP_JWKS_URL`, `GATEWAY_HOST`). On the first run it also creates the gateway's admin password, encryption key and listener certificate, and keeps them afterwards. Every file is the gateway user's (10001), readable by it alone.
4. `gateway-controller` connects to `amp-api` with that token and receives its APIs.

The stack runs no identity provider; [ThunderID](#thunderid-for-development-and-ci) is an overlay for development and CI.

The base stack keeps no traces. `COMPOSE_PROFILES=observability` in `.env` adds the observability data plane, whose OTel collector agents send spans to directly, with your own ClickHouse, or a bundled one for a trial with `BUNDLED_CLICKHOUSE=1`: see [Traces](#traces).

## Run

From a release bundle (this folder, unpacked), the images are already pinned in `.env.example`. Each release attaches the bundle as a `.tar.gz` and as a `.zip`; on Linux and macOS:

```bash
mkdir -p -m 700 secrets
cp .env.example .env
docker compose up -d --wait
```

On Windows, with Docker Desktop, unpack the `.zip` (`Expand-Archive`) and run the same in PowerShell:

```powershell
Copy-Item .env.example .env
docker compose up -d --wait
```

To run the stack on images you build yourself, for example on a Red Hat UBI base, set `AMP_API_IMAGE` (and either of `GATEWAY_CONTROLLER_IMAGE`, `GATEWAY_RUNTIME_IMAGE`) in `.env`. [image/](image) has the Dockerfile that builds the `amp` image from a release's `amp` binary, and what any `amp` image must provide.

Each file configures one thing:

| File | Configures | Read by |
|---|---|---|
| [`amp.yaml`](amp.yaml) | Agent Manager (the control plane) and each module's settings | `amp-init`, `amp-api` |
| `.env` (optional, from [`.env.example`](.env.example)) | What Compose runs: the optional modules, the bundled gateway and ClickHouse, images, host ports and host names | Compose |
| [`observability.yaml`](observability.yaml) | The observability data plane: its trace store, and who may read traces | `observability-init` |
| [`gateway/`](gateway) | The bundled gateway's own configuration templates | `gateway-config` |

Every key `amp.yaml` takes is in the [configuration reference](../../docs/platform/configuration.md); a value can be a `${env:...}` or `${file:...}` reference. Every value in `.env` has a default. `amp-api` gets only `AMP_CONFIG`, `AMP_DATA_DIR`, `AMP_MODULES` and the `STACK_*` values `amp.yaml` reads with `${env:STACK_...}`, so most ports and hosts changed in `.env` reach it. The API port also appears in `amp.yaml` (`server.public_url`), so change it there too.

### Modules and bundled workloads

The AI Gateway is always on. `COMPOSE_PROFILES` in `.env` names the optional modules, comma-separated, and each name both starts that module's containers and turns the module on in `amp-api` (as `AMP_MODULES`):

| `COMPOSE_PROFILES` | Adds |
|---|---|
| `observability` | Traces: the OTel collector, observability-controller and, with `BUNDLED_CLICKHOUSE=1`, the bundled ClickHouse ([Traces](#traces)) |
| `ai-hub` | The API portals MCP proxies are published to, and the subscriptions they send by webhook (subscription plans are core resources); no containers, portals are added in the console |

`amp.yaml` lists every module with its settings; under Compose its `modules:` list is replaced by that one, and a module that is off keeps its settings unused. `AMP_MODULES` in `.env` replaces the whole list, for tests (`none` for none).

The bundled gateway runs for a first run and can be left out once you bring your own: `BUNDLED_GATEWAY=0` stops it (the AI Gateway module stays on, so your own gateways still connect; also set `default_gateway_name` in `amp.yaml` to empty so none is registered). The bundled ClickHouse is off unless `BUNDLED_CLICKHOUSE=1`, for a trial; otherwise `observability.yaml` names your own. `make up` from a checkout runs it unless `.env` sets `BUNDLED_CLICKHOUSE`. A stack with the AI Gateway module off needs `BUNDLED_GATEWAY=0` as well: the controller has nothing to connect to, exits and restarts, so `docker compose up --wait` fails on it. [amp-core](#amp-core-no-ai-gateway) does this for you.

From a source checkout, `make up` at the repository root builds the Agent Manager images and starts the whole stack; `make dev-up` instead runs the API from source under air (hot reload, via `docker-compose.dev.yml`, built without the embedded console) and the console with `make console` on :3000 (Vite, hot reload). `make help` lists the rest (`down`, `logs`, `reset`, …). Without make, run this from `deployments/compose`:

```bash
docker compose -f docker-compose.yml -f docker-compose.build.yml up -d --build --wait
```

`docker-compose.build.yml` builds the Agent Manager images from the checkout; release bundles leave it out.

The stack needs Docker Compose v2.26.0 or later, with Docker Engine 26.0 or later: the bundled ClickHouse mounts a volume's `subpath`, which older Compose refuses (v2.24 and before) or ignores (v2.25), and Compose reads it even while observability is off.

Sign in to the console (http://localhost:9000, served by `amp-api`) as `admin` with the password `admin`. To choose your own, set `amp.admin_username` and `amp.admin_password` in `amp.yaml` before the first start (a changed username applies to file sign-in only).

`amp secret list` names the generated secrets; they live in the `amp-secrets` volume and are kept across restarts. To choose a secret instead, set it in `amp.yaml` (for example `amp: {admin_password: ...}`, or a `${file:...}` reference); a set value always wins.

The console's settings are `console:` keys in `amp.yaml` (`CONSOLE_<NAME>` fills the `$NAME` of the same name in the console's `config.js`); which of its pages run comes from the modules that are on (`GET /api/v1/config`), and a page of a module that is off shows locked. Behind a reverse proxy, set `server.public_url` to the public origin, and set `CONSOLE_ORIGINS` in `.env` to the console's origin so observability-controller accepts its trace reads (it defaults to `http://localhost:AMP_API_PORT` and the development console, `http://localhost:CONSOLE_PORT`).

An environment variable of a setting's name still wins over `amp.yaml`, so a setting given on `amp-api`'s `environment:` in an overlay overrides the file.

`auth.mode` decides how sign-in works and ships as `file`: the API checks the password against `/amp/fileauth/users.yaml` (`file.auth_users_path`) and issues its own tokens, with no identity provider involved. `amp-init` regenerates that file on every start from the admin password and `amp.default_users`, so edit `amp.yaml` and restart rather than the file itself. Sessions last `file.auth_token_ttl` (8 hours) and are not renewed.

File mode suits local and single-operator installs. It has no identity provider, so users, groups, roles, profiles and agent identities are off: the console hides them and the API answers their routes with 409 `IDENTITY_PROVIDER_REQUIRED`. For anything shared, set `auth.mode: idp` to hand sign-in to [an identity provider](#connecting-an-identity-provider); the key set the API validates tokens with follows the mode, and with ThunderID (`idp.provider: thunderid`, the default) those features come on. The MCP endpoints need `idp` too; `amctl` signs in either way, with `amctl login --username admin` in file mode.

Agent Manager keeps no table of organizations: a request's organization is the one its token names (`ouId`, `ouHandle`). File sign-in names a trial organization, `default.org_ou_id` (`00000000-0000-0000-0000-000000000001`) with handle `default.org_handle`, and the bundled gateway is registered to it. Switching to an identity provider starts in the provider's own organization, which gets its default environment on its first request and has no gateway until one is registered for it; the trial organization's projects, agents, secrets and gateway stay in the database under the trial id and come back if `auth.mode` returns to `file`. Treat the first run as a trial. An organization's handle should not change once it is in use.

### Starting with an identity provider

The bundled gateway is registered to file sign-in's trial organization. A stack that signs in through an identity provider from its first start can register it to the provider's organization instead:

1. Find the provider's organization id, the `ouId` its tokens carry. For the [development ThunderID](#thunderid-for-development-and-ci) it is `01900000-0000-7000-8000-000000000001`; for your own ThunderID it is the id of the organization unit your users belong to (its console, `GET /organization-units`, or the `ouId` claim of one of its tokens).
2. Before the first start, set the sign-in mode and the default organization in `amp.yaml`; the gateway is registered in the default organization:

   ```yaml
   auth:
     mode: idp
   default:
     org_ou_id: 01900000-0000-7000-8000-000000000001   # the provider's organization id
   ```

3. Start the stack (`make up THUNDER=1` for the development ThunderID, `make up` for a provider outside the stack), sign in through the provider, and check that **Infrastructure → Gateways** lists *Default AI Gateway* as active.

This works only before the bundled gateway has registered elsewhere. After a trial with file sign-in its registration token belongs to the trial organization, and pointing it at another organization leaves the gateway unregistered: the gateway module keeps retrying and logs "its token's prefix belongs to another token". Register a new gateway for the provider's organization from the console instead (**Add gateway**), and leave the bundled one out with `BUNDLED_GATEWAY=0` in `.env` and an empty `default_gateway_name` in `amp.yaml`.

### Connecting an identity provider

With `auth.mode: idp`, `idp.issuer` names the OpenID Connect provider operators sign in through (with the [ThunderID overlay](#thunderid-for-development-and-ci) and no `idp.issuer`, it is that ThunderID). The API trusts that provider's tokens: it finds the provider's key set through its discovery document (`<issuer>/.well-known/openid-configuration`; a `KEY_MANAGER_JWKS_URL` you set wins, so remove one that names ThunderID's keys), accepts its issuer and the audiences in `idp.audience`, and advertises it to MCP clients as their authorization server.

```yaml
auth:
  mode: idp
idp:
  provider: oidc                               # any OpenID Connect provider; thunderid is the default
  issuer: https://idp.example.com/realms/amp   # exactly as its tokens' iss claim names it
  audience: amp-api                            # the aud its tokens name for AMP, comma-separated
platform:
  admin_ou_id: 0190a000-0000-7000-8000-0000000000aa   # your platform organization's ouId
```

The provider's access tokens must be RS256-signed JWTs that carry:

- `ouId`: the organization's id, a UUID that never changes. It becomes the organization's id in AMP; a new `ouId` is a new, empty organization.
- `ouHandle`: the organization's handle. Traces are found by it, so it should not change either.
- `scope`: the `amp:*` permissions, space-separated.

Most providers add such claims with a mapper or a post-login action; one organization can be a fixed value on the client. `platform.admin_ou_id` (`PLATFORM_ADMIN_OU_ID`) has no default with another provider: until it is set, the cross-organization routes refuse everyone. Register the bundled gateway to the same `ouId` as in [Starting with an identity provider](#starting-with-an-identity-provider).

With `idp.provider: oidc` the console signs in through the provider with the authorization code flow and PKCE. Register in the provider:

- A public client, `amp-console-client` by default (`CONSOLE_AUTH_CLIENT_ID` changes it), with redirect URI and post-logout redirect URI `<console origin>/login`, such as `http://localhost:9000/login`.
- The scopes the console requests: `openid profile email` and every `amp:*` permission (`CONSOLE_AUTH_SCOPES` changes the list). Add `offline_access` if your provider needs it to issue refresh tokens; without them the user signs in again when the access token expires.
- `CONSOLE_AUTH_EXTRA_PARAMS` (query-string form, such as `audience=amp-api`) for a provider that picks the API a token is for from an authorize parameter.

The console shows the pages the access token's `scope` allows, and the organization its `ouHandle` names. Users, groups, roles and profiles are administered in ThunderID, so with `idp.provider: oidc` their pages and routes are off, as are ThunderID agent identities: those work only with a ThunderID (`idp.provider: thunderid`): your own, set up with the clients `amp init thunder` writes, or the overlay below. Agent Manager stops managing ThunderID agent identities once you switch an existing deployment from `thunderid` to `oidc`: deleting an agent afterwards leaves its identity and credential in ThunderID. Before you switch, revoke each such agent's credentials and check that each revocation succeeded, then delete the agents; deleting an agent removes its ThunderID identity only if ThunderID can be reached at that moment, and the agent is deleted even when it cannot. Otherwise, after you switch, remove any agent identities left in ThunderID yourself. Agent identities come from an identity provider an organization registers for them, in the console.

### ThunderID for development and CI

[`.github/compose/thunder.yml`](../../.github/compose/thunder.yml) adds ThunderID to the stack, as the e2e suites and the console's ThunderID sign-in need. It is CI's test infrastructure, kept outside this folder and the release bundle, with ThunderID's own configuration beside it in `.github/compose/thunder/`; the agent-identity module will bundle ThunderID later. From a source checkout, `make up THUNDER=1` (or `make dev-up THUNDER=1`) starts the stack with it, and `make thunder-restart` and `make thunder-reset` restart it or wipe its data. Without make, from this folder:

```bash
docker compose -f docker-compose.yml -f docker-compose.build.yml -f ../../.github/compose/thunder.yml up -d --build --wait
```

| Service | What it is | Default URL |
|---|---|---|
| `thunder` | ThunderID identity provider | http://thunder.amp.localhost:8080 |

With the overlay, `amp-init` also writes Agent Manager's ThunderID bootstrap resources (its clients, users, roles and resource servers) from `amp.yaml`: public URLs, client IDs and secrets, default users; scope lists and role grants come from Agent Manager's own permission catalog. `thunder-setup` then renders ThunderID's own configuration from its service's environment (`THUNDER_PORT`, `THUNDER_PUBLIC_URL`, the `CONSOLE_ORIGINS` browsers may call it from; its admin account is the fixed `admin` user, with Agent Manager's admin password), and runs ThunderID's setup when that or amp-init's bootstrap differs from the one last applied. A rerun is additive: it updates AMP's clients, roles and settings and keeps everything else in ThunderID's database. It also sets the admin password to the one in `amp-secrets` again. `amp-api` starts once ThunderID is up, and the bundled gateway also trusts ThunderID's tokens for agent identities.

ThunderID's public URL, the issuer of its tokens, is `THUNDER_PUBLIC_URL` in `.env` (default `http://THUNDER_HOST:THUNDER_PORT`, `thunder.amp.localhost:8080`); ThunderID, `gateway-config` and `amp-api` (`thunder.base_url` in `amp.yaml`, as `STACK_THUNDER_PUBLIC_URL`) all take it from there, and `amp-api` dials it at `thunder.resolve_to_host`. `THUNDER_IMAGE` replaces its image. To sign in through it, set `auth.mode: idp` in `amp.yaml`, as [docs/testing.md](../../docs/testing.md#running-the-suites-that-need-a-stack) shows; `.env` doesn't reach `amp-api`. amp-core doesn't run with the overlay.

### amp-core (no AI Gateway)

`make up-core` builds the core binary (`DISTRIBUTION=amp-core`: organizations, projects, agents, sign-in, tokens, no modules) and starts it without `gateway-config`, `gateway-controller` and `gateway-runtime`; `amp-init` writes no gateway registration token. It adds `docker-compose.core.yml` and runs as its own Compose project, `amp-core`, so its data stays apart from the full stack's. Both use the same ports, so run one at a time. `make down-core` and `make reset-core` stop it. The console shows only the pages the core serves. Without make, from this folder:

```bash
docker compose -p amp-core -f docker-compose.yml -f docker-compose.build.yml -f docker-compose.core.yml up -d --build --wait
```

### Smoke test

`make smoke` (or `make smoke-core`) runs `scripts/smoke.sh amp|amp-core` against the running stack: sign-in, the core API, which operations the distribution serves and which answer `501 module_disabled`, the console, its `config.js` and the modules `GET /api/v1/config` lists. `scripts/smoke.sh amp-off` checks the full stack started with `AMP_MODULES=none`. It reads ports from the environment or `.env`, the admin password from `AMP_ADMIN_PASSWORD` or the running `amp-api`, and needs `auth.mode: file`.

### Traces

Set `COMPOSE_PROFILES=observability` in `.env` (or run `COMPOSE_PROFILES=observability make up`) and start the stack: the observability data plane starts, and the observability module is on. Add `BUNDLED_CLICKHOUSE=1` to `.env` for the bundled ClickHouse, or name your own in `observability.yaml`. Its settings are in [`observability.yaml`](observability.yaml). Agents send spans over OTLP/HTTP to the OTel collector at `http://localhost:4318` (`AMP_OTLP_PORT`), with their span key, which observability-controller signs, as `Authorization: Bearer`, and the console and `amctl` read them from observability-controller at `http://localhost:9098` (`AMP_OBSERVABILITY_CONTROLLER_PORT`) with the user's token; both are published on 127.0.0.1 only, and `amp-api` is in neither path. observability-controller also schedules monitor runs and serves them, from a database of its own: a SQLite file in the `observability-data` volume, or your PostgreSQL (`controller.database_url` in `observability.yaml`). `make smoke-observability` checks it. `make down` and `make reset` stop it with the rest.

To use your own ClickHouse, set its URL as `clickhouse.url` in `observability.yaml`, leave `BUNDLED_CLICKHOUSE` unset in `.env`, and apply the setup SQL `make observability-store-setup` prints once. [Traces](../../docs/platform/observability.md) has the steps, and covers reading traces, how the collector checks keys, rotating the signing key and turning it off.

To score monitor runs, add an evaluation runner: uncomment `COMPOSE_FILE=docker-compose.yml:docker-compose.evaluation.yml` in `.env` and start the stack again. That adds [`docker-compose.evaluation.yml`](docker-compose.evaluation.yml); it is a file of its own because the runner runs evaluators' code and takes 1 GB of memory. The release bundle runs the released runner image. In a checkout, build it first from the repository's root, `make -C evaluation-job docker-build TAG=dev`; `make up` reads the same line. Add `--scale evaluation-runner=3` to run more runners. The runner asks observability-controller for work on its runner port, 8081, which no host port publishes, with the runner token `observability-init` makes; judge calls go to the AI Gateway, the one host `controller.judge_hosts` lets runs call (the file sets it to `${GATEWAY_HOST}:19080`; a proxy with a virtual host of its own needs that host added there). [Evaluation](../../docs/platform/observability.md#how-a-run-is-scored) has the rest.

For production, run the data plane in hybrid mode, on its own machine, from [`observability/`](observability/), on your own ClickHouse, apart from Agent Manager: set `AMP_MODULES=ai-gateway,observability` here, leave `observability` out of `COMPOSE_PROFILES`, and give `amp.yaml` the data plane's two addresses. [Hybrid mode](../../docs/platform/observability.md#hybrid-mode) has the steps.

### PostgreSQL

SQLite is the default database, and `amp-api` migrates it on start. The stack bundles no PostgreSQL: to use your own, create its tables from [`db/postgres/schema.sql`](db/postgres/schema.sql) and set the `db:` block in `amp.yaml` to a login that only reads and writes data. [db/postgres/README.md](db/postgres/README.md) has the steps. Agent Manager never changes a PostgreSQL schema, and refuses to start against one that doesn't match its build. Switching does not copy data between the two.

On macOS with Colima, keep this folder inside your home folder: Colima shares only that with its VM, and the bind mounts come up empty anywhere else.

### Store secrets in OpenBao

Stored secrets are sealed into the database by default. To keep them in a standalone OpenBao server instead:

1. On OpenBao, enable a KV v2 mount for this deployment, install the policy in `openbao-policy.hcl` next to this README, and create an AppRole whose tokens carry it. Keep the token TTLs short; AMP renews the token and logs in again before it expires:

   ```bash
   bao secrets enable -path=secret kv-v2
   # For a custom mount, replace secret/ in all three KV policy paths before installing.
   bao policy write amp-api openbao-policy.hcl
   bao auth enable approle
   bao write auth/approle/role/amp-api token_policies=amp-api token_ttl=1h token_max_ttl=24h secret_id_num_uses=0
   bao read -field=role_id auth/approle/role/amp-api/role-id
   ```

2. Put a secret ID in `secrets/openbao-secret-id` next to `amp.yaml`. The secret ID lets anyone who reads it log in to OpenBao as AMP, so create the file readable by its owner only (`0600`) from the start, never world-readable. The folder is git-ignored and mounted read-only into `amp-init` and `amp-api` at `/run/secrets`; a read-only mount does not restrict who can read the file on the host.

   ```bash
   write_secret_id() (
     set -eu
     umask 077
     mkdir -p secrets
     # An earlier Docker run may have created this directory as root.
     if [ ! -O secrets ]; then sudo chown "$(id -u):$(id -g)" secrets; fi
     if [ "$(uname -s)" = Linux ]; then
       sudo chgrp 1000 secrets
       chmod 0710 secrets
     else
       chmod 0700 secrets
     fi
     tmp=$(mktemp secrets/.secret-id.XXXXXX)
     trap 'rm -f "$tmp"' EXIT
     chmod 0600 "$tmp"
     "$1" write -f -field=secret_id auth/approle/role/amp-api/secret-id > "$tmp"
     grep -q '[^[:space:]]' "$tmp"
     if [ "$(uname -s)" = Linux ]; then sudo chown 1000:1000 "$tmp"; fi
     mv -f "$tmp" "secrets/$2"
   )
   write_secret_id bao openbao-secret-id
   ```

   Run the function directly in Bash. Stop if it fails. It creates a private file in the same directory and replaces the destination only after the command succeeds and returns a nonempty ID. On Linux, UID 1000 owns the file and GID 1000 can traverse the directory. The installer owns the directory and can replace the file during rotation.

3. Uncomment the OpenBao block in `amp.yaml`. Set `kv_mount` to the mount enabled in step 1. For example, a mount named `team-a` requires `team-a/data/amp/*`, `team-a/destroy/amp/*` and `team-a/metadata/amp/*` in the policy. Leave `auth/` and `sys/` paths unchanged.

   ```yaml
   secret:
     vault_provider: openbao
   openbao:
     addr: https://openbao.example.com:8200
     auth_method: approle
     approle_role_id: YOUR_ROLE_ID
     approle_secret_id_file: /run/secrets/openbao-secret-id
     kv_mount: secret
   ```

4. For a new stack, run `docker compose up -d`. If the stack is already running, run `docker compose up -d --force-recreate --no-deps amp-api` after changing the vault settings. The API reads `amp.yaml` at startup, and editing the mounted file alone leaves the running API on its previous provider.

   Monitor `GET /healthz/vault` separately after startup. The database readiness probe at `/healthz` makes no vault requests, so a vault outage leaves unrelated traffic available. A vault check failure returns 503, for example when the server is sealed, the mount is incompatible, or the active token lacks the tested credential permissions. A 200 response can come from a cached token even after renewal and login fail, until its lease expires. The check does not test `renew-self` or guarantee that the next login will succeed.

`addr` must be reachable from inside the container and use `https://`; plain `http://` is accepted only for `localhost`. For a disposable development server on the host (`http://host.docker.internal:8200`), also set `allow_insecure_http: true` under `openbao:`; it sends credentials unencrypted.

AMP reads the secret ID file at each AppRole login. Rotate the ID before its TTL or use limit runs out.

1. Keep the old ID or its accessor in secure storage for rollback and revocation. Run `write_secret_id bao openbao-secret-id` from step 2 again. If it fails, stop and keep the old ID active.
2. Restart `amp-api` to clear its token cache or wait for a fresh AppRole login. Confirm a successful login with the replacement in the vault audit log for each API instance. If login fails, restore the previous file securely and keep the old ID active.
3. Only after every instance has logged in with the replacement, revoke the old ID using its accessor at `auth/approle/role/amp-api/secret-id-accessor/destroy`.

For development you can use a fixed token instead: leave out `auth_method` and the `approle_*` keys and set `token: "${file:/run/secrets/openbao-token}"`, creating that file with the same permissions. AMP never renews a fixed token, so when it expires, replace the file and restart `amp-api`. [database-schema.md](../../docs/platform/database-schema.md#standalone-openbao) covers how values are stored and switching back to the local vault.

### Store secrets in HashiCorp Vault

HashiCorp Vault works the same way as OpenBao, under its own provider name `hcvault` and an `hcvault:` block. Follow the OpenBao steps above with these changes:

1. Use the `vault` CLI, and install `hcvault-policy.hcl` next to this README as the policy. On Vault Enterprise or HCP Vault Dedicated, run the commands in the namespace AMP will use (for example `export VAULT_NAMESPACE=admin`).

   ```bash
   vault secrets enable -path=secret kv-v2
   # For a custom kv_mount, change the secret/ prefix in all three KV paths first.
   vault policy write amp-api hcvault-policy.hcl
   vault auth enable approle
   vault write auth/approle/role/amp-api token_policies=amp-api token_ttl=1h token_max_ttl=24h secret_id_num_uses=0
   vault read -field=role_id auth/approle/role/amp-api/role-id
   # Define only the write_secret_id function from OpenBao step 2 above.
   write_secret_id vault hcvault-secret-id
   ```

   Use `write_secret_id vault hcvault-secret-id` for rotation as well. Stop on any failure and confirm fresh logins before revoking the old ID.

2. Set the block in `amp.yaml`. Leave `namespace` out on Vault Community Edition:

   ```yaml
   secret:
     vault_provider: hcvault
   hcvault:
     addr: https://vault.example.com:8200
     namespace: admin
     auth_method: approle
     approle_role_id: YOUR_ROLE_ID
     approle_secret_id_file: /run/secrets/hcvault-secret-id
     kv_mount: secret
   ```

For a highly available Vault cluster, point `hcvault.addr` at the active node or at an endpoint that forwards requests to it server-side. AMP treats redirects from standby nodes as errors.

`addr`, `allow_insecure_http`, the fixed `token` alternative and secret ID rotation work as for OpenBao.

#### Retire the OpenBao reader

Changing the writer does not copy existing values. Switch every API instance to `hcvault` and keep `openbao` in `secret.vault_readers` with cleanup permissions. Wait for old writers and in-flight writes to finish. Re-save each credential with its value or rotate it through the owning resource.

Run this read-only query on the primary AMP database across all organizations. It counts credentials and outstanding jobs, including jobs that reference OpenBao as their staging target.

```sql
SELECT
  (SELECT COUNT(*) FROM secrets WHERE provider = 'openbao') AS remaining_credentials,
  (SELECT COUNT(*) FROM secret_jobs
   WHERE provider = 'openbao' OR staged_provider = 'openbao') AS remaining_jobs;
```

If credentials remain, identify the resources that still need a rewrite without reading secret values.

```sql
SELECT org_id, owner_kind, owner_id
FROM secrets
WHERE provider = 'openbao';
```

Let the worker finish cleanup and investigate any jobs that keep retrying. Remove `openbao` from `secret.vault_readers` only when both counts are zero. Restart the API instances and verify `/healthz/vault` before retiring the old credentials.

## Spend and restarts

The bundled gateway keeps what it has counted (budget spend and request costs) in the gateway controller's memory. When the controller restarts, the counters start from zero: a Block budget counts again from zero, while the console adds the new spend to what it was given before, so it shows more than the gateway enforces against. For spend that survives restarts, run Redis and turn on `[redis]` in the gateway's `config.toml` (`APIP_GW_REDIS_ENABLED`, `APIP_GW_REDIS_ADDRESS`).

## Host names

Browsers resolve `*.localhost` to 127.0.0.1, so the public URLs above work from the host. Inside Docker, curl and some other clients also pin `*.localhost` to loopback, so containers call each other by service name (`amp-api`, `gateway-runtime`).

## Stop and reset

```bash
docker compose down        # keep data
docker compose down -v     # delete all data, including the SQLite database
make down / make reset     # the same, whatever COMPOSE_PROFILES says now
```

## Files

- `secrets/` — files `amp.yaml` reads by `${file:/run/secrets/...}` reference, such as the OpenBao or HashiCorp Vault token; git-ignored.
- `docker-compose.yml` — every service: Agent Manager, the bundled gateway, and the optional modules' containers in their profiles.
- `amp.yaml` — Agent Manager's settings, read by `amp-init` and `amp-api`.
- `.env.example` — what Compose runs, images, ports and host names; copy to `.env` to change them.
- `observability.yaml` — the observability data plane's settings, read by `observability-init`.
- `observability/` — the observability data plane in hybrid mode, apart from Agent Manager, for production: its `docker-compose.yml` and `.env.example`.
- `docker-compose.build.yml` — builds the Agent Manager and observability images from the checkout (`make up`). Not in the release bundle.
- `docker-compose.evaluation.yml`, `observability/docker-compose.evaluation.yml` — add an evaluation runner, which scores monitor runs, to the stack and to the data plane in hybrid mode, once `COMPOSE_FILE` in `.env` names them.
- `docker-compose.dev.yml` — runs the API from source under air (`make dev-up`). Not in the release bundle.
- `docker-compose.core.yml` — the amp-core binary, without the gateway (`make up-core`). Not in the release bundle.
- `db/postgres/schema.sql` — the PostgreSQL tables, generated by `make schema`; [db/postgres/README.md](db/postgres/README.md) explains how to apply it.
- `scripts/smoke.sh`, `scripts/smoke-observability.sh` — the smoke tests (`make smoke`, `make smoke-observability`).
- `gateway/config.toml.tmpl` and `gateway/render.sh` — the gateway's `config.toml`, its `gateway-runtime.toml` (the same with the policy engine's tracing on, which `gateway-runtime` reads with the `observability` profile), and the `gateway-config` service that renders them.
- `gateway/model_prices.json` — LLM pricing data for the gateway's cost policies.
