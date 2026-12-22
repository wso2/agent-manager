# ACP developer guide

How to run ACP from source, change it and test it. To install and use a released version, see the [user guide](user-guide.md).

## Repository layout

| Folder | What it holds |
|---|---|
| [acp](../acp) | ACP API, MCP server, module host and embedded console (Go). Builds `acp` (core and modules) and `acp-core` (core only); `acp init` generates the secrets, the gateway's registration token and, for the ThunderID overlay, ACP's ThunderID bootstrap resources (ThunderID and the gateway render their own configuration in Compose) |
| [console](../console) | Web console (React, TypeScript, pnpm workspace) |
| [cli](../cli) | `amctl`, the command-line client (Go) |
| [libs/amp-instrumentation](../libs/amp-instrumentation) | Python auto-instrumentation for agents |
| [deployments/compose](../deployments/compose) | The Docker Compose stack, which is also the release bundle |
| [test/e2e](../test/e2e) | End-to-end and live security tests (Ginkgo) |
| [samples](../samples) | Example agents to run as external agents |
| [docs/platform](platform) | Architecture, database schema and data model, with their generators |

The [architecture diagram](platform/architecture.png) shows how the services fit together. [deployments/compose/README.md](../deployments/compose/README.md) explains the startup order.

## Prerequisites

- Docker Compose v2.26.0 or later, with Docker Engine 26.0 or later (see [the Compose README](../deployments/compose/README.md)). On macOS, `make setup-colima` starts a Colima VM named `acp` with 2 CPUs and 4 GB of memory (set `COLIMA_CPU` and `COLIMA_MEMORY` to change them). Docker Desktop 4.29 or later also works.
- Go 1.26 (see `acp/go.mod`).
- Node.js 22 or later and pnpm 9 for the console.
- Python 3.11 or later, only to work on the Python libraries or run the samples.
- Free ports 3000, 8080, 9000, 9243 and 19080.

## Start the stack

```bash
make setup     # once: installs the pinned Go tools into .tools/bin, then runs make dev-up
make dev-up    # every day after that
```

`make dev-up` starts the Compose stack with `docker-compose.dev.yml` on top:

- The API runs from your checkout under air and reloads when you save a Go file. It migrates the database on every start.
- The console runs as a Vite dev server on http://localhost:3000.
- Everything else (the gateway, and ThunderID with `THUNDER=1`) runs from images.

Sign in at http://localhost:3000 as `admin` with the password `admin` (set `acp.admin_password` in `deployments/compose/config.yaml` before the first start to change it). Settings are in `deployments/compose/config.yaml`; `.env` there is optional.

Other ways to run it:

| Command | What it does |
|---|---|
| `make up` | Builds every image from this checkout and runs the stack as a release would, with the console served by the API on :9000 |
| `make up-core` | The same with the `acp-core` binary: no modules, no AI Gateway (`down-core`, `reset-core` to stop it) |
| `make smoke` / `make smoke-core` | Smoke-tests the running stack (`deployments/compose/scripts/smoke.sh`); `smoke.sh acp-off` checks a stack started with `ACP_MODULES=none` |
| `COMPOSE_PROFILES=observability make up` / `make smoke-observability` | Starts the stack with the observability module and its data plane, then smoke-tests it (`scripts/smoke-observability.sh`) |
| `make dev-down` / `make down` | Stops the stack and keeps its data |
| `make reset` / `make teardown` | Stops the stack and deletes all its data |
| `make dev-rebuild` | Rebuilds the images and restarts |
| `make thunder-reset` | Wipes ThunderID's data and sets it up again (a stack started with `THUNDER=1`) |
| `make help` | Lists everything else |

## Day-to-day commands

| Task | Command |
|---|---|
| API logs | `make service-logs` |
| All stack logs | `make dev-logs` |
| Shell in the API container | `make service-shell` |
| Open the database | `make db-connect` (SQLite) |
| Restart the console | `make console` (`BACKGROUND=true` to detach) |
| Get an API token (ThunderID sign-in, `THUNDER=1`) | `curl -X POST http://thunder.acp.localhost:8080/oauth2/token -u acp-api-client:<IDP_CLIENT_SECRET> -d grant_type=client_credentials -d "scope=<the acp:* scopes you need>"`. ThunderID only puts requested scopes in the token |

