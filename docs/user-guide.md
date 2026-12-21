# ACP user guide

How to install and run ACP and register your agents. ACP (Choreo AI and Agent Management, the AI and Agent Control Plane) is a development preview of Choreo Agent Manager rebuilt without OpenChoreo, and it is not production-ready. To work on ACP itself, see the [developer guide](developer-guide.md).

## What you get

| Part | What it does | Default address |
|---|---|---|
| ACP (`acp`) | Console, REST API and MCP server | http://localhost:9000 |
| AI Gateway | Agent traffic, LLM and MCP calls | port 19080 |

Your agents run wherever you host them. You register them in ACP, which gives each one an identity and a token. Agents send LLM, MCP and A2A calls through the AI Gateway. Agents send traces to the observability module's data plane when it runs (`COMPOSE_PROFILES=observability` in `.env`, with `BUNDLED_CLICKHOUSE=1` for a trial or your own ClickHouse in `observability.yaml`; with `ACP_MODULES` set there, as when the gateway is off, list `observability` in it too), and you read them on the agent's **Traces** page; see [Traces](platform/observability.md).

![ACP architecture](platform/architecture.png)

## Install

ACP runs on Docker, on Linux, macOS and Windows: everything, including `acp`, runs in containers from one Compose bundle. It also runs on Kubernetes from a Helm chart; see [Install on Kubernetes](#install-on-kubernetes).

Each release is a product: the platform with a set of modules on by default. The first is Choreo AI Gateway (the AI Gateway module), so its bundle and chart are named `choreo-ai-gateway`. The other modules stay available to switch on. Release versions follow `X.Y.Z`, with pre-releases named `X.Y.Z-m1` (milestones), `-alpha`, `-beta` and `-rc` (numbered from 2 when there are several, as in `-rc2`); pre-releases are marked as such on GitHub and are not for production.

Requirements:

- Docker Compose v2.26.0 or later, with Docker Engine 26.0 or later: on Linux, Docker Engine; on macOS, Docker Desktop 4.29 or later or Colima; on Windows, Docker Desktop 4.29 or later. The bundled ClickHouse mounts a volume's `subpath`. Older Compose refuses it (v2.24 and before) or ignores it (v2.25), and Compose reads it even while observability is off. The Engine needs 26.0 only to start the bundled ClickHouse. Check with `docker version` (the Engine is the `Server` version) and `docker compose version`.
- About 1 GB of free memory for the stack.
- Free host ports 8080, 9000, 9243 and 19080, or change them in `.env`.

Each release attaches a Compose bundle pinned to that release's images, as a `.tar.gz` and a `.zip`. Replace `<version>` with the release you want.

Linux and macOS:

```bash
curl -fsSLO https://github.com/wso2/agent-manager/releases/download/choreo-ai-gateway/v<version>/choreo-ai-gateway-<version>.tar.gz
tar xzf choreo-ai-gateway-<version>.tar.gz && cd choreo-ai-gateway-<version>
cp .env.example .env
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

In Windows PowerShell, `curl` is another name for `Invoke-WebRequest`; to run the `curl` commands in this guide, type `curl.exe`. To see which ports are taken, run `Get-NetTCPConnection -State Listen -LocalPort 8080,9000,9243,19080`.

On macOS with Colima, unpack it inside your home folder. Colima shares only your home folder with its VM, so the stack can't read its files from anywhere else, such as `/tmp`.

The first start takes a few minutes while images download. Later starts take under a minute. `.env` pins the release's images, so keep the copy step. If you change the API's port in `.env`, it also appears in `config.yaml`, so change it in both. [deployments/compose](../deployments/compose/README.md) covers the stack in detail.

### Use your own images

Every image in the bundle can be replaced from `.env`, for example with images built on your own base image: `ACP_IMAGE`, `GATEWAY_CONTROLLER_IMAGE` and `GATEWAY_RUNTIME_IMAGE`. The bundle carries the Dockerfile for the `acp` image in `image/`; [its README](../deployments/compose/image/README.md) shows how to build it from the release's `acp` binary on a base such as Red Hat UBI.

## Install on Kubernetes

Each release also publishes a Helm chart for the product, pinned to that release's images. It runs ACP (one replica, on SQLite, with its data on a PersistentVolumeClaim) and the bundled AI Gateway. Like the Compose bundle, it runs no identity provider: operators use file sign-in, and features that need one (users, groups, roles and profiles in the console) answer that one is required until you set `auth.mode: idp`.

Requirements: Kubernetes 1.27 or later with a default StorageClass, Helm 3.8 or later, and `kubectl`.

```bash
helm install acp oci://ghcr.io/wso2/agent-manager/helm-charts/choreo-ai-gateway --version <version> -n acp --create-namespace --wait
kubectl -n acp get secret acp-admin -o jsonpath='{.data.password}' | base64 -d; echo
kubectl -n acp port-forward svc/acp 8080:8080 9243:9243
```

Then sign in at http://localhost:8080 as `admin` with that password. Every name follows the release: release `acp` runs the Service `acp`, the Secrets `acp-*` and the gateway `acp-gateway-*` (use your release's name in the commands for another).

| Task | Command |
|---|---|
| Switch on a module | `helm upgrade acp <chart> --version <installed-version> -n acp --reuse-values --set modules.ai-hub.enabled=true` |
| Use your own `acp` image | `--set image.repository=<registry>/acp --set image.tag=<tag>` |
| Expose the console | `--set ingress.enabled=true --set ingress.host=<host> --set publicUrl=https://<host>` |
| Leave out the bundled gateway once yours connect | `--set aigw.enabled=false` |
| Upgrade to a new release | `helm get values acp -n acp -o yaml > my-values.yaml`, then `helm upgrade acp oci://ghcr.io/wso2/agent-manager/helm-charts/choreo-ai-gateway --version <new-version> -n acp -f my-values.yaml`; this keeps your settings and takes the new release's defaults, such as its image (`--reuse-values` would keep the old ones) |
| Remove it | `helm uninstall acp -n acp`; the generated Secrets and the `acp-data` volume stay, so a reinstall keeps the data |

Every value and bringing your own gateway are in [the chart's README](../deployments/helm/acp/README.md).

Each release also publishes a chart for the observability module's data plane, `<dist>-observability-plane`, such as `oci://ghcr.io/wso2/agent-manager/helm-charts/choreo-ai-gateway-observability-plane`. It runs in another namespace or cluster than ACP: you turn the module on in the product chart, make the data plane's credential once with `acp module credential`, and install the chart with ACP's internal address. Its evaluation runner, from the release's image, runs with `runner.enabled=true`. [Its README](../deployments/helm/observability-plane/README.md) shows how.

## Settings

ACP's settings are in one file, `config.yaml`, in the bundle's folder, including each module's. The [configuration reference](platform/configuration.md) lists every key, and says what goes elsewhere: the gateway and the observability data plane are configured on their own services, from `.env`, and `ACP_MODULES` in `.env` chooses which modules run. After changing `config.yaml`, restart ACP: `docker compose restart acp` (a mounted file's change doesn't make `docker compose up -d` recreate the container). After changing `.env`, such as `ACP_MODULES`, run `docker compose up -d`, which recreates the containers whose settings changed; `restart` keeps a container's old environment. For settings `acp-init` writes, such as the file sign-in users, `docker compose up -d --force-recreate acp-init acp`.

The admin password defaults to `admin`; other passwords, client secrets and the encryption key are generated on the first start and kept: you don't set them. To choose one yourself, set it in `config.yaml` (for example `acp: {admin_password: ...}`) before the first start; a value you set always wins.

## Run acp commands

`acp` has commands for secrets and modules (`acp secret show admin-password`, `acp module health ai-gateway`, …). Run them in the API container, from the bundle's folder: `docker compose exec acp acp <command>`.

## Choose a database

ACP stores its data in SQLite by default, and the API creates and migrates its tables on every start.

To use PostgreSQL, bring your own server: the bundle doesn't include one. Before the first start, create the tables from the bundle's `db/postgres/schema.sql` as the database's owner, give ACP a login that only reads and writes data, and set the `db:` block in `config.yaml` to that login. [The PostgreSQL README](../deployments/compose/db/postgres/README.md) has the steps and the privileges. ACP never changes a PostgreSQL schema, and refuses to start against one that doesn't match its release.

SQL Server works the same way: SQL Server 2025, or SQL Server 2022 at the oldest. Create the tables from the bundle's `db/sqlserver/schema.sql`, turn on the two row-versioning settings ACP needs (`READ_COMMITTED_SNAPSHOT` and `ALLOW_SNAPSHOT_ISOLATION`), and set `db.driver: sqlserver` in `config.yaml`; a host alone means PostgreSQL. [The SQL Server README](../deployments/compose/db/sqlserver/README.md) has the steps, the settings and the privileges. ACP never changes a SQL Server schema either, and refuses to start without those settings or against a schema that doesn't match its release.

Switching databases later does not copy data across.

## Sign in

Open the console (http://localhost:9000 by default) and sign in as `admin` with the password `admin`, unless you set `acp.admin_password` in `config.yaml` before the first start.

A new install has no projects. Create one with **Add project** before you register an agent.

### How sign-in works

`auth.mode` in `config.yaml` decides it, and the bundle starts with `file`.

**`file` (the default).** The API checks the password against a users file and issues its own tokens, so no identity provider is involved. The file is generated from the admin password and `acp.default_users`: by `acp-init` on every start. It is generated, not edited: change the accounts in `config.yaml`, because anything written into the file by hand is overwritten. Passwords are stored as bcrypt hashes; the file holds every operator's hash, so treat it as a secret.

A session lasts 8 hours (`FILE_AUTH_TOKEN_TTL`). There is no refresh token, so the console returns to the sign-in page when it ends rather than renewing.

#### Adding users

`acp.default_users` holds the accounts besides `admin`, comma separated, as `username:password` or `username:password:admin`. The suffix picks the role:

```yaml
acp:
  default_users: "dev:dev-password, lead:lead-password:admin"
```

| Entry | Role |
| --- | --- |
| `dev:dev-password` | Developer |
| `lead:lead-password:admin` | ACP Admin |

Developer covers day-to-day work: full control of projects, agents and LLM proxies. It can read LLM providers, MCP servers and MCP proxies and connect agents to them, but not create them, and it cannot touch organization settings, identity providers, gateways, roles or groups. Admin holds everything.

Apply the change by regenerating the users file: `docker compose up -d --force-recreate acp-init acp`.

Neither username nor password may contain a comma or a colon. The other two roles the platform defines, AI Lead and Platform Engineer, aren't reachable in file mode, which has no role management; they need `idp`, where you assign them in the console after the user first signs in.

**`idp`.** Sign-in goes to an identity provider, which is what a shared or production deployment should use: accounts, sessions and password policy are then the identity provider's rather than a file on the host. File mode is aimed at local and single-operator installs.

Set `auth.mode: idp` and `idp.issuer` to sign in through an identity provider; the key set the API checks tokens against follows the mode. The bundle runs no identity provider of its own. For any OpenID Connect provider other than ThunderID, also set `idp.provider: oidc`: the console then signs in with a standard OpenID Connect client, and the users, groups, roles, profile and ThunderID agent-identity pages are off, as they need ThunderID's admin API. See [Connecting an identity provider](../deployments/compose/README.md#connecting-an-identity-provider) for what to register in the provider. `amctl` and MCP clients work in both modes; see [Connecting amctl and MCP clients](#connecting-amctl-and-mcp-clients). In file mode `amctl` signs in with a username and password instead of a browser:

```bash
amctl login --url http://localhost:9000 --name local --username admin
```

It asks for the password; in scripts, pipe it in with `--password-stdin`. File-based login issues no refresh token, so when the session ends (8 hours by default) run `amctl login` again; it remembers the instance and the username.

### Connecting amctl and MCP clients

Both reach the API with a bearer token. The MCP endpoint at `/mcp` behaves the same in either mode; only how the client gets its token differs.

In **idp** mode the client discovers it. The API's protected-resource metadata points at the identity provider, the client opens a browser to sign in, and the token it gets back refreshes itself:

```bash
claude mcp add --transport http agent-manager http://localhost:9000/mcp \
  --client-id am-mcp --callback-port 33418
```

`--client-id` and `--callback-port` are not free choices: they match the `am-mcp` OAuth client and the redirect URI in the ThunderID bootstrap files `acp init thunder` writes. Those files register nothing by themselves: apply them with ThunderID's setup (the overlay's `thunder-setup` does this) or register the client by hand before you sign in. With another identity provider, register a client with that id and redirect URI there.

`amctl login` follows the same metadata, so it works with any OpenID Connect provider (Keycloak, Microsoft Entra ID, Okta and the like), not only ThunderID. It takes the first entry of `authorization_servers` as the issuer and looks for the provider's metadata first at the RFC 8414 location, which puts `/.well-known/oauth-authorization-server` between the host and the issuer's path (`https://idp.example.com/.well-known/oauth-authorization-server/realms/acp` for the issuer `https://idp.example.com/realms/acp`), then at the OpenID Connect location `<issuer>/.well-known/openid-configuration`. It uses a document only when its `issuer` is exactly the advertised issuer, so set `idp.issuer` to the value your provider puts in its metadata, trailing slash included.

In **file** mode there is no authorization server to discover: the API issues the tokens it accepts, so its metadata endpoint answers `503` with a JSON error whose `code` is `IDENTITY_PROVIDER_REQUIRED`, rather than send the client to a sign-in whose token would then be refused. (A plain-text `503 protected resource metadata not configured` is a different case: an `idp` deployment with no authorization server set.) Sign in with `POST /auth/login` and give the client the token:

```bash
TOKEN=$(curl -sf -X POST http://localhost:9000/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"<password>"}' \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["access_token"])')

claude mcp add --transport http agent-manager http://localhost:9000/mcp \
  --header "Authorization: Bearer $TOKEN"
```

The token carries the signed-in user's role, so the tools it can call are that user's. It lasts `FILE_AUTH_TOKEN_TTL` (8 hours) and nothing renews it: when the MCP client starts getting `401`, sign in again, run `claude mcp remove agent-manager` (the existing registration keeps the expired token, and `claude mcp add` will not replace it), then run the `claude mcp add` command again with the new token. Use `idp` mode if you would rather not.

To sign the console, the API, `amctl` and MCP clients in through another OpenID Connect provider, set `idp.provider: oidc`, `idp.issuer` and `idp.audience`; its tokens must carry `ouId` and `ouHandle`. Permissions are scopes: `acp:<resource>:<action>` for the core's and `acp:<module>:<resource>:<action>` (or `acp:<module>:<action>` for a permission with no resource) for a module's, every part snake_case, with `<module>` the module name with `-` replaced by `_`. See [Connecting an identity provider](../deployments/compose/README.md#connecting-an-identity-provider).

## Register an agent

1. In the console, open a project, click **New agent**, enter a name and click **Register**.
2. With the observability module on, the **Configure instrumentation** panel opens with an API key already generated, valid for 90 days, and the steps for sending traces with it. To change the duration, pick another **Token Duration** and click **Regenerate**. The key is shown only once; reopen the panel later with **Configure instrumentation** on the agent's page to generate a new one. With observability off, the panel and the button are left out; get a key from the API or MCP server below.

The key is the agent's span key, which the observability module's data plane signs; with observability off, agents need none. When the data plane doesn't answer, the panel says so and offers **Try again**. You can also get a key with `POST /api/v2/observability/agents/{agent}/span-key?project={project}`, or with the `create_external_agent` tool on the MCP server, which registers the agent and returns its key in one step, or a note on how to get one later. See [Span keys](platform/observability.md#span-keys).

The [samples](../samples) folder has ready-to-run agents. Their traces need the observability module's data plane; see [Traces](platform/observability.md).

## Route LLM and MCP calls through the gateway

Add LLM providers and MCP servers in the console, deploy them through the AI Gateway, then attach them to an agent. A provider is deployed by placing it on gateways (its **Deployment** tab, or `amctl llm-provider deploy`); an MCP server is fronted by an MCP proxy, which is placed on gateways. The agent calls them through the gateway, which checks the agent's key, applies guardrails and token or cost limits, and keeps the upstream keys out of your agent.

Attach them on the agent's **Configure** page once the agent is registered. Over the API, `POST` them to `/api/v2/agents/{agent}/model-configs?project={project}` and `/api/v2/agents/{agent}/mcp-configs?project={project}`. Deleting an agent also removes its gateway keys and routes in the background.

To see what those calls cost and cap it, see [AI cost management: budgets](ai-cost-management.md).

The gateway is the `ai-gateway` module. Its API is in `/api/v2` beside the core's (for example `GET /api/v2/llm-providers/{providerId}/deployments`, which takes the org from the token), and its permissions are the `acp:ai_gateway:<resource>:<action>` scopes, such as `acp:ai_gateway:llm_provider_gateway:read`. LLM providers (`/api/v2/llm-providers`, `acp:llm_provider:*`) and MCP servers (`/api/v2/mcp-servers`, `acp:mcp_server:*`) are the core's and work with the gateway off; a provider's gateway settings (`/api/v2/llm-providers/{providerId}/gateway-config`) and MCP proxies (`/api/v2/mcp-proxies`) are the gateway's. A change to a provider's or server's upstream redeploys it wherever the gateway serves it, and neither can be deleted while a gateway proxy uses it.

### Scenario: keep customer details away from the model

A support team's agent answers customer messages with a model. Customer email addresses and phone numbers must not reach the model, and a runaway agent must not flood the provider. You set both rules in the console; the agent's code doesn't change.

Before you start, add an LLM provider, [register an agent](#register-an-agent) and attach the provider on the agent's **Configure** page; the [quick start](../deployments/quick-start/README.md) walks through all three. Copy the example `curl` command shown when you attach it: it holds the agent's endpoint and API key, and the key is shown only once.

**Mask customer details for this agent**

1. On the agent's **Configure** page, click the model configuration to open it, then click **Add guardrail**.
2. Choose **PII Masking Regex** (listed as `pii-masking-regex` if the console can't reach the online policy catalogue), turn on **Email** and **Phone**, and click **Add**.
3. Click **Save**.

**Cap the requests to the provider**

1. Go to **Models** > **LLM providers** and open the provider.
2. On the **Rate Limiting** tab, stay on **Provider Level**, open **Request Counts** and turn it on.
3. Set **Quota (requests)** to `3`, **Duration** to `1` and **Unit** to **Minute(s)**, and click **Save**. A low quota makes the limit easy to see.

**See it work**

In the `curl` command, replace the message with `Customer maya@example.com, phone 415-555-0100, asks about a refund.` and run it.

- The model receives `Customer [EMAIL_0000], phone [PHONE_0001], asks about a refund.` If its reply repeats a placeholder, the gateway puts the real value back, so your agent still reads the real details.
- Run it three more times within a minute. The fourth request gets `429` with `Message throttled out`; add `-i` to see the `Retry-After` header. The quota is shared by all agents that use the provider.

### Create artifacts on the gateway

You can also create LLM provider templates, LLM providers, LLM proxies and MCP servers directly on the gateway, through its management API. The gateway sends each one to ACP, which shows it as managed by the gateway: only its description is editable. An MCP server created for a project can't be edited at all, as ACP refuses any change to a project's MCP proxy with 409 `PROJECT_OWNED`. The rules are in [Artifacts created on a gateway](platform/ai-gateway.md#artifacts-created-on-a-gateway).

The management API isn't published outside the stack, and the controller's image has no `curl`, so these commands run `curl` in a throwaway container that shares the gateway controller's network. `gw` hands the admin password to that container as an environment variable, which keeps it off the command line. Run them from the bundle's folder:

```bash
export GW_PASS=$(docker compose exec -T gateway-controller cat /acp/gw/admin-password | tr -d '\r\n')
gw() { docker run --rm -i -e GW_PASS --network container:$(docker compose ps -q gateway-controller) curlimages/curl:8.23.0 -s --variable %GW_PASS --expand-user 'admin:{{GW_PASS}}' -H 'Content-Type: application/yaml' "$@"; }
GWM=http://localhost:9090/api/management/v1
```

**An LLM provider template.** The gateway holds only the fields that read the model and the token counts from a call, so that is all ACP gets. It appears among the templates when you add an LLM provider.

```bash
gw -X POST $GWM/llm-provider-templates --data-binary @- <<'EOT'
apiVersion: gateway.api-platform.wso2.com/v1
kind: LlmProviderTemplate
metadata:
  name: custom-template
spec:
  displayName: Custom Template
  version: v1.0
  requestModel: {location: payload, identifier: $.model}
  responseModel: {location: payload, identifier: $.model}
  promptTokens: {location: payload, identifier: $.usage.prompt_tokens}
  completionTokens: {location: payload, identifier: $.usage.completion_tokens}
  totalTokens: {location: payload, identifier: $.usage.total_tokens}
  remainingTokens: {location: header, identifier: x-ratelimit-remaining-tokens}
EOT
```

**An LLM provider.** Put your own OpenAI key in `upstream.auth`. The `api-key-auth` policy becomes the provider's API-key security in ACP, so the keys you create on its **API Keys** tab work on the gateway, in the `X-API-Key` header. It shows on the **LLM Providers** page within a few seconds.

```bash
gw -X POST $GWM/llm-providers --data-binary @- <<'EOT'
apiVersion: gateway.api-platform.wso2.com/v1
kind: LlmProvider
metadata:
  name: openai-on-gw
spec:
  displayName: OpenAI on GW
  version: v1.0
  template: openai
  context: /openai-on-gw
  upstream:
    url: https://api.openai.com/v1
    auth:
      type: api-key
      header: Authorization
      value: Bearer <your OpenAI key>
  accessControl:
    mode: deny_all
    exceptions:
      - {path: /chat/completions, methods: [POST]}
      - {path: /models, methods: [GET]}
  policies:
    - name: api-key-auth
      version: v1
      paths:
        - {path: /*, methods: ['*'], params: {in: header, key: X-API-Key}}
EOT
```

**An LLM proxy.** A proxy belongs to a project: its `gateway.api-platform.wso2.com/project-id` annotation names an ACP project, by name or ID. Replace `my-project` with one of yours. It calls the provider above with one of the provider's API keys. Its `api-key-auth` policy works as the provider's does: callers send a key in `X-API-Key`, and you create those keys on the gateway: `gw -X POST $GWM/llm-proxies/openai-proxy-on-gw/api-keys -H 'Content-Type: application/json' -d '{"name": "my-key"}'`. A key created in ACP for a proxy a gateway created doesn't reach that gateway. Without the policy, anyone who can reach the gateway can call the proxy on the provider's key. ACP refuses the proxy with `project "<name>" does not exist in ACP` when the project is missing, and with `LLM provider "<id>" does not exist in ACP` when the provider is. The console has no page for LLM proxies yet; `GET /api/v2/llm-proxies?project={project}` lists a project's proxies, with `status.managed` set on the ones a gateway created.

```bash
gw -X POST $GWM/llm-proxies --data-binary @- <<'EOT'
apiVersion: gateway.api-platform.wso2.com/v1
kind: LlmProxy
metadata:
  name: openai-proxy-on-gw
  annotations:
    gateway.api-platform.wso2.com/project-id: my-project
spec:
  displayName: OpenAI Proxy on GW
  version: v1.0
  context: /openai-proxy-on-gw
  provider:
    id: openai-on-gw
    auth:
      type: api-key
      header: X-API-Key
      value: <an API key of openai-on-gw>
  policies:
    - name: api-key-auth
      version: v1
      paths:
        - {path: /*, methods: ['*'], params: {in: header, key: X-API-Key}}
EOT
```

**An MCP server for the organization.** This needs a gateway controller that pushes an MCP server without a project (api-platform#4589), which isn't in a gateway release yet; until then the bundled controller pushes only a project's MCP servers. Without a project annotation or `project-id` label, the server is imported for the whole organization: ACP creates an MCP server and a proxy in front of it, and both show on the **MCP Servers** and MCP proxy pages. A second gateway in another environment that creates the same server adds an environment to the proxy.

```bash
gw -X POST $GWM/mcp-proxies --data-binary @- <<'EOT'
apiVersion: gateway.api-platform.wso2.com/v1
kind: Mcp
metadata:
  name: deepwiki-mcp
spec:
  displayName: DeepWiki
  version: v1.0
  context: /deepwiki
  specVersions: ["2025-06-18"]
  upstream:
    url: https://mcp.deepwiki.com/mcp
EOT
```

**An MCP server for a project.** With the annotation `gateway.api-platform.wso2.com/project-id`, or else the label `project-id`, naming a project, ACP imports only a proxy in that project, with no organization server. Agents in the project add it from their **Tools**, and `GET /api/v2/mcp-proxies/{server}` reads it.

```bash
gw -X POST $GWM/mcp-proxies --data-binary @- <<'EOT'
apiVersion: gateway.api-platform.wso2.com/v1
kind: Mcp
metadata:
  name: deepwiki-project-mcp
  annotations:
    gateway.api-platform.wso2.com/project-id: my-project
spec:
  displayName: DeepWiki for my project
  version: v1.0
  context: /deepwiki-project
  upstream:
    url: https://mcp.deepwiki.com/mcp
EOT
```

The samples have no `api-key-auth` policy on the MCP servers, so anyone who can reach the gateway can call them. ACP refuses an item whose handle, or name and version, an MCP proxy created in ACP already holds.

**If the gateway controller or ACP refuses an item,** the gateway still reports it as deployed and serves it, and the console shows nothing. The reason is in the gateway controller's log, in a `DP->CP artifact push attempt failed` line's `error` field: `docker compose logs gateway-controller | grep 'DP->CP artifact push'` shows it. When that reason is only `import failed`, ACP logged the cause, for one item or for the whole push: `docker compose logs acp | grep -E 'Failed to import a gateway artifact|Failed to read the gateway'` shows it.

To remove an imported LLM provider, LLM proxy or MCP server, delete it on every gateway that runs it first, for example `gw -X DELETE $GWM/mcp-proxies/deepwiki-mcp`, and remove a proxy before the provider it uses. What you can then delete in ACP depends on the kind:

- An LLM proxy, a project's MCP server and an organization MCP server's proxy show as no longer deployed, and you can delete them there too. Until then an MCP proxy's **Delete** button is disabled, and the API refuses the delete with 409 `ARTIFACT_DEPLOYED`. An MCP proxy that agents use can't be deleted either: remove it from those agents first. An LLM proxy has no console page, so delete it with `DELETE /api/v2/llm-proxies/{proxy}?project={project}`.
- An LLM provider, a template and an organization MCP server stay managed by the gateway, with no gateway running them. Detach one first (`POST /api/v2/llm-providers/{handle}/detach`, `/api/v2/llm-provider-templates/{handle}/detach` or `/api/v2/mcp-servers/{handle}/detach`), then delete it; until then the delete is refused with 409 `MANAGED_BY_MODULE`. Delete an organization MCP server's proxy before the server.

Deleting in ACP never sends a delete to the gateway.

To take over an organization MCP server, detach it with `POST /api/v2/mcp-servers/{handle}/detach`. To hand the handle back to the gateway, delete its proxy and then the server.

### Turn the gateway off

The gateway is on by default. To turn it off, set the modules you want on in `.env`, leaving `ai-gateway` out, leave the bundled gateway out too, and restart:

```bash
ACP_MODULES=none   # or, for example, observability
BUNDLED_GATEWAY=0
```

```bash
docker compose up -d --wait        # also stops the bundled gateway's containers
docker compose exec acp acp module health ai-gateway
```

While it is off, its operations (gateways, a provider's gateway settings, MCP proxies, an agent's LLM and MCP configurations) answer `501 module_disabled`, its console pages show locked, and its data is kept. LLM providers and MCP servers are the core's and still work, and one a gateway proxy uses still can't be deleted. Its scopes stay registered, so roles keep them. To turn it back on, remove both lines from `.env` (or list `ai-gateway` in `ACP_MODULES` and set `BUNDLED_GATEWAY=1`) and run `docker compose up -d --wait`: the bundled gateway starts again, connects and receives its configuration. Without `BUNDLED_GATEWAY=0` the bundled gateway's controller restarts in a loop while the module is off, and the runtime keeps serving its last configuration. `acp module health ai-gateway` lists each gateway and whether it is connected.

## Run your own gateway

Besides the bundled gateway, you can run gateways of your own: in another namespace or cluster, or on any machine with Docker. On Kubernetes they install from the same Helm chart as the product, in mode `gateway`; on Docker from `gateway-standalone/` in the Compose bundle; both at the release's version. Add the gateway in the console (**Gateways**, then add a self-hosted gateway): it shows the registration token and the commands below, filled in.

A gateway connects to ACP's internal server (port 9243) and verifies its certificate. The one ACP generates is self-signed for `localhost`, so for gateways elsewhere give it a certificate for the host they connect to: `ACP_INTERNAL_TLS_DIR` in `.env` (a folder with `cert.pem` and `key.pem`) on Docker, `internalTls.existingSecret` in the Helm chart. Gateways trust it through the system's CAs, or the CA you give them.

On Kubernetes:

```bash
kubectl create namespace gateways
kubectl -n gateways create secret generic edge-token --from-literal=token=<token>
helm install edge oci://ghcr.io/wso2/agent-manager/helm-charts/choreo-ai-gateway --version <version> -n gateways -f gateway-values.yaml
```

`gateway-values.yaml` sets `mode: gateway`, `aigw.gateway.controller.controlPlane.host` (the internal URL's host and port) and `.token.secretName` (`edge-token`), `tls.secret.name` and `encryptionKeys.secretName` (`edge-gateway-listener-tls` and `edge-gateway-encryption-key`, named for the release), the key set URL (`<public URL>/auth/external/jwks.json`) in `aigw.gateway.config.policy_configurations.jwtauth_v1.keymanagers`, and `mcpauth_v1.gatewayhost` (the gateway's host); [Bring your own gateway](../deployments/helm/acp/README.md#bring-your-own-gateway) has the whole file.

The internal URL is the one the console shows, with its port: `https://acp.example.com:9243` on the internal port, or `https://acp-internal.example.com:443` behind an Ingress. For a private CA, add the CA wiring from [Bring your own gateway](../deployments/helm/acp/README.md#bring-your-own-gateway). [The chart's README](../deployments/helm/acp/README.md#the-gateways-settings) lists the gateway's settings.

On Docker, from the release's Compose bundle:

```bash
cd <bundle folder>/gateway-standalone && cp .env.example .env
# set GATEWAY_CONTROLPLANE_URL, GATEWAY_TOKEN, GATEWAY_AMP_JWKS_URL and GATEWAY_HOST in .env
docker compose up -d --wait
```

[Its README](../deployments/compose/gateway-standalone/README.md) lists every setting. Either way the console shows the gateway as active once it connects.

## Command line

`amctl` is the command-line client for the ACP API. See [cli](../cli).

## Everyday operations

Run these from the bundle's folder:

| Task | Command |
|---|---|
| Stop, keeping data | `docker compose down` |
| Start again | `docker compose up -d --wait` |
| Follow logs | `docker compose logs -f` (or name a service, such as `acp`) |
| See what's running | `docker compose ps` |
| Delete everything, including users and data | `docker compose down -v` (your own PostgreSQL or SQL Server is not touched) |

### Upgrade

Download and unpack the new bundle in a new folder, and copy your `config.yaml` changes into it. Make its `.env` from the new bundle's `.env.example`, which pins the new release's images, and carry over only the settings you changed yourself, such as ports or `COMPOSE_PROJECT_NAME`; copying the old `.env` whole would keep the old images. Then stop the old stack and start the new one with `docker compose up -d --wait`. Keep the same `COMPOSE_PROJECT_NAME`, so the new stack uses the same data volumes, including the generated secrets. The API migrates SQLite on start. On PostgreSQL or SQL Server, apply the schema changes the release notes list before starting the new stack.

### Rotate the encryption key

Stored secrets are sealed with the encryption key, generated on the first start.

1. Find where the key in use comes from. Environment variables on the `acp` container win over `config.yaml`, and a `_FILE` setting names a file that holds the value:
   - **The key in use:** `ENCRYPTION_KEY` or `ENCRYPTION_KEY_FILE` if the container sets one; otherwise `encryption.key` or `encryption.key_file` in `config.yaml`; otherwise the generated key, shown by `docker compose exec acp acp secret show encryption-key` (this command shows only the generated key, never one you set).
   - **Earlier keys:** `ENCRYPTION_KEY_PREVIOUS` or `ENCRYPTION_KEY_PREVIOUS_FILE` if the container sets one; otherwise `encryption.key_previous` or `encryption.key_previous_file` in `config.yaml`.

   Generate a new key with `openssl rand -hex 32`, or in PowerShell 7 on Windows with `[Convert]::ToHexString([Security.Cryptography.RandomNumberGenerator]::GetBytes(32)).ToLower()`.
2. Put the new key where the key in use comes from (for the generated key, in `config.yaml`). Where the earlier keys come from, list the key that was in use first, then every key already listed there, comma-separated. With both in `config.yaml`:

   ```yaml
   encryption:
     key: <new key>
     key_previous: <key that was in use>,<keys already listed>
   ```

3. Restart ACP: `docker compose restart acp`, or `docker compose up -d acp` if you changed its environment, which a restart doesn't pick up.

New secrets are sealed with the new key, and each existing one is resealed the next time it is updated. Keep the old keys in `encryption.key_previous`: a secret sealed with a key that is no longer listed can't be read.

### Back up

Stop ACP before copying its data, and keep the generated secrets with it: without the encryption key, stored secrets can't be read. Back up the Docker volumes named after `COMPOSE_PROJECT_NAME` (default `acp`): the ACP database (SQLite, or your PostgreSQL or SQL Server), `acp-secrets` and the gateway's state, and your `config.yaml`. With the observability module, also back up `observability-data` and `observability-signing`, but not to the same place: observability-controller's own database, which alone holds the monitor runs, and its keys, one of which opens the judge keys stored in that database ([observability-controller's own database](platform/observability.md#observability-controllers-own-database)).

## Troubleshooting

- **A port is already in use:** change the matching `*_PORT` setting in `.env` (and in `config.yaml` for the API's port).
- **A container fails to read a file mounted from the bundle's folder** (`config.yaml`, `gateway/`): Docker can't see the folder. On macOS with Colima, move the bundle's folder inside your home folder.
- **`*.gateway.localhost` doesn't resolve:** browsers resolve `*.localhost` to 127.0.0.1 themselves, but some command-line tools and agent runtimes don't. Add the names to `/etc/hosts`, or call `localhost:19080` with a `Host: default-default.gateway.localhost` header.

## Limits of this preview

- Only external agents are supported. Hosted agents (builds and deployments) are not available; they have no API routes. Evaluators, monitors and the judge connection are set in the console or through the observability module's API ([Evaluation settings](platform/observability.md#evaluation-settings)). The observability data plane schedules each monitor's runs, and its evaluation runners score them ([The evaluation runner](platform/observability.md#the-evaluation-runner)). A monitor's alerts go to notification channels. Traces are stored only while the observability module's data plane runs ([Traces](platform/observability.md)).
- Each organization has one internal environment, which the console doesn't show.
- It is not production-ready: there is no high availability, and TLS is up to you. The Helm chart runs one replica of ACP on SQLite.
- Sign-in is file-based by default, which suits local and single-operator installs. Use `auth.mode: idp` for anything shared; see [How sign-in works](#how-sign-in-works).
