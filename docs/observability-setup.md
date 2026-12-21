# Set up traces and evaluation

Follow this page from top to bottom. At the end, your agent's traces show in the console, and a monitor scores them. How each part works is in the reference, [Traces](platform/observability.md).

## What you set up

Terms:

- **ACP** (`acp`): the control plane. It serves the console and the API.
- **Observability plane**: the containers that take, keep and serve traces. Other docs call it the observability data plane or observability-plane; they mean the same.
- **observability-controller**: the plane's service. It signs span keys, serves traces to the console, and schedules monitor runs.
- **OTel collector**: receives spans from agents over OTLP/HTTP and checks each span key.
- **Trace store**: the ClickHouse database that keeps spans and scores.
- **Span key**: the key an agent sends with its spans. The console calls it the agent's API key.
- **Evaluation runner**: a container that asks observability-controller for traces and scores them.
- **Evaluator**: one check that scores a trace, such as **Latency Performance**. Built-in or your own.
- **Monitor**: a saved choice of evaluators for one agent, run over a time window. Each run is a **monitor run**.
- **Judge connection**: the AI Gateway address, model and key that LLM judge evaluators call.
- **AI Gateway**: the gateway ACP runs for LLM calls. LLM judges call the LLM through it.

```mermaid
flowchart LR
  agent[Your agent] -- spans + span key --> otel[OTel collector]
  otel --> ch[(Trace store: ClickHouse)]
  console[Console] -- read traces and scores --> ctrl[observability-controller]
  ctrl --> ch
  acp[acp] <-- channel --> ctrl
  runner[Evaluation runner] <-- batches and scores --> ctrl
  runner -- judge calls --> gw[AI Gateway] --> llm[LLM]
```

## Choose your setup

