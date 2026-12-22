# Quick start

Run a Choreo AI Gateway release on your machine with Docker, then send an agent's model call through the gateway.

You end up with:

- the console at http://localhost:9000
- an AI Gateway on port 19080
- one agent that calls a model through the gateway

## Before you start

- Docker Compose v2.26.0 or later: Docker Engine on Linux, Docker Desktop 4.29 or later on macOS and Windows, or Colima on macOS
- About 1 GB of free memory
- Free ports 9000, 9243 and 19080
- An OpenAI API key
- `curl`

## 1. Start

The commands are for Linux and macOS. For Windows, see [Install](../../docs/user-guide.md#install) in the user guide.

Set `VERSION` to a `choreo-ai-gateway` release from the [releases page](https://github.com/wso2/agent-manager/releases):

```bash
VERSION=2.0.0-alpha
curl -fsSLO https://github.com/wso2/agent-manager/releases/download/choreo-ai-gateway/v$VERSION/choreo-ai-gateway-$VERSION.tar.gz
tar xzf choreo-ai-gateway-$VERSION.tar.gz
cd choreo-ai-gateway-$VERSION
cp .env.example .env
mkdir -p secrets
```

With Colima, run these inside your home folder.

Before you start the stack:

- The ports listen on all network interfaces. If others can reach your machine, set your own password as `acp.admin_password` in `config.yaml` now.
- The stack's Compose project is `acp`, the same as `make up` from a checkout. If this machine already has an ACP stack, add `COMPOSE_PROJECT_NAME=acp-quickstart` to `.env`, and stop the other stack, as both use the same ports. Without its own name, this one takes over the other's data, and `docker compose down -v` deletes it.

Then start it:

```bash
docker compose up -d --wait
```

The first start takes a few minutes while the images download.

## 2. Sign in

Open http://localhost:9000 and sign in as `admin` with the password `admin`, or the one you set.

## 3. Add an LLM provider

1. Go to **Models** > **LLM providers** and click **Add LLM provider**.
2. Enter a name, such as `OpenAI`, and pick the **OpenAI** template.
3. Paste your key in **API key / Credential**. Leave **Deploy API route** on.
4. Click **Add provider**.

The provider's **Overview** tab shows its deployment as `Default · Deploying`, then `Default` once the gateway has it.

## 4. Register an agent

1. Go to **Projects**, click **Add project**, enter a name such as `Customer Support` and click **Create**.
2. Open the project. The agent registration form opens after a few seconds; you can also go to **Agents** and click **New agent**.
3. Enter a name, such as `Support Assistant`, and click **Register**.

The agent runs wherever you host it. Registering it gives it a place to get gateway credentials.

## 5. Attach the provider

1. On the agent's **Configure** tab, click **Add model configuration**.
2. Choose your provider and click **Save**.

**Connect to LLM Provider** opens with the endpoint URL, the header name, an API key and an example `curl` command. Copy the command now: the API key is shown only once.

## 6. Call the model

Run the copied command in your terminal. The model's reply comes back through the gateway.

| Response | Meaning |
| --- | --- |
| `401` `Valid API key required` | The `API-Key` header is missing or wrong |
| `401` `invalid_api_key` | OpenAI rejected the key you gave the provider |

## Stop or remove

Run these from the bundle's folder:

```bash
docker compose down      # stop, keeping your data
docker compose down -v   # delete everything, including users and data
```

`docker compose up -d --wait` starts it again.

## Next

- [User guide](../../docs/user-guide.md): sign-in and users, `amctl` and MCP clients, Kubernetes