If the API looks up but serves old code, check `make service-logs`: air keeps the container running even when the build or the process fails.

## Changing the code

### ACP API

Run these in `acp`:

| When you change | Run |
|---|---|
| Any Go code | `make fmt` (gofumpt; CI rejects unformatted code) and `make lint` |
| The OpenAPI spec | `make spec` |
| Wiring in `wiring/wire.go` or `modules/aigateway/gwwire/wire.go` | `make wire` (regenerates both) |
| A repository or client interface | `make mocks` (needs moq v0.5.3 from `make tools`) |
| The database schema in `db_migrations/schema/001_baseline.yaml`, or a module's in `modules/<dir>/schema/` (the module name without dashes) | `make schema`, which regenerates the SQLite, PostgreSQL and SQL Server migrations and schema files |
| Anything you want to run outside Compose | `make build` (`bin/acp`, `bin/acp-core`; run `make console-embed` first to include the console) |

CI fails if generated code is out of date (`make codegenfmt-check`). Commit the generated files with your change.

A pull request that changes the OpenAPI spec is also compared with the target branch's spec as GitHub merged the pull request onto it, the first parent of the pull request's merge commit (`oasdiff breaking`, version pinned in `tools.mk`). CI fails on ERR-level changes: a removed operation or path, a newly required request field or parameter, a type change, a removed required response property, a removed request enum value. WARN-level changes, such as a removed optional response property, are listed but do not fail. The job summary lists them all. A deliberate break passes when the pull request has the `api-breaking-change` label. Before the comparison CI validates the pull request's spec (`oasdiff validate`); a spec that fails to load or validate fails the check whatever the label, as does any oasdiff failure other than a breaking change. A base spec that does not load is not compared, so it cannot block the pull request that repairs it. To run the check locally, install oasdiff with `make tools-api-check`, then `make api-check`, which validates the spec and compares it with the merge base of `HEAD` and `origin/amp-2.x` (pass `API_BASE=<ref>` to use another ref).

Every route needs an RBAC permission, and operations on credentials, permissions or deletions need an audit event. The [database schema](platform/database-schema.md) explains the tables and the rules they follow.

ACP's settings are in one file, `config.yaml`; an environment variable of a setting's name overrides it, which is how secrets and Kubernetes set them. The [configuration reference](platform/configuration.md) lists every key and says which settings belong to ThunderID, the gateway and the observability data plane instead. The Compose stack reads [`deployments/compose/config.yaml`](../deployments/compose/config.yaml), passes `acp` only `ACP_CONFIG`, `ACP_DATA_DIR`, `ACP_MODULES` and the `STACK_*` values that file reads, and generates its secrets into the `acp-secrets` volume; the console admin's password is `admin` unless `acp.admin_password` is set.

### Modules

