# AMP Lite user guide

How to install and run AMP Lite and register your agents. AMP Lite is a development preview of WSO2 Agent Manager without OpenChoreo, and it is not production-ready. To work on AMP itself, see the [developer guide](developer-guide.md).

## What you get

| Part | What it does | Default address |
|---|---|---|
| Agent Manager (`amp`) | Console, REST API and MCP server | http://localhost:9000 |
| AI Gateway | Agent traffic, LLM and MCP calls | port 19080 |
| ThunderID (Compose only) | Sign-in through an identity provider, and agent identities | http://thunder.amp.localhost:8080 |

Your agents run wherever you host them. You register them in AMP, which gives each one an identity and a token. Agents send LLM, MCP and A2A calls through the AI Gateway. This preview stores no traces; tracing will return as an optional module.

![AMP Lite architecture](amp-lite/architecture.png)

## Install

There are two ways to install a release. Both need Docker with Compose v2, because the AI Gateway runs in containers.

| | Installer | Docker Compose |
|---|---|---|
| Where | A Linux VM, a Mac, or Windows through WSL2 | Anywhere Docker runs |
| How `amp` runs | As a service on the machine (systemd or launchd) | In a container |
| What else runs | The AI Gateway, in Docker | The AI Gateway and ThunderID, in Docker |
| Sign-in | File sign-in | File sign-in, or ThunderID |
| Memory | About 50 MB for `amp`, plus the gateway | About 1 GB for the stack |

### With the installer

Linux and WSL2:

```bash
curl -fsSL https://github.com/wso2/agent-manager/releases/latest/download/install.sh | sudo sh
```

macOS:

```bash
curl -fsSL https://github.com/wso2/agent-manager/releases/latest/download/install.sh | sh
```

It checks Docker and the other requirements first, then installs `amp` as a service, starts the gateway next to it and prints the console's address. Running it again upgrades. [deployments/vm](../deployments/vm/README.md) covers its settings, where it puts things, Windows (WSL2), everyday commands and uninstalling.

### With Docker Compose

Each release attaches a Compose bundle pinned to that release's images. Replace `<version>` with the release you want:

```bash
curl -fsSLO https://github.com/wso2/agent-manager/releases/download/amp/v<version>/wso2-agent-manager-standalone-<version>.tar.gz
tar xzf wso2-agent-manager-standalone-<version>.tar.gz && cd standalone
cp .env.example .env
docker compose up -d --wait
```

On macOS with Colima, unpack it inside your home folder. Colima shares only your home folder with its VM, so the stack can't read its files from anywhere else, such as `/tmp`.

The first start takes a few minutes while images download and ThunderID is set up. Later starts take under a minute. `.env` pins the release's images, so keep the copy step. Free host ports 8080, 9000, 9243 and 19080 first, or change them in `.env`; the API and ThunderID ports also appear in `amp.yaml`, so change them in both. [deployments/standalone](../deployments/standalone/README.md) covers the stack in detail.

## Settings

AMP's settings are in `amp.yaml`: in the `standalone` folder for Compose, or where the installer put it (`/etc/amp/amp.yaml` on Linux). The [configuration reference](amp-lite/configuration.md) lists every key. Environment variables override the file. Restart AMP after a change: for Compose, `docker compose restart amp-api` (a mounted file's change doesn't make `docker compose up -d` recreate the container), and for settings `amp-init` writes into ThunderID's or the gateway's configuration, such as users and public URLs, `docker compose up -d --force-recreate amp-init amp-api`; for the installer, see [deployments/vm](../deployments/vm/README.md#everyday-operations).

Passwords, client secrets and the encryption key are generated on the first start and kept: you don't set them. To choose one yourself, set it in `amp.yaml` (for example `amp: {admin_password: ...}`) before the first start; a value you set always wins.

## Run amp commands

`amp` has commands for secrets and modules (`amp secret show admin-password`, `amp module health ai-gateway`, …). Run them where AMP runs:

- **Compose:** `docker compose exec amp-api amp <command>`, from the `standalone` folder.
- **Installer on Linux:** `sudo -u amp env AMP_CONFIG=/etc/amp/amp.yaml AMP_DATA_DIR=/var/lib/amp amp <command>`.
- **Installer on macOS:** the command the installer printed, with `<command>` in place of `secret show admin-password`.

## Choose a database

AMP stores its data in SQLite by default. To use PostgreSQL with Compose, start the stack with the bundled database before the first start: `COMPOSE_PROFILES=postgres` in `.env` and `-f docker-compose.yml -f docker-compose.postgres.yml` on every `docker compose` command (or `make up DB=postgres` from a source checkout). For your own PostgreSQL, set the `db:` block in `amp.yaml`.

The API creates and migrates its tables on every start. Switching databases later does not copy data across.

## Sign in

