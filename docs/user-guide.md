# AMP Lite user guide

How to install and run AMP Lite and register your agents. AMP Lite is a development preview of Choreo Agent Manager without OpenChoreo, and it is not production-ready. To work on AMP itself, see the [developer guide](developer-guide.md).

## What you get

| Part | What it does | Default address |
|---|---|---|
| Agent Manager (`amp`) | Console, REST API and MCP server | http://localhost:9000 |
| AI Gateway | Agent traffic, LLM and MCP calls | port 19080 |
| ThunderID | Sign-in through an identity provider, and agent identities | http://thunder.amp.localhost:8080 |

Your agents run wherever you host them. You register them in AMP, which gives each one an identity and a token. Agents send LLM, MCP and A2A calls through the AI Gateway. Agents send traces to the observability module's data plane when it runs (`make up-observability`), and you read them on the agent's **Traces** page; see [Traces](amp-lite/observability.md).

![AMP Lite architecture](amp-lite/architecture.png)

## Install

AMP Lite runs on Docker, on Linux, macOS and Windows: everything, including `amp`, runs in containers from one Compose bundle.

Requirements:

- Docker with Compose v2: Docker Engine on Linux, Docker Desktop or Colima on macOS, Docker Desktop on Windows.
- About 1 GB of free memory for the stack.
- Free host ports 8080, 9000, 9243 and 19080, or change them in `.env`.

Each release attaches a Compose bundle pinned to that release's images, as a `.tar.gz` and a `.zip`. Replace `<version>` with the release you want.

Linux and macOS:

```bash
curl -fsSLO https://github.com/wso2/agent-manager/releases/download/amp/v<version>/choreo-agent-manager-standalone-<version>.tar.gz
tar xzf choreo-agent-manager-standalone-<version>.tar.gz && cd standalone
cp .env.example .env
docker compose up -d --wait
```

Windows, in PowerShell:

```powershell
Invoke-WebRequest -Uri https://github.com/wso2/agent-manager/releases/download/amp/v<version>/choreo-agent-manager-standalone-<version>.zip -OutFile choreo-agent-manager-standalone-<version>.zip
Expand-Archive choreo-agent-manager-standalone-<version>.zip -DestinationPath .
Set-Location standalone
Copy-Item .env.example .env
docker compose up -d --wait
```

In Windows PowerShell, `curl` is another name for `Invoke-WebRequest`; to run the `curl` commands in this guide, type `curl.exe`. To see which ports are taken, run `Get-NetTCPConnection -State Listen -LocalPort 8080,9000,9243,19080`.

On macOS with Colima, unpack it inside your home folder. Colima shares only your home folder with its VM, so the stack can't read its files from anywhere else, such as `/tmp`.

The first start takes a few minutes while images download and ThunderID is set up. Later starts take under a minute. `.env` pins the release's images, so keep the copy step. If you change a port in `.env`, the API and ThunderID ports also appear in `amp.yaml`, so change them in both. [deployments/standalone](../deployments/standalone/README.md) covers the stack in detail.

### Use your own images

Every image in the bundle can be replaced from `.env`, for example with images built on your own base image: `AMP_API_IMAGE`, `GATEWAY_CONTROLLER_IMAGE`, `GATEWAY_RUNTIME_IMAGE` and `THUNDER_IMAGE`. The bundle carries the Dockerfile for the `amp` image in `standalone/image`; [its README](../deployments/standalone/image/README.md) shows how to build it from the release's `amp` binary on a base such as Red Hat UBI.

## Settings

AMP's settings are in `amp.yaml`, in the `standalone` folder. The [configuration reference](amp-lite/configuration.md) lists every key. Environment variables override the file. Restart AMP after a change: `docker compose restart amp-api` (a mounted file's change doesn't make `docker compose up -d` recreate the container), and for settings `amp-init` writes into ThunderID's or the gateway's configuration, such as users and public URLs, `docker compose up -d --force-recreate amp-init amp-api`.

