# ACP user guide

How to install and run ACP and register your agents. ACP (Choreo AI and Agent Management, the AI and Agent Control Plane) is a development preview of Choreo Agent Manager rebuilt without OpenChoreo, and it is not production-ready. To work on ACP itself, see the [developer guide](developer-guide.md).

## What you get

| Part | What it does | Default address |
|---|---|---|
| ACP (`acp`) | Console, REST API and MCP server | http://localhost:9000 |
| AI Gateway | Agent traffic, LLM and MCP calls | port 19080 |

Your agents run wherever you host them. You register them in ACP, which gives each one an identity and a token. Agents send LLM, MCP and A2A calls through the AI Gateway. To read their traces on the agent's **Traces** page, switch on the observability module; see [Traces](platform/observability.md).

![ACP architecture](platform/architecture.png)

## Install

ACP runs on Docker from one Compose bundle, or on [Kubernetes](#install-on-kubernetes) from a Helm chart. Each release is a product: the platform with a set of modules on by default. The first is Choreo AI Gateway, so its bundle and chart are named `choreo-ai-gateway`.

Requirements:

- Docker Compose v2.26.0 or later, with Docker Engine 26.0 or later: Docker Engine on Linux, Docker Desktop 4.29 or later on macOS and Windows, or Colima on macOS. Check with `docker version` and `docker compose version`.
- About 1 GB of free memory.
- Free ports 9000, 9243 and 19080, or change them in `.env`.

Replace `<version>` with the release you want.

Linux and macOS:

```bash
curl -fsSLO https://github.com/wso2/agent-manager/releases/download/choreo-ai-gateway/v<version>/choreo-ai-gateway-<version>.tar.gz
tar xzf choreo-ai-gateway-<version>.tar.gz && cd choreo-ai-gateway-<version>
cp .env.example .env
mkdir -p secrets
docker compose up -d --wait
```

Windows, in PowerShell:

```powershell
Invoke-WebRequest -Uri https://github.com/wso2/agent-manager/releases/download/choreo-ai-gateway/v<version>/choreo-ai-gateway-<version>.zip -OutFile choreo-ai-gateway-<version>.zip
Expand-Archive choreo-ai-gateway-<version>.zip -DestinationPath .
Set-Location choreo-ai-gateway-<version>
Copy-Item .env.example .env
docker compose up -d --wait
```

- The first start takes a few minutes while images download. Keep the copy step: `.env` pins the release's images.
- On macOS with Colima, unpack the bundle inside your home folder. Colima can't read files from anywhere else.
- In Windows PowerShell, type `curl.exe` for the `curl` commands in this guide. To see which ports are taken, run `Get-NetTCPConnection -State Listen -LocalPort 9000,9243,19080`.
- If you change the API's port, change it in both `.env` and `config.yaml`.
- To use your own images, set `ACP_IMAGE`, `GATEWAY_CONTROLLER_IMAGE` or `GATEWAY_RUNTIME_IMAGE` in `.env`; see [building the `acp` image](../deployments/compose/image/README.md).

[deployments/compose](../deployments/compose/README.md) covers the stack in detail.

## Install on Kubernetes

Each release also publishes a Helm chart, which runs ACP (one replica, on SQLite) and the bundled AI Gateway. You need Kubernetes 1.27 or later with a default StorageClass, Helm 3.8 or later, and `kubectl`.

```bash
helm install acp oci://ghcr.io/wso2/agent-manager/helm-charts/choreo-ai-gateway --version <version> -n acp --create-namespace --wait
kubectl -n acp get secret acp-admin -o jsonpath='{.data.password}' | base64 -d; echo
kubectl -n acp port-forward svc/acp 8080:8080 9243:9243
```

Then sign in at http://localhost:8080 as `admin` with that password.

To upgrade, run `helm get values acp -n acp -o yaml > my-values.yaml`, then `helm upgrade acp oci://ghcr.io/wso2/agent-manager/helm-charts/choreo-ai-gateway --version <new-version> -n acp -f my-values.yaml`. This keeps your settings and takes the new release's defaults; `--reuse-values` would keep the old image.

To switch on a module, run `helm upgrade acp <chart> --version <installed-version> -n acp --reuse-values --set modules.ai-hub.enabled=true`. For your own images, exposing the console, removing the release and every value, see [the chart's README](../deployments/helm/acp/README.md). The observability module's data plane has [its own chart](../deployments/helm/observability-plane/README.md).

## Settings

ACP's settings are in `config.yaml`, in the bundle's folder; the [configuration reference](platform/configuration.md) lists every key. The gateway and the observability data plane are configured from `.env`, and `ACP_MODULES` in `.env` chooses which modules run.

| After changing | Run |
|---|---|
| `config.yaml` | `docker compose restart acp` |
| `.env` | `docker compose up -d` (a `restart` keeps the old environment) |
| Settings that `acp-init` writes, such as the file sign-in users | `docker compose up -d --force-recreate acp-init acp` |

The admin password defaults to `admin`. Other passwords and the encryption key are generated on the first start. To choose one yourself, set it in `config.yaml` (for example `acp: {admin_password: ...}`) before the first start.

## Choose a database

ACP uses SQLite by default. To use your own PostgreSQL or SQL Server (2022 or later), create the tables before the first start and set `db:` in `config.yaml`; follow the [PostgreSQL](../deployments/compose/db/postgres/README.md) or [SQL Server](../deployments/compose/db/sqlserver/README.md) steps. Switching databases later does not copy data across.

## Sign in

Open the console (http://localhost:9000) and sign in as `admin` with the password `admin`, or the one you set. A new install has no projects: create one with **Add project** before you register an agent.

`auth.mode` in `config.yaml` decides how sign-in works:

- **`file`** (the default): the API checks passwords against a users file and issues its own tokens. A session lasts 8 hours. Use it for local and single-operator installs.
- **`idp`**: sign-in goes through an identity provider. Use it for shared or production deployments; see [Connecting an identity provider](../deployments/compose/README.md#connecting-an-identity-provider).

### Adding users

In `file` mode, list the accounts besides `admin` in `config.yaml`:

```yaml
acp:
  default_users: "dev:dev-password, lead:lead-password:admin"
```

- `username:password` gets the Developer role: full control of projects, agents and LLM proxies, and use of LLM providers and MCP servers without creating them.
- `username:password:admin` gets ACP Admin, which can do everything.
- Usernames and passwords can't contain a comma or a colon.
- The AI Lead and Platform Engineer roles need `idp` mode.

Apply the change with `docker compose up -d --force-recreate acp-init acp`. The generated users file holds every operator's password hash, so treat it as a secret.

### Connecting amctl and MCP clients

`amctl` is the command-line client for the ACP API; see [cli](../cli).

**`file` mode.** Sign `amctl` in with a username and password:

```bash
amctl login --url http://localhost:9000 --name local --username admin
```

An MCP client can't discover a sign-in in this mode (the metadata endpoint answers `503` with `IDENTITY_PROVIDER_REQUIRED`), so get a token and pass it:

```bash
TOKEN=$(curl -sf -X POST http://localhost:9000/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"<password>"}' \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["access_token"])')

claude mcp add --transport http agent-manager http://localhost:9000/mcp \
  --header "Authorization: Bearer $TOKEN"
```

The token lasts 8 hours and is not renewed. When the client starts getting `401`, run `claude mcp remove agent-manager`, then get a new token and add the server again.

**`idp` mode.** `amctl login` and MCP clients open a browser to sign in, and the token refreshes itself. To add the MCP server:

```bash
claude mcp add --transport http agent-manager http://localhost:9000/mcp \
  --client-id am-mcp --callback-port 33418
```

Your identity provider needs a client with that ID and its redirect URI; see [amctl and MCP clients](../deployments/compose/README.md#amctl-and-mcp-clients).

## Register an agent

1. In the console, open a project, click **New agent**, enter a name and click **Register**.
2. With the observability module on, the **Configure instrumentation** panel opens with an API key and the steps for sending traces. The key is shown only once; see [Span keys](platform/observability.md#span-keys).

The [samples](../samples) folder has ready-to-run agents. Their traces need the observability module; see [Traces](platform/observability.md).

## Route LLM and MCP calls through the gateway

1. Add LLM providers and MCP servers in the console.
2. Deploy them through the AI Gateway: a provider from its **Deployment** tab (or `amctl llm-provider deploy`), an MCP server through an MCP proxy.
3. Attach them on the agent's **Configure** page.

The gateway checks the agent's key, applies guardrails and token or cost limits, and keeps the upstream keys out of your agent. A change to a provider's or server's upstream redeploys it, and neither can be deleted while a gateway proxy uses it.

Over the API, attach them with `POST /api/v2/agents/{agent}/model-configs?project={project}` and `POST /api/v2/agents/{agent}/mcp-configs?project={project}`. Deleting an agent also removes its gateway keys and routes.

To see what those calls cost and cap it, see [AI cost management: budgets](ai-cost-management.md).

You can also create providers, proxies, MCP servers and budgets on the gateway itself, and ACP imports them; see [Create artifacts on the gateway](platform/ai-gateway.md#create-artifacts-on-the-gateway).

### Turn the gateway off

The gateway is on by default. To turn it off, set both of these in `.env` and run `docker compose up -d --wait`:

```bash
ACP_MODULES=none   # or, for example, observability
BUNDLED_GATEWAY=0
```

LLM providers and MCP servers still work, and the gateway's data is kept. To turn it back on, remove both lines and run `docker compose up -d --wait`. While `ACP_MODULES` is set, it is the whole module list, so to use the observability module, list `observability` in it.

## Run your own gateway

Besides the bundled gateway, you can run your own, in another namespace or cluster, or on any machine with Docker. In the console, go to **Gateways** and add a self-hosted gateway: it shows the registration token and the commands, filled in. For every setting, see [Bring your own gateway](../deployments/helm/acp/README.md#bring-your-own-gateway) (Kubernetes) or the [gateway-standalone README](../deployments/compose/gateway-standalone/README.md) (Docker).

A gateway connects to ACP's internal server (port 9243) and verifies its certificate. The one ACP generates is self-signed for `localhost`, so for gateways elsewhere give it a certificate for the host they connect to: `ACP_INTERNAL_TLS_DIR` in `.env` (a folder with `cert.pem` and `key.pem`) on Docker, `internalTls.existingSecret` in the Helm chart.

## Everyday operations

Run these from the bundle's folder:

| Task | Command |
|---|---|
| Stop, keeping data | `docker compose down` |
| Start again | `docker compose up -d --wait` |
| Follow logs | `docker compose logs -f` (or name a service, such as `acp`) |
| See what's running | `docker compose ps` |
| Run an `acp` command | `docker compose exec acp acp <command>`, such as `secret show admin-password` or `module health ai-gateway` |
| Delete everything, including users and data | `docker compose down -v` (your own PostgreSQL or SQL Server is not touched) |

See also how to [rotate the encryption key](../deployments/compose/README.md#rotate-the-encryption-key) and [back up](../deployments/compose/README.md#back-up).

### Upgrade

Download and unpack the new bundle in a new folder, and copy your `config.yaml` changes into it. Make its `.env` from the new bundle's `.env.example`, which pins the new release's images, and carry over only the settings you changed yourself, such as ports or `COMPOSE_PROJECT_NAME`; copying the old `.env` whole would keep the old images. Then stop the old stack and start the new one with `docker compose up -d --wait`. Keep the same `COMPOSE_PROJECT_NAME`, so the new stack uses the same data volumes, including the generated secrets. The API migrates SQLite on start. On PostgreSQL or SQL Server, apply the schema changes the release notes list before starting the new stack.

## Troubleshooting

- **A port is already in use:** change the matching `*_PORT` setting in `.env` (and in `config.yaml` for the API's port).
- **A container fails to read a file mounted from the bundle's folder** (`config.yaml`, `gateway/`): Docker can't see the folder. On macOS with Colima, move the bundle's folder inside your home folder.
- **`*.gateway.localhost` doesn't resolve:** browsers resolve `*.localhost` to 127.0.0.1 themselves, but some command-line tools and agent runtimes don't. Add the names to `/etc/hosts`, or call `localhost:19080` with a `Host: default-default.gateway.localhost` header.

## Limits of this preview

- Only external agents are supported. Hosted agents (builds and deployments) are not available.
- Each organization has one internal environment.
- Traces, evaluators and monitors need the observability module; see [Observability](platform/observability.md).
- It is not production-ready: there is no high availability, and TLS is up to you. The Helm chart runs one replica of ACP on SQLite.