Open the console (http://localhost:9000 by default) and sign in as `admin`. The password is generated on the first start; show it with:

```bash
amp secret show admin-password
```

run as [Run amp commands](#run-amp-commands) shows.

A new install has no projects. Create one with **Add project** before you register an agent.

### How sign-in works

`auth.mode` in `amp.yaml` decides it, and both install ways start with `file`.

**`file` (the default).** The API checks the password against a users file and issues its own tokens, so no identity provider is involved. The file is generated from the admin password and `amp.default_users`: by `amp-init` on every Compose start, and by the installer on every run. It is generated, not edited: change the accounts in `amp.yaml`, because anything written into the file by hand is overwritten. Passwords are stored as bcrypt hashes; the file holds every operator's hash, so treat it as a secret.

A session lasts 8 hours (`FILE_AUTH_TOKEN_TTL`). There is no refresh token, so the console returns to the sign-in page when it ends rather than renewing.

#### Adding users

`amp.default_users` holds the accounts besides `admin`, comma separated, as `username:password` or `username:password:admin`. The suffix picks the role:

```yaml
amp:
  default_users: "dev:dev-password, lead:lead-password:admin"
```

| Entry | Role |
| --- | --- |
| `dev:dev-password` | Developer |
| `lead:lead-password:admin` | Agent Manager Admin |

Developer covers day-to-day work: full control of projects, agents and LLM proxies. It can read and connect to MCP servers and LLM providers but not create them, and it cannot touch organization settings, identity providers, gateways, roles or groups. Admin holds everything.

Apply the change by regenerating the users file: with Compose, `docker compose up -d --force-recreate amp-init amp-api`; with the installer, run it again.

Neither username nor password may contain a comma or a colon. The other two roles the platform defines, AI Lead and Platform Engineer, aren't reachable in file mode, which has no role management; they need `idp`, where you assign them in the console after the user first signs in.

**`idp`.** Sign-in goes to an identity provider, which is what a shared or production deployment should use: accounts, sessions and password policy are then the identity provider's rather than a file on the host. File mode is aimed at local and single-operator installs.

With Compose, set `auth.mode: idp` to sign in through the bundled ThunderID; the key set the API checks tokens against follows the mode. `amctl` and the MCP endpoints sign in through the identity provider, so they need `idp`. The installer does not install ThunderID, so on an installer machine `idp` means [another identity provider](../deployments/standalone/README.md#connecting-another-identity-provider).

To sign the API, `amctl` and MCP clients in through another OpenID Connect provider, set `idp.issuer` and `idp.audience`; its tokens must carry `ouId` and `ouHandle`. See [Connecting another identity provider](../deployments/standalone/README.md#connecting-another-identity-provider).

## Register an agent

1. In the console, open a project, click **New agent**, enter a name and click **Register**.
2. The **Setup Agent** panel opens with an API key already generated, valid for 90 days. To change that, pick another **Token Duration** and click **Regenerate**. The key is shown only once; reopen the panel later with **Set up agent** on the agent's page to generate a new one.

You can also get a key with `POST /api/v1/agents/{agent}/token?project={project}`, or with the `create_external_agent` tool on the MCP server, which registers the agent and returns its key in one step.

The [samples](../samples) folder has ready-to-run agents. Their tracing steps need a trace store, which this preview does not run.

## Route LLM and MCP calls through the gateway

Add LLM providers and MCP servers in the console, then attach them to an agent. The agent calls them through the AI Gateway, which checks the agent's key, applies guardrails and token or cost limits, and keeps the provider keys out of your agent.

Providers and servers you pick while registering an agent are attached in the background, so the agent appears before they are ready. The agent's **Configure** page says while they are being set up, and shows the error if setting one up fails; the gateway keeps retrying. Over the API, send them in the Agent document you `POST` to `/api/v1/agents` as `spec.extensions.ai-gateway.modelConfig` and `spec.extensions.ai-gateway.mcpConfig`, and read each one's state (`pending`, `ready` or `failed`) from `GET /m/ai-gateway/agents/{agent}/configurations?project={project}`. Deleting an agent also removes its gateway keys and routes in the background; until that is done, a new agent with the same name in the project is refused.

The gateway is the `ai-gateway` module. Its API is at `/m/ai-gateway/...` (for example `GET /m/ai-gateway/llm-providers`, which takes the org from the token), beside the core's `/api/v1`, and its permissions are the `amp:ai-gateway:<resource>.<action>` scopes, such as `amp:ai-gateway:llm-providers.read`.

### Turn the gateway off

The gateway is installed when AMP first starts, and you can switch it off and on without a restart:

```bash
amp module disable ai-gateway
amp module enable ai-gateway
amp module health ai-gateway
```

Run `amp` the way [Run amp commands](#run-amp-commands) shows for your install. While it is off, its console pages, API and scopes are gone, an agent registered with LLM providers or MCP servers is refused, and its data is kept; your choice survives restarts. `amp module uninstall ai-gateway --purge` deletes its data. In this preview the gateway controller restarts in a loop while the gateway is off, and the gateway runtime keeps serving its last configuration; after `enable` it connects again on its next restart. `amp module health ai-gateway` lists each gateway and whether it is connected.

## Command line

`amctl` is the command-line client for the Agent Manager API. See [cli](../cli).

## Everyday operations

For an installer machine, see [deployments/vm](../deployments/vm/README.md#everyday-operations). For Compose, run these from the `standalone` folder:

| Task | Command |
|---|---|
| Stop, keeping data | `docker compose down` |
| Start again | `docker compose up -d --wait` |
| Follow logs | `docker compose logs -f` (or name a service, such as `amp-api`) |
| See what's running | `docker compose ps` |
| Delete everything, including users and data | `docker compose --profile postgres down -v` |

### Upgrade

**Installer:** run it again. It replaces `amp`, migrates the database as `amp` starts, and keeps `amp.yaml`, the data and the generated secrets.

**Compose:** download and unpack the new bundle in a new folder, and copy your `amp.yaml` changes into it. Make its `.env` from the new bundle's `.env.example`, which pins the new release's images, and carry over only the settings you changed yourself, such as ports or `COMPOSE_PROJECT_NAME`; copying the old `.env` whole would keep the old images. Then stop the old stack and start the new one with `docker compose up -d --wait`. Keep the same `COMPOSE_PROJECT_NAME`, so the new stack uses the same data volumes, including the generated secrets. The API migrates the database on start.

Releases that stored traces also ran OpenSearch. Its data volume, `<COMPOSE_PROJECT_NAME>_opensearch-data` (by default `amp-lite_opensearch-data`), is no longer part of the stack, so `docker compose down -v` leaves it behind. Back it up if you want the old traces, then remove it with `docker volume rm amp-lite_opensearch-data`.

A Compose stack created before the stack moved its settings to `amp.yaml` (it kept fixed secrets in `.env`) can't read its stored secrets with the generated key; start it once with `docker compose down -v`, which deletes its data.

### Rotate the encryption key

Stored secrets are sealed with the encryption key, generated on the first start.

1. Show the current key with `amp secret show encryption-key`, and generate a new one with `openssl rand -hex 32`.
2. In `amp.yaml`, set the new key and keep the old one (comma-separate it from any older keys already there):

   ```yaml
   encryption:
     key: <new key>
     key_previous: <current key>
   ```

3. Restart AMP.

New secrets are sealed with the new key, and each existing one is resealed the next time it is updated. Keep the old keys in `encryption.key_previous`: a secret sealed with a key that is no longer listed can't be read.

### Back up

Stop AMP before copying its data, and keep the generated secrets with it: without the encryption key, stored secrets can't be read.

- **Installer:** `/var/lib/amp` (Linux) or `~/Library/Application Support/amp` (macOS), and `amp.yaml`.
- **Compose:** the Docker volumes named after `COMPOSE_PROJECT_NAME` (default `amp-lite`): the AMP database (SQLite or PostgreSQL), `amp-secrets`, ThunderID's database and the gateway's state, and your `amp.yaml`.

## Troubleshooting

- **A port is already in use:** with Compose, change the matching `*_PORT` setting in `.env` (and in `amp.yaml` for the API and ThunderID ports); with the installer, run it again with a free `AMP_*_PORT`, and if that is the API port, also update `server.public_url` in `amp.yaml`, which the installer writes only once.
- **`thunder-setup` fails with `can't open '/amp/thunder/entrypoint.sh'`:** Docker can't see the bundle's folder. On macOS with Colima, move the `standalone` folder inside your home folder.
- **`thunder.amp.localhost` or `*.gateway.localhost` doesn't resolve:** browsers resolve `*.localhost` to 127.0.0.1 themselves, but some command-line tools and agent runtimes don't. Add the names to `/etc/hosts`, or call `localhost:19080` with a `Host: default-default.gateway.localhost` header.
- **The installer stops before installing:** it checks Docker, Compose v2, root on Linux and systemd on WSL2 first, and says which is missing; see [deployments/vm](../deployments/vm/README.md#troubleshooting).

## Limits of this preview

- Only external agents are supported. Hosted agents (builds and deployments) are not available; they have no API routes. Evaluation (evaluators, monitors, scores and alerts) is not part of Lite and has no API routes. No traces are stored.
- Each organization has one internal environment, which the console doesn't show.
- It is not production-ready: there is no high availability, and TLS is up to you.
- Sign-in is file-based by default, which suits local and single-operator installs. Use `auth.mode: idp` for anything shared; see [How sign-in works](#how-sign-in-works).