The core (organizations, projects, agents, identities, tokens, LLM providers and their templates, MCP servers, events, RBAC and audit) imports no module; everything else, including the AI Gateway, is a module under `acp/modules/`. [Writing a module](platform/modules.md) covers the split, the contract, testing and operation; to add one, follow [Add a module, step by step](platform/modules.md#add-a-module-step-by-step). A module imports only `modkit`, the domain-free libraries under `acp/pkg/` and its own packages; [Module boundaries](platform/modules.md#module-boundaries) gives the rules, and core code that both sides need goes to `pkg/` only when it has no core imports, no global state and no domain. A module reads its settings only through `rt.Config`, declares every one in its manifest, and never declares a setting of a workload it runs beside the server, such as the gateway's. Run `make smoke-core` on `make up-core` and `smoke.sh acp-off` on a stack with `ACP_MODULES=none`, as well as `make smoke` on `make up`, when a change touches the line between the core and a module.

### Console

Run these in `console`:

```bash
pnpm install
pnpm lint
pnpm build
```

[console/UX_GUIDELINES.md](../console/UX_GUIDELINES.md) covers page layout and wording. Components come from Oxygen UI. Pages belong to UI modules; which ones run follows the modules that are on (`GET /api/v2/config`'s `modules`), so a new page needs only its UI module's `serverModule` ([console/AGENTS.md](../console/AGENTS.md)).

### CLI

A plain Go module. Run `go build ./... && go test ./...` in `cli`. `make amctl-build` builds the CLI.

### Diagrams

The architecture and data-model diagrams are generated. Edit the generators in [docs/platform/src](platform/src) and run `docs/platform/src/render.sh` (it needs Python 3 and Google Chrome). It also regenerates the ER diagram in `acp/docs/database-er.md` from `001_baseline.yaml`, so run it after a schema change.

## Tests

[The testing guide](testing.md) lists every kind of test in the repository, which tests a change needs, where their files go, how to run them and which of them CI runs. The ones you will run most:

| Tests | Command | Needs |
|---|---|---|
| API unit tests | `make test-unit` in `acp` | Nothing |
| API integration tests | `make test-integration` in `acp` | Nothing; they run on a throwaway SQLite database |
| One test | `make test-run RUN=<pattern> PKG=./services/` | Nothing |
| Route authorization checks | `make security-test-static` | Nothing |
| End-to-end tests | `make e2e-test` (`SUITE=<name>` or `FOCUS=<regex>` to narrow) | A running stack with ThunderID sign-in, `make up THUNDER=1` ([how](testing.md#running-the-suites-that-need-a-stack)); copy `test/e2e/.env.example` to `test/e2e/.env` first |
| Live security tests | `make security-test-live` | A running stack with ThunderID sign-in, `make up THUNDER=1` |
| Console tests | `pnpm build`, then `pnpm test` in `console` | Nothing |

Tests that call real model providers need provider keys in `test/e2e/.env`. Without them those specs skip.

To try a change the way a user would, register one of the [samples](../samples) as an external agent, attach an LLM provider to it in the console, and run the sample with that provider's connection settings, so its model calls go through the AI Gateway. For the IT Helpdesk sample that is `USE_LLM_PROVIDER=true` with `LLM_PROVIDER_URL` and `LLM_PROVIDER_KEY` from the agent's LLM configuration.

## Helm chart

A release publishes one chart, the product chart in [deployments/helm/acp](../deployments/helm/acp/README.md). It bundles the AI Gateway chart that api-platform publishes (`ai-gateway`, from `oci://ghcr.io/wso2/api-platform/helm-charts`) as a dependency under the alias `aigw`, at the release `deployments/gateway-version` pins. This repository carries no gateway chart and builds no gateway image. The gateway chart is not released from here: the product chart's `mode: gateway` installs only that gateway, for gateways people run themselves. The gateway's settings are the published chart's own, under `aigw.gateway.*`, and the defaults ACP needs are in `deployments/helm/acp/values.yaml`; the gateway Secrets hook (`job-gateway-secrets.yaml`) is this chart's.

After moving the pinned release, refresh the product chart's copy with `make helm-deps`. `Chart.lock` is not committed: the release stamps the product chart's version, and Helm writes the lock as it fetches. Check a change with `bash .github/scripts/test-acp-chart.sh` and `helm lint --strict` on each chart. To run it end to end, build the `acp` image the chart uses by default and import it into the cluster:

```bash
docker build -t acp:dev --build-context console-src=console acp
IMPORT_IMAGES=acp:dev bash .github/scripts/helm-smoke.sh deployments/helm/acp
```

The script creates a k3d cluster, installs the chart with `ci/default-values.yaml` and an internal-server certificate from a test CA, runs `deployments/compose/scripts/smoke.sh acp` against it, installs two more gateways from the same chart in mode `gateway` in the `gw` namespace that must connect over verified TLS, upgrades everything, runs the checks again and checks that the generated Secrets did not change (`REMOTE_GATEWAY=0` leaves the extra gateways out). It needs Docker, k3d, Helm, kubectl, curl and jq, and about 3 GB of memory in the Docker VM. Stop the Compose stack first (`make down`): the smoke test port-forwards the chart to ports 9000 and 9243, which the Compose stack also uses (or set `API_PORT` and `INTERNAL_PORT`). For another image, import it with `IMPORT_IMAGES` and pass `-- --set image.repository=<repo> --set image.tag=<tag>`; `KEEP_CLUSTER=1` keeps the cluster for a look afterward.

### The gateway image tag

`deployments/gateway-version` holds the AI Gateway release: the version of the `ai-gateway` chart and of the `ghcr.io/wso2/api-platform/ai-gateway-controller` and `ai-gateway-runtime` images. Every file that runs the gateway, the product chart's dependency, the Compose stack's defaults and `gateway-standalone/`, gets it from `.github/scripts/stamp-gateway-version.sh`, and `check-gateway-version.sh` fails a pull request whose files disagree. The **Gateway version watch** workflow opens a pull request when ghcr.io has a newer release. Its author, or whoever bumps it by hand with `stamp-gateway-version.sh <version>`, reads what changed in the gateway between the two releases (api-platform's release notes and the gateway's config schema) and adjusts the `aigw.*` overrides in `deployments/helm/acp/values.yaml` and `deployments/compose/gateway/config.toml.tmpl` in the same pull request; changes to the gateway chart's templates, defaults and probes are made in api-platform and reach this repository through a published `ai-gateway` chart release, then `make helm-deps`; the Helm and Compose smokes and the E2E suite prove the pairing. The policy settings both sides write are checked by `check-gateway-policy-defaults.sh`.

## Releases

A release is cut from `amp-2.x` by the **Choreo AI and Agent Management Release** workflow (`.github/workflows/release.yml`), run by hand with three inputs:

- `product`: a row of [products.yaml](../acp/config/products.yaml), today only `ai-gateway`. A product is the core plus the modules on by default; it names the Compose bundle, the Helm chart and the release ([Products](platform/modules.md#products)).
- `target_version`: `X.Y.Z`, or a pre-release `X.Y.Z-m1` (milestone), `X.Y.Z-alpha`, `-beta` or `-rc`, numbered from 2 when there are several (`-alpha2`, `-rc2`). `.github/scripts/release-version.sh` checks it. A pre-release moves no `<dist>/v<major>` tag, cuts no patch branch, is marked as a pre-release and not as latest, and points the console's documentation links at `/docs/latest`; a final release needs its docs version published first.
- `source-ref`: the branch or commit to release from. It defaults to `main`, so set it to `amp-2.x` (or a commit on it) for a 2.x release.

Each product has names of its own, from its dist name (`choreo-ai-gateway`), so two products can both release 2.0.0: the tag `<dist>/v<version>`, the release branch `<dist>-<version>`, the patch branch `<dist>-patch-X.Y.x`, and the image tag `<dist>-<version>`. The workflow tags `<dist>/v<version>`, builds and pushes the `acp`, `observability-controller`, `evaluation-runner` and `agent-discovery-scanner` images to `<registry>/<org>/agent-manager/<image>:<dist>-<version>`, stamps the product into the release commit, runs the smoke test against the Compose bundle and the packaged Helm charts, pushes the product chart to `oci://<registry>/<org>/agent-manager/helm-charts/<dist>` and the observability plane's chart to `.../helm-charts/<dist>-observability-plane`, both at the release version (`.github/scripts/package-charts.sh`), and drafts a GitHub release with the bundle (`<dist>-<version>.tar.gz` and `.zip`), the `acp` archives and the install commands. Read the draft, then publish it. **Release Promotion** (`release-promote.yml`) turns a pre-release into its final release (`2.0.0-rc2` to `2.0.0`) by retagging the same images and charts, without rebuilding.

To try a release without touching `wso2/agent-manager`, run the workflow on your fork: set the repository variable `AMP_REGISTRY_ORG` to your lowercase GitHub user (and `AMP_REGISTRY` if not `ghcr.io`), and enable Actions. Jobs run on GitHub-hosted runners outside `wso2`. GHCR may make new packages private on a personal account, so make the `agent-manager/*` images and charts public there before installing from them. A failed run with a version whose tag exists stops at once; delete the tag, the `<dist>-<version>` branch and the draft release, then run it again.

## Commits and pull requests
## Commits and pull requests

- Write commit subjects in the imperative mood, under 50 characters, with a body that explains why. Don't use `type(scope):` prefixes.
- Fill in every section of the [pull request template](../pull_request_template.md).
- [CONTRIBUTING.md](../CONTRIBUTING.md) covers issues, discussions and design proposals.