The admin password defaults to `admin`; other passwords, client secrets and the encryption key are generated on the first start and kept: you don't set them. To choose one yourself, set it in `amp.yaml` (for example `amp: {admin_password: ...}`) before the first start; a value you set always wins.

## Run amp commands

`amp` has commands for secrets and modules (`amp secret show admin-password`, `amp module health ai-gateway`, …). Run them in the API container, from the `standalone` folder: `docker compose exec amp-api amp <command>`.

## Choose a database

AMP stores its data in SQLite by default, and the API creates and migrates its tables on every start.

To use PostgreSQL, bring your own server: the bundle doesn't include one. Before the first start, create the tables from `standalone/db/postgres/schema.sql` as the database's owner, give AMP a login that only reads and writes data, and set the `db:` block in `amp.yaml` to that login. [The PostgreSQL README](../deployments/standalone/db/postgres/README.md) has the steps and the privileges. AMP never changes a PostgreSQL schema, and refuses to start against one that doesn't match its release.

Switching databases later does not copy data across.

## Sign in

Open the console (http://localhost:9000 by default) and sign in as `admin` with the password `admin`, unless you set `amp.admin_password` in `amp.yaml` before the first start.

A new install has no projects. Create one with **Add project** before you register an agent.

### How sign-in works

`auth.mode` in `amp.yaml` decides it, and the bundle starts with `file`.

**`file` (the default).** The API checks the password against a users file and issues its own tokens, so no identity provider is involved. The file is generated from the admin password and `amp.default_users`: by `amp-init` on every start. It is generated, not edited: change the accounts in `amp.yaml`, because anything written into the file by hand is overwritten. Passwords are stored as bcrypt hashes; the file holds every operator's hash, so treat it as a secret.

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

Apply the change by regenerating the users file: `docker compose up -d --force-recreate amp-init amp-api`.

Neither username nor password may contain a comma or a colon. The other two roles the platform defines, AI Lead and Platform Engineer, aren't reachable in file mode, which has no role management; they need `idp`, where you assign them in the console after the user first signs in.

**`idp`.** Sign-in goes to an identity provider, which is what a shared or production deployment should use: accounts, sessions and password policy are then the identity provider's rather than a file on the host. File mode is aimed at local and single-operator installs.

Set `auth.mode: idp` to sign in through the bundled ThunderID; the key set the API checks tokens against follows the mode. The MCP endpoints sign in through the identity provider, so they need `idp`. `amctl` works in both modes: in file mode it signs in with a username and password instead of a browser.

```bash
amctl login --url http://localhost:9000 --name local --username admin
```

It asks for the password; in scripts, pipe it in with `--password-stdin`. File-based login issues no refresh token, so when the session ends (8 hours by default) run `amctl login` again; it remembers the instance and the username.

To sign the API, `amctl` and MCP clients in through another OpenID Connect provider, set `idp.issuer` and `idp.audience`; its tokens must carry `ouId` and `ouHandle`. See [Connecting another identity provider](../deployments/standalone/README.md#connecting-another-identity-provider).

## Register an agent

1. In the console, open a project, click **New agent**, enter a name and click **Register**.
2. The **Setup Agent** panel opens with an API key already generated, valid for 90 days. To change that, pick another **Token Duration** and click **Regenerate**. The key is shown only once; reopen the panel later with **Set up agent** on the agent's page to generate a new one.

You can also get a key with `POST /api/v1/agents/{agent}/token?project={project}`, or with the `create_external_agent` tool on the MCP server, which registers the agent and returns its key in one step.

The [samples](../samples) folder has ready-to-run agents. Their tracing steps need a trace store, which this preview does not run.

## Route LLM and MCP calls through the gateway

Add LLM providers and MCP servers in the console, then attach them to an agent. The agent calls them through the AI Gateway, which checks the agent's key, applies guardrails and token or cost limits, and keeps the provider keys out of your agent.

Providers and servers you pick while registering an agent are attached in the background, so the agent appears before they are ready. The agent's **Configure** page says while they are being set up, and shows the error if setting one up fails; the gateway keeps retrying. Over the API, send them in the Agent document you `POST` to `/api/v1/agents` as `spec.extensions.ai-gateway.modelConfig` and `spec.extensions.ai-gateway.mcpConfig`, and read each one's state (`pending`, `ready` or `failed`) from `GET /m/ai-gateway/agents/{agent}/configurations?project={project}`. Deleting an agent also removes its gateway keys and routes in the background; until that is done, a new agent with the same name in the project is refused.

The gateway is the `ai-gateway` module. Its API is at `/m/ai-gateway/...` (for example `GET /m/ai-gateway/llm-providers`, which takes the org from the token), beside the core's `/api/v1`, and its permissions are the `amp:ai_gateway:<resource>:<action>` scopes, such as `amp:ai_gateway:llm_provider:read`.

### Create artifacts on the gateway

You can also create LLM provider templates, LLM providers, model endpoints, Models, LLM proxies and MCP servers directly on the gateway, through its management API. The gateway sends each one to Agent Manager, which shows it read-only: the gateway keeps owning it. The rules are in [Artifacts created on a gateway](amp-lite/ai-gateway.md#artifacts-created-on-a-gateway).

The management API isn't published outside the stack, and the controller's image has no `curl`, so these commands run `curl` in a throwaway container that shares the gateway controller's network. `gw` hands the admin password to that container as an environment variable, which keeps it off the command line. Run them from the `standalone` folder:

```bash
export GW_PASS=$(docker compose exec -T amp-api amp secret show gateway-admin-password | tr -d '\r\n')
gw() { docker run --rm -i -e GW_PASS --network container:$(docker compose ps -q gateway-controller) curlimages/curl:8.23.0 -s --variable %GW_PASS --expand-user 'admin:{{GW_PASS}}' -H 'Content-Type: application/yaml' "$@"; }
GWM=http://localhost:9090/api/management/v1
```

**An LLM provider template.** The gateway holds only the fields that read the model and the token counts from a call, so that is all Agent Manager gets: the template's OpenAPI definition and logo can't be set from the gateway yet. It appears among the templates when you add an LLM provider.

```bash
gw -X POST $GWM/llm-provider-templates --data-binary @- <<'EOF'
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
EOF
```

**An LLM provider.** Put your own OpenAI key in `upstream.auth`. The `api-key-auth` policy becomes the provider's API-key security in Agent Manager, so the keys you create on its **API Keys** tab work on the gateway, in the `X-API-Key` header. It shows on the **LLM Providers** page within a few seconds.

```bash
gw -X POST $GWM/llm-providers --data-binary @- <<'EOF'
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
EOF
```

**A Model.** A Model gives agents one model name, served on model endpoints, that routes to targets on LLM providers. This one serves `chat-on-gw` on the `openai` endpoint the gateway provisions, through the provider above, whose upstream key it uses. It shows on the **Models** page, where you can change its description; its routing, policies and deployments stay the gateway's. The `openai` endpoint itself shows on the **Model Endpoints** tab as deployed on each gateway that has pushed it, and that is where you create API keys: clients authenticate at the endpoint they call, so a key calls every Model the endpoint serves. A Model's **API keys** tab manages the same keys, on the endpoint you pick there (the default endpoint unless you choose another). Agent Manager refuses a Model whose target names a provider it doesn't have, with `targets[0]: LLM provider "<handle>" does not exist in Agent Manager`.

```bash
gw -X POST $GWM/models --data-binary @- <<'EOF'
apiVersion: gateway.api-platform.wso2.com/v1
kind: Model
metadata:
  name: chat-on-gw
spec:
  displayName: Chat on GW
  version: v1.0
  modelName: chat-on-gw
  endpoints: [openai]
  targets:
    - {name: gpt-4o-mini, provider: openai-on-gw}
EOF
```

**An LLM proxy.** A proxy belongs to a project: its `gateway.api-platform.wso2.com/project-id` annotation names an Agent Manager project, by name or ID: replace `my-project` with one of yours. It calls the provider above with one of the provider's API keys. Its `api-key-auth` policy works as the provider's does: callers send a key in `X-API-Key`, and you create those keys with `POST /m/ai-gateway/llm-proxies/openai-proxy-on-gw/api-keys?project={project}` and a body such as `{"name": "my-key"}`. Without the policy, anyone who can reach the gateway can call the proxy on the provider's key. Agent Manager refuses it with `project "<name>" does not exist in Agent Manager` when the project is missing, and with `LLM provider "<id>" does not exist in Agent Manager` when the provider is. The console has no page for LLM proxies yet; `GET /m/ai-gateway/llm-proxies?project={project}` lists a project's proxies, by the project's name, along with the ones Agent Manager made for the project's agents.

```bash
gw -X POST $GWM/llm-proxies --data-binary @- <<'EOF'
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
EOF
```

**An MCP server.** This gateway release sends an MCP server only when its `gateway.api-platform.wso2.com/project-id` annotation names a project, by name or ID: replace `my-project` with one of yours. Without the annotation, the gateway serves the server but never sends it. Agent Manager imports it into the named project, so it doesn't show on the **MCP Servers** page, which lists the organization's servers. The console has no project page for MCP servers yet: agents in the project add it from their **Tools**, and `GET /m/ai-gateway/mcp-proxies?project={project}` lists it with the organization's servers. Agent Manager refuses it with `project "<name>" does not exist in Agent Manager` when the project is missing. A later push that names another project is refused with `MCP proxy "<handle>" belongs to another project`, and the server stays in its first project. The sample has no `api-key-auth` policy, so anyone who can reach the gateway can call it.

```bash
gw -X POST $GWM/mcp-proxies --data-binary @- <<'EOF'
apiVersion: gateway.api-platform.wso2.com/v1
kind: Mcp
metadata:
  name: deepwiki-mcp
  annotations:
    gateway.api-platform.wso2.com/project-id: my-project
spec:
  displayName: DeepWiki
  version: v1.0
  context: /deepwiki
  specVersions: ["2025-06-18"]
  upstream:
    url: https://mcp.deepwiki.com/mcp
EOF
```

**If the gateway controller or Agent Manager refuses an item,** the gateway still reports it as deployed and serves it, and the console shows nothing. The reason is in the gateway controller's log, in a `DP->CP artifact push attempt failed` line's `error` field: `docker compose logs gateway-controller | grep 'DP->CP artifact push'` shows it.

To remove an LLM provider, LLM proxy or MCP server, delete it on the gateway first, for example `gw -X DELETE $GWM/mcp-proxies/deepwiki-mcp`, and remove a proxy before the provider it uses. Agent Manager then shows it as no longer deployed and you can delete it there too; until then its **Delete** button is disabled, and the API refuses the delete with 409. An LLM proxy and a project's MCP server have no console page, so delete them with `DELETE /m/ai-gateway/llm-proxies/{proxy}?project={project}` and `DELETE /m/ai-gateway/mcp-proxies/{server}`. A template stays in Agent Manager when the gateway removes it, and you can delete it there at any time.

### Turn the gateway off

The gateway is installed when AMP first starts, and you can switch it off and on without a restart:

```bash
docker compose exec amp-api amp module disable ai-gateway
docker compose exec amp-api amp module enable ai-gateway
docker compose exec amp-api amp module health ai-gateway
```

While it is off, its console pages, API and scopes are gone, an agent registered with LLM providers or MCP servers is refused, and its data is kept; your choice survives restarts. `amp module uninstall ai-gateway --purge` deletes its data. In this preview the gateway controller restarts in a loop while the gateway is off, and the gateway runtime keeps serving its last configuration; after `enable` it connects again on its next restart. `amp module health ai-gateway` lists each gateway and whether it is connected.

## Command line

`amctl` is the command-line client for the Agent Manager API. See [cli](../cli).

## Everyday operations

Run these from the `standalone` folder:

| Task | Command |
|---|---|
| Stop, keeping data | `docker compose down` |
| Start again | `docker compose up -d --wait` |
| Follow logs | `docker compose logs -f` (or name a service, such as `amp-api`) |
| See what's running | `docker compose ps` |
| Delete everything, including users and data | `docker compose down -v` (your own PostgreSQL is not touched) |

### Upgrade

Download and unpack the new bundle in a new folder, and copy your `amp.yaml` changes into it. Make its `.env` from the new bundle's `.env.example`, which pins the new release's images, and carry over only the settings you changed yourself, such as ports or `COMPOSE_PROJECT_NAME`; copying the old `.env` whole would keep the old images. Then stop the old stack and start the new one with `docker compose up -d --wait`. Keep the same `COMPOSE_PROJECT_NAME`, so the new stack uses the same data volumes, including the generated secrets. The API migrates SQLite on start. On PostgreSQL, apply the schema changes the release notes list before starting the new stack.

Releases from before permissions used snake_case colon names issued different scope names. Today a core scope is `amp:<resource>:<action>`. A module's is `amp:<module>:<resource>:<action>`, or `amp:<module>:<action>` for a module permission with no resource part. Every part is snake_case. The renamed core scopes are:

- `amp:org:view` → `amp:org:read`
- `amp:org:modify-settings` → `amp:org:modify_settings`
- `amp:org:invite-member` → `amp:org:invite_member`
- `amp:org:remove-member` → `amp:org:remove_member`
- `amp:org:assign-role` → `amp:org:assign_role`
- `amp:org:manage-idp` → `amp:org:manage_idp`
- `amp:org:manage-service-account` → `amp:org:manage_service_account`
- `amp:agent:token-manage` → `amp:agent:token_manage`
- `amp:profile:update-attributes` → `amp:profile:update_attributes`

The module scopes changed in the same way, for example `amp:ai-gateway:llm-providers.read` → `amp:ai_gateway:llm_provider:read`, `amp:ai-hub:plan-read` → `amp:ai_hub:plan:read` and `amp:observability:traces-read` → `amp:observability:trace:read`. The release notes list every rename. When upgrading past that release:

- **Predefined roles and AMP's own clients need nothing.** The new stack's `thunder-setup` gives them the new scopes.
- **Anything that asks for scopes by name** must ask for the new names: your own OAuth clients, scripts, `amctl` configuration, and a console scope list you set yourself: `console.auth_scopes` in `amp.yaml` or `CONSOLE_AUTH_SCOPES` (left unset, the console asks for the active modules' scopes, which are already the new ones), or `AUTH_SCOPES` in a development console's `.env`. Signing in again doesn't change a scope list written into a client.
- **Roles you created yourself** in ThunderID still hold the old scopes, which no longer grant anything. Give them the new ones.
- **Sign in again.** Tokens issued before the upgrade aren't revoked: they still pass checks on scopes that kept their names (`amp:agent:read`), but carry the old names of renamed ones, so those checks refuse them.
- **The old permissions stay listed** next to the new ones when you edit a role, because `thunder-setup` adds to ThunderID's database and never removes from it. They grant nothing. To remove them, delete the old actions and resources with ThunderID's resource server API (`DELETE /resource-servers/{id}/resources/{resourceId}/actions/{actionId}`, then the emptied resource). Starting ThunderID with a fresh database also removes them, but loses the users and roles you created in ThunderID; the default users are created again.

Releases that stored traces also ran OpenSearch. Its data volume, `<COMPOSE_PROJECT_NAME>_opensearch-data` (by default `amp-lite_opensearch-data`), is no longer part of the stack, so `docker compose down -v` leaves it behind. Back it up if you want the old traces, then remove it with `docker volume rm amp-lite_opensearch-data`.

A Compose stack created before the stack moved its settings to `amp.yaml` (it kept fixed secrets in `.env`) can't read its stored secrets with the generated key. Before its first start on this release, set the encryption key from its old `.env` (`AMP_ENCRYPTION_KEY`) as `encryption.key` in `amp.yaml`. If AMP then refuses the database because an earlier build created it with an `organizations` table, the data can't be carried over: `docker compose down -v` deletes it and starts fresh.

### Rotate the encryption key

Stored secrets are sealed with the encryption key, generated on the first start.

1. Find where the key in use comes from. Environment variables on the `amp-api` container win over `amp.yaml`, and a `_FILE` setting names a file that holds the value:
   - **The key in use:** `ENCRYPTION_KEY` or `ENCRYPTION_KEY_FILE` if the container sets one; otherwise `encryption.key` or `encryption.key_file` in `amp.yaml`; otherwise the generated key, shown by `docker compose exec amp-api amp secret show encryption-key` (this command shows only the generated key, never one you set).
   - **Earlier keys:** `ENCRYPTION_KEY_PREVIOUS` or `ENCRYPTION_KEY_PREVIOUS_FILE` if the container sets one; otherwise `encryption.key_previous` or `encryption.key_previous_file` in `amp.yaml`.

   Generate a new key with `openssl rand -hex 32`, or in PowerShell 7 on Windows with `[Convert]::ToHexString([Security.Cryptography.RandomNumberGenerator]::GetBytes(32)).ToLower()`.
2. Put the new key where the key in use comes from (for the generated key, in `amp.yaml`). Where the earlier keys come from, list the key that was in use first, then every key already listed there, comma-separated. With both in `amp.yaml`:

   ```yaml
   encryption:
     key: <new key>
     key_previous: <key that was in use>,<keys already listed>
   ```

3. Restart AMP: `docker compose restart amp-api`, or `docker compose up -d amp-api` if you changed its environment, which a restart doesn't pick up.

New secrets are sealed with the new key, and each existing one is resealed the next time it is updated. Keep the old keys in `encryption.key_previous`: a secret sealed with a key that is no longer listed can't be read.

### Back up

Stop AMP before copying its data, and keep the generated secrets with it: without the encryption key, stored secrets can't be read. Back up the Docker volumes named after `COMPOSE_PROJECT_NAME` (default `amp-lite`): the AMP database (SQLite or PostgreSQL), `amp-secrets`, ThunderID's database and the gateway's state, and your `amp.yaml`.

## Troubleshooting

- **A port is already in use:** change the matching `*_PORT` setting in `.env` (and in `amp.yaml` for the API and ThunderID ports).
- **`thunder-setup` fails with `can't open '/amp/thunder/entrypoint.sh'`:** Docker can't see the bundle's folder. On macOS with Colima, move the `standalone` folder inside your home folder.
- **`thunder.amp.localhost` or `*.gateway.localhost` doesn't resolve:** browsers resolve `*.localhost` to 127.0.0.1 themselves, but some command-line tools and agent runtimes don't. Add the names to `/etc/hosts`, or call `localhost:19080` with a `Host: default-default.gateway.localhost` header.

## Limits of this preview

- Only external agents are supported. Hosted agents (builds and deployments) are not available; they have no API routes. Evaluation (evaluators, monitors, scores and alerts) is not part of Lite and has no API routes. No traces are stored.
- Each organization has one internal environment, which the console doesn't show.
- It is not production-ready: there is no high availability, and TLS is up to you.
- Sign-in is file-based by default, which suits local and single-operator installs. Use `auth.mode: idp` for anything shared; see [How sign-in works](#how-sign-in-works).