| Setup | Use it when | What you need first | Where its steps are |
|---|---|---|---|
| Trial on one machine | You want to try it | Docker, the release bundle | [Part 1](#part-1-traces) and [Part 2](#part-2-evaluation) |
| One machine, your own ClickHouse | One host, data you keep | Your ClickHouse, its admin login | [Part 3](#one-machine-with-your-own-clickhouse) |
| The plane on its own machine (hybrid mode) | Production with Docker | A second host, your ClickHouse, host names and certificates | [Part 3](#hybrid-mode) |
| Kubernetes | ACP runs from the Helm chart | A cluster, the product chart installed | [Part 3](#kubernetes) |
| An organization's own plane | One organization keeps its traces apart | A host for the plane, an ACP Admin of that organization | [Part 3](#an-organizations-own-plane) |

## Part 1: Traces

This part runs everything on one machine, with the bundled ClickHouse. Run each command from the release bundle's folder, `choreo-ai-gateway-<version>/` ([Install](user-guide.md#install)). From a source checkout, run `make up` from the repository's root where this page says `docker compose up -d --wait`, and edit `deployments/compose/.env`.

### Before you start

1. Check Docker: Docker Engine 26.0 or later, and Docker Compose v2.26.0 or later. The bundled ClickHouse needs both.

   ```bash
   docker version --format '{{.Server.Version}}'
   docker compose version
   ```

2. Check free memory: about 1 GB for ACP, more for the bundled ClickHouse, which has no memory limit, and 1 GB more for the evaluation runner in Part 2.
3. Check free ports: 9000, 9243 and 19080, and on `127.0.0.1` also 4318 (the collector) and 9098 (observability-controller). Change a taken one in `.env` (`ACP_OTLP_PORT`, `ACP_OBSERVABILITY_CONTROLLER_PORT`).
4. On macOS with Colima, keep the bundle's folder inside your home folder.

### Start the plane

1. If there is no `.env` yet, make one: `cp .env.example .env`.
2. Add these two lines to `.env`:

   ```bash
   COMPOSE_PROFILES=observability
   BUNDLED_CLICKHOUSE=1
   ```

   `COMPOSE_PROFILES` both starts the plane and turns the observability module on in `acp`. A checkout runs the bundled ClickHouse unless `.env` sets `BUNDLED_CLICKHOUSE`.

3. Start the stack:

   ```bash
   docker compose up -d --wait
   ```

   The command returns when every service is up.

4. Check each service:

   ```bash
   docker compose ps -a
   ```

   You should see `acp`, `clickhouse`, `observability-controller` and `otel-collector` up, and `observability-init`, `observability-migrate` and `observability-credential` exited with code 0.

5. Check that observability-controller connected to `acp`:

   ```bash
   docker compose exec acp acp module health observability
   ```

   You should see observability-controller's line with an instance, and a `channel` line that says `connected`.

### Get a span key

Sign in at `http://localhost:9000` as `admin`, with the password `admin` unless you set `acp.admin_password` in `config.yaml`. The steps below need a role that may create projects and agents and get agent keys, such as ACP Admin or Developer.

1. Open **Projects**, click **Add project**, enter a **Name** and click **Create**. The project shows in **All Projects**.
2. Click the project. A project with no agents opens **Register an Externally-Hosted Agent** at once; otherwise click **New agent**, and if the page offers agent types, choose **Externally-Hosted Agent** with **Register an agent**.
3. Enter a **Name** and click **Register**. The agent's page opens with the **Configure instrumentation** panel, and its first step shows a new key.
4. Copy the key. It is shown only once. To make a new one later, open the agent and click **Configure instrumentation**, then **Regenerate**.

The panel's other steps show the collector's address, `http://localhost:4318`, and the variables to set.

### Send spans from a sample agent

The sample below is a few lines of Python that send one agent trace per question through the OpenTelemetry SDK, as the panel's **Other** language shows. It calls no LLM. It needs Python 3.10 or later.

1. Make a folder with the SDK:

   ```bash
   mkdir sample-agent && cd sample-agent
   python3 -m venv .venv && . .venv/bin/activate
   pip install opentelemetry-sdk opentelemetry-exporter-otlp-proto-http
   ```

2. Save this as `agent.py`:

   ```python
   import sys, time
   from opentelemetry.sdk.resources import Resource
   from opentelemetry.sdk.trace import TracerProvider
   from opentelemetry.sdk.trace.export import BatchSpanProcessor
   from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter

   provider = TracerProvider(resource=Resource.create({"service.name": "sample-agent"}))
   provider.add_span_processor(BatchSpanProcessor(OTLPSpanExporter()))
   tracer = provider.get_tracer("sample-agent")

   question = sys.argv[1] if len(sys.argv) > 1 else "What is ACP?"
   with tracer.start_as_current_span("invoke_agent") as agent:
       agent.set_attribute("gen_ai.operation.name", "invoke_agent")
       agent.set_attribute("gen_ai.agent.name", "sample-agent")
       agent.set_attribute("gen_ai.input.messages", f'[{{"role": "user", "content": "{question}"}}]')
       with tracer.start_as_current_span("chat") as llm:
           llm.set_attribute("gen_ai.operation.name", "chat")
           llm.set_attribute("gen_ai.request.model", "example-model")
           llm.set_attribute("gen_ai.usage.input_tokens", 12)
           llm.set_attribute("gen_ai.usage.output_tokens", 20)
           time.sleep(0.5)
       agent.set_attribute("gen_ai.output.messages", '[{"role": "assistant", "content": "An answer."}]')
   provider.shutdown()
   print("sent one trace")
   ```

3. Set the exporter's variables. The space after `Bearer` is `%20`:

   ```bash
   export OTEL_EXPORTER_OTLP_ENDPOINT="http://localhost:4318"
   export OTEL_EXPORTER_OTLP_PROTOCOL="http/protobuf"
   export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer%20<span key>"
   ```

4. Send three questions:

   ```bash
   python agent.py "What is ACP?"
   python agent.py "How does ACP handle observability?"
   python agent.py "How are Python agents auto-instrumented?"
   ```

   Each prints `sent one trace`, with no export error.

For your own agent, use any OpenTelemetry SDK with the same variables ([Send traces](platform/observability.md#send-traces)). `amp-instrumentation` 0.5.1 sends the key only as `x-amp-api-key`, which the collector refuses with 401.

### See the trace

1. In the console, open the agent and choose the **Traces** tab. You should see one row per question, with its input, output, duration and tokens.
2. Click a row. **Trace Details** opens with its spans: `invoke_agent`, and `chat` under it.

## Part 2: Evaluation

This part adds the evaluation runner to the stack from Part 1, and scores its traces.

### Turn the evaluation runner on

1. Uncomment this line in `.env`:

   ```bash
   COMPOSE_FILE=docker-compose.yml:docker-compose.evaluation.yml
   ```

   The runner takes 1 GB of memory. From a source checkout, build its image first, from the repository's root: `make -C evaluation-job docker-build TAG=dev`.

2. Start the stack again: `docker compose up -d --wait`. You should see an `evaluation-runner` container up in `docker compose ps`.
3. Run `docker compose exec acp acp module health observability` again. Within a minute, its `evaluation-runner` line should say a runner asked for work.

### Set the judge connection

Only LLM judge evaluators need this. Built-in rule-based evaluators, such as **Latency Performance**, and custom code evaluators run without it. Skip to [Create a monitor](#create-a-monitor) if you use only those.

What must exist first, on the AI Gateway:

- An LLM provider, deployed on the gateway, and attached to an agent on its **Configure** page ([Route LLM and MCP calls through the gateway](user-guide.md#route-llm-and-mcp-calls-through-the-gateway)).
- That agent's model configuration, under **Connect to LLM Provider**, shows the **Endpoint URL**, the **Header Name** and an **API Key**. Keep all three.

What `controller.judge_hosts` must list: the host and port of that **Endpoint URL**. On one machine, `docker-compose.evaluation.yml` already lists the bundled gateway, `<GATEWAY_HOST>:19080`, which is `default-default.gateway.localhost:19080` unless you changed `GATEWAY_HOST`. A run whose judge connection names another host fails ([Judge hosts](platform/observability.md#the-evaluation-runner)).

Then, as an ACP Admin (only that role may set it):

1. Open **Evaluators**, in the **Agent management** section of the menu, and click **Judge connection**.
2. Fill in **Address** (the **Endpoint URL**), **Model** (a model the provider serves), **API key header** (the **Header Name**; left empty, `api-key`) and **API key**.
3. Click **Save**. The drawer shows who set it last.

### Create a monitor

Any role with the monitor permissions may do this, such as Developer.

1. Open the agent from Part 1 and choose the **Monitors** tab.
2. Click **Add monitor**.
3. Enter a **Monitor Title**, and choose **Past Traces**.
4. Keep **Start Time** and **End Time** as they are: the last 24 hours, ending now. They must cover the traces you sent.
5. Click **Next**.
6. Choose **Latency Performance**, then **Add evaluator**. It calls no LLM.
7. Click **Create monitor**. The monitor shows in the list.

A **Future Traces** monitor scores only traces sent after it was created: its first run comes one **Run Every (minutes)** interval later, at least 5 minutes ([Monitor runs](platform/observability.md#monitor-runs)).

### Read the scores

1. Wait a minute or two. observability-controller makes a run for a due monitor every minute.
2. Open the monitor from the **Monitors** tab. **Evaluation Summary** shows the average score and how many traces were scored, and **Run Summary** shows the run with its **Run Score**.
3. Click **View all runs**, then the run. **Run Details** opens on its **Scores** tab: each evaluator's mean score, and how many traces it evaluated.
4. Open the **Traces** tab. The **Score** column, at the right end of the table, shows each trace's score.

### Custom evaluators and alerts

- **A custom evaluator.** Open **Evaluators** and click **Create evaluator**. An LLM judge prompt needs ACP Admin or AI Lead; Python code needs ACP Admin ([Evaluation settings](platform/observability.md#evaluation-settings)).
- **Alerts.** Add a notification channel under **Events**, **Destinations**. Events must be on (`EVENTS_MODE`). Then, on a monitor's create or edit page, under **Alerts**, choose **Notification channels** and set **Alert below** for an evaluator ([Set up alerts](platform/observability.md#set-up-alerts)).

## Part 3: Real installs

Each list is in order. The linked section holds the commands.

### One machine with your own ClickHouse

1. Have ready: your ClickHouse's `https://` URL and an admin login on it.
2. In `observability.yaml`, set `clickhouse.url`. In `.env`, set `COMPOSE_PROFILES=observability` and leave `BUNDLED_CLICKHOUSE` out.
3. Start `acp` alone, print the setup SQL, and apply it once as the ClickHouse admin. It creates the five logins; no password goes in a file.
4. Start the stack, and check it as in Part 1.

Steps: [Your own ClickHouse](platform/observability.md#your-own-clickhouse).

### Hybrid mode

1. Have ready: ACP's host name, a CA-signed certificate for it, your ClickHouse, and the addresses agents, gateways and browsers will reach the collector and observability-controller at.
2. On ACP's machine: put HTTPS in front of port 9000, and the certificate on the internal port 9243 (`ACP_INTERNAL_TLS_DIR`).
3. On ACP's machine: set `ACP_MODULES=ai-gateway,observability` in `.env`, leave `observability` out of `COMPOSE_PROFILES`, and set the plane's addresses in `config.yaml`. Start, and restart `acp`.
4. On ACP's machine: make observability-controller's credential. It is shown once.
5. On the plane's machine: copy the bundle's `observability/` folder and `observability.yaml` beside it. Set `clickhouse.url` and `controller.core_host`.
6. On the plane's machine: put the credential in `observability/.env`, then print and apply the setup SQL.
7. On the plane's machine: start it, and put TLS in front of its three ports.
8. For evaluation: the same `COMPOSE_FILE` line in `observability/.env`, and `controller.judge_hosts` in `observability.yaml`.
9. On ACP's machine: check the `channel` line, as in Part 1.

Steps: [Hybrid mode](platform/observability.md#hybrid-mode). Before you expose the ports: [Before exposing the data plane beyond localhost](platform/observability.md#before-exposing-the-data-plane-beyond-localhost).

### Kubernetes

1. Have ready: the product chart installed, a certificate for ACP's internal server, and the addresses agents and browsers will reach.
2. In the product chart: set `internalTls.existingSecret`, and turn the module on with `modules.observability.otlpEndpoint` and `controllerUrl`.
3. In the ACP pod: make observability-controller's credential, and put it in a Secret in the plane's namespace.
4. Install the plane's chart with ACP's internal address, its CA, the credential's Secret and the plane's settings.
5. For evaluation: `runner.enabled` and `config.controller.judge_hosts`.
6. Check it with `acp module health observability` in the ACP pod.

Steps: [Installing](../deployments/helm/observability-plane/README.md#installing) and [The evaluation runner](../deployments/helm/observability-plane/README.md#the-evaluation-runner) in the plane's chart README.

### An organization's own plane

1. Have ready: a host for the plane, your ClickHouse, and the addresses agents, gateways and browsers will reach it at.
2. As an ACP Admin of the organization: open **Infrastructure**, then **Observability plane**, and click **Connect your own**.
3. Follow its steps: download, configure with **Create credential** (shown once), start.
4. On the plane's host: set up the `observability/` folder as in hybrid mode, with that credential.
5. Wait until the page shows **Connected**. Then get each agent a new span key.

Steps: [An organization's own plane](platform/observability.md#an-organizations-own-plane).

## Check it and fix it

See health in two places:

- `docker compose exec acp acp module health observability`: the `channel` line, the collector's newest span, the keys' last download, and the runner's last request for work ([Health](platform/observability.md#health)).
- The console: **Infrastructure**, then **Observability plane**, says which plane serves the organization.

| What you see | Why | What to do |
|---|---|---|
| No **Traces** tab and no **Configure instrumentation** button | The module is off, or no plane serves the organization | Check `COMPOSE_PROFILES` (or `ACP_MODULES`) lists `observability`, and the **Observability plane** page |
| The traces pages show locked | The module is off | As above, then `docker compose up -d --wait` |
| The panel says the observability data plane didn't answer | observability-controller is down or not connected | Check `docker compose ps -a` and the `channel` line, then click **Try again** |
| The agent's exporter logs 401, and the collector logs `missing or empty header` | The key isn't in `Authorization: Bearer`, as with `amp-instrumentation` 0.5.1 | Send it with `OTEL_EXPORTER_OTLP_HEADERS` ([Send spans](#send-spans-from-a-sample-agent)) |
| A span is refused with 401 | The key is wrong or expired, signed by another plane, or observability-controller has been down over 5 minutes | Get a new key; start observability-controller |
| The agent sends, but no trace shows | The SDK sends gRPC, or the header has a literal space | Set `OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf`, and write `Bearer%20<key>` ([From your own OpenTelemetry SDK](platform/observability.md#from-your-own-opentelemetry-sdk)) |
| observability-controller logs that `acp` doesn't accept its credential | `acp`'s database was reset | `docker compose up -d observability-credential && docker compose restart observability-controller` |
| `clickhouse` doesn't start | Docker Engine before 26.0, or Compose before v2.26.0 | Upgrade Docker |
| A monitor run fails after 30 minutes | No evaluation runner asked for work | Turn the runner on ([Part 2](#turn-the-evaluation-runner-on)) |
| An LLM judge fails, and the error names a host | The judge connection's host isn't in `controller.judge_hosts` | Use the gateway's **Endpoint URL**, or add the host ([Judge hosts](platform/observability.md#the-evaluation-runner)) |
| Every LLM judge fails | No `controller.judge_hosts`, or no judge connection | Set both |
| Monitor pages say the observability data plane isn't answering | observability-controller is down | Start it; runs and scores show again |
| In hybrid mode, `acp` doesn't start and logs `failed to start the modules` | `controller_url` is http to another host | Use https |

## Turn it off, and reset

Take `observability` out of `COMPOSE_PROFILES`, stop the plane's containers, and start again ([Turn it off](platform/observability.md#turn-it-off)). Spans and scores stay until the trace store's TTL removes them, 30 days by default.

`docker compose down -v` deletes everything, including users, traces and scores ([Everyday operations](user-guide.md#everyday-operations)).
