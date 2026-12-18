# Testing guide

Which tests a change needs, where their files go, how to run them and which of them CI runs. The guides for each part of the repository hold the details; this page links to them.

## The test types

| Type | Covers | Files | Run locally | CI runs it on |
|---|---|---|---|---|
| API unit tests | Service logic with mocked repositories and clients, middleware, config, module logic | `*_test.go` next to the code in `agent-manager-service`, **no build tag** | `make test-unit` in `agent-manager-service`; one test with `make test-run RUN=<pattern> PKG=./services/` | PRs that touch `agent-manager-service/**` |
| Route and permission invariants | Every route is authorized and audited, every permission has an owner and reaches roles and ThunderID, each module's `x-amp-module` operations in the spec match its routes and no core route is tagged | `agent-manager-service/api/*_invariant_test.go`, `api/audit_coverage_test.go`, `rbac/*_test.go` | `make security-test-static` (repository root), or as part of `make test-unit` | Same as unit tests |
| API integration tests | Repositories, SQL, transactions, migrations, the module host, and requests through the real router | `*_test.go` with `//go:build integration` on line 1; API-level ones in `agent-manager-service/tests/` | `make test-integration` (SQLite); `DB_DRIVER=postgres make test-integration` or `DB_DRIVER=sqlserver make test-integration` (the server in `.env.test`) | PRs that touch `agent-manager-service/**`, on SQLite, PostgreSQL, SQL Server 2022 and SQL Server 2025 |
| End-to-end API tests | User flows over the public API of a running stack, with every module on (a suite whose module is off skips itself) | `test/e2e/tests/<domain>/` | `COMPOSE_PROFILES=observability,ai-hub make up THUNDER=1` in ThunderID sign-in mode ([below](#running-the-suites-that-need-a-stack)), then `make e2e-test` (`SUITE=<domain>`, `FOCUS=<regex>`) | Every PR to `amp-2.x` except documentation-only ones; release, promotion and nightly. Not on PRs to `main` |
| End-to-end CLI tests | `amctl` as a user runs it: exit codes and `--json` envelopes | `test/e2e/tests/cli/<group>/` | `make e2e-test SUITE=cli` | Same as end-to-end API tests |
| Live security tests | The scope matrix, roles, tokens and agent identity against a running stack | `test/e2e/security/<area>/` | `make security-test-live` (`SUITE=`, `FOCUS=`) | Same as end-to-end API tests |
| Compose smoke test | Sign-in, the core API, which operations each distribution serves and which answer `501 module_disabled`, the console files; with the observability profile, a span through the collector to observability-controller | `deployments/compose/scripts/smoke.sh`, `scripts/smoke-observability.sh` | `make up` then `make smoke`; `make down`, `make up-core`, then `make smoke-core` (file sign-in); `COMPOSE_PROFILES=observability make up` then `make smoke-observability` | PRs to `amp-2.x` that touch `agent-manager-service/**` or `deployments/compose/**` (`amp`, `amp-core`, `amp` with every module off (`amp-off`), and the observability profile); the release, on its published images (`amp` and the observability profile), before it drafts the GitHub release |
| Helm chart smoke | The chart installs on k3d, the Compose smoke checks (`smoke.sh amp`) pass against it, two gateways from the same chart in mode `gateway` in another namespace connect over verified TLS, and `helm upgrade` keeps the generated Secrets, plus `helm lint --strict`, the rendered manifests (`test-gateway-chart.sh`, `test-amp-chart.sh`) and kubeconform | `deployments/helm/`, `.github/scripts/helm-smoke.sh`, `.github/scripts/test-gateway-chart.sh`, `.github/scripts/test-amp-chart.sh`, `.github/workflows/helm-smoke.yaml` | `helm dependency build deployments/helm/amp`, `docker build -t amp-api:dev --build-context console-src=console agent-manager-service`, stop the Compose stack (`make down`, it uses the same ports), then `IMPORT_IMAGES=amp-api:dev bash .github/scripts/helm-smoke.sh deployments/helm/amp` (needs Docker, k3d, Helm, kubectl, curl and jq) | PRs that touch `deployments/helm/**` or `smoke.sh`; nightly; the release, on the packaged chart |
| Console browser journeys | Critical user journeys in the console, in Chromium: sign-in, projects, external agents, LLM providers, gateways, members | `test/ui-e2e/tests/` (Playwright, [README](../test/ui-e2e/README.md)) | `make up`, then `npm ci && npx playwright test` in `test/ui-e2e` ([below](#console-browser-journeys-testui-e2e)) | PRs to `amp-2.x` that touch `console/**`, `agent-manager-service/**`, `test/ui-e2e/**` or `deployments/compose/**`, except documentation-only ones |
| Release archives | `amp` builds for all five release platforms, archive names and contents, `checksums.txt`, a stale console is never embedded; promotion carries archives over; the Compose bundle's `.zip` holds the same files as its `.tar.gz` | `.github/scripts/test-build-amp-archives.sh`, `.github/scripts/test-promote-amp-archives.sh` | `bash .github/scripts/test-build-amp-archives.sh` (`ALL_TARGETS=1` for all five), `bash .github/scripts/test-promote-amp-archives.sh`; `make amp-release-dry-run` builds the real archives with the console | PRs that touch `agent-manager-service/**` (cross-compile), `console/**` (one archive with the console) or `.github/scripts/**` (promotion) |
| Release scripts | The release workflows run from a fork, release versions and pre-release labels (`X.Y.Z-m1`, `-alpha`, `-rc2`), and products: what `stamp-product.sh` writes into the Compose stack and the chart, and the bundle's name and folder | `.github/scripts/test-release-settings.sh`, `test-release-version.sh`, `test-stamp-product.sh` | `bash .github/scripts/<test>.sh` (`test-stamp-product.sh` needs Go and zip; its chart checks run when Helm is installed) | PRs that touch `deployments/**`, `.github/scripts/**`, the release workflows or `products.yaml` |
| Customer-built `amp` image | `deployments/compose/image/Dockerfile` builds from a release archive on the default base and on Red Hat UBI, and the Compose bundle passes the smoke test on each | `.github/workflows/amp-image-smoke.yaml` | Build the archives (`bash .github/scripts/build-amp-archives.sh --version 0.0.0-dev --skip-console --output-dir <dir>`), `docker build -f deployments/compose/image/Dockerfile [--build-arg BASE_IMAGE=…] -t amp-custom <dir>`, then `AMP_API_IMAGE=amp-custom docker compose up -d --wait` and `scripts/smoke.sh amp --no-console` in `deployments/compose` | PRs that touch `deployments/compose/**`, `agent-manager-service/**` or the archive build script |
| File sign-in smoke | `auth.mode: file`: the generated user file, sign-in, the console's auth mode | `.github/workflows/file-auth-smoke.yaml` | The steps in that workflow | PRs that touch sign-in, config or `deployments/compose/**` |
| CLI unit tests | Each `amctl` command's `runX` function, clients, config | `cli/pkg/**/*_test.go` | `make amctl-test`, or `go test ./...` in `cli` | PRs that touch `cli/**`, and OpenAPI changes (client drift check) |
| Console unit tests | Hooks, API clients, components, utilities (Vitest, jsdom) | `*.test.ts(x)` next to the code under `console/workspaces` | `pnpm build` once, then `pnpm test` in `console`, or `pnpm run test` in one package | PRs that touch `console/**` |
| Instrumentation library | `libs/amp-instrumentation` (pytest, ruff, mypy) | `libs/amp-instrumentation/tests/` | `pytest` in the library | PRs that touch the library |
| Evaluation library | `libs/amp-evaluation` | `libs/amp-evaluation/tests/` | `pytest` | PRs that touch `libs/amp-evaluation/**` or `evaluation-job/**`: the tests, on Python 3.13, in the evaluation runner's checks |
| Evaluation runner | `evaluation-job`: the work loop against a fake server, the scorer, the sandbox; and the sandbox attacked in the built image | `evaluation-job/test_*.py` | On Python 3.13: `make test`, and `make docker-build sandbox-test` for the image, in `evaluation-job` | PRs that touch `evaluation-job/**` or `libs/amp-evaluation/**` |
| Instrumentation matrix | Each provider, framework and Python version emits spans the observability module can parse | `test/instrumentation-matrix/` | `nox -s emission -- --cell-id=<id>` ([README](../test/instrumentation-matrix/README.md)) | PRs that touch instrumentation, the contract generator or the matrix; nightly on `main` |
| Sample smoke tests | Each sample against a model stub, and as an external agent on a running stack | `test/sample-smoke/<sample>/` | [test/sample-smoke/README.md](../test/sample-smoke/README.md) | PRs that touch that sample; the manual-instrumentation sample also on `agent-manager-service/**` |
| Secret scan | New commits, with gitleaks | `.github/workflows/secret-scan.yml`, `.gitleaksignore` | `gitleaks git` | Every PR |

## Which tests does my change need?

Start from the row that matches the change. A change that spans rows needs each row's tests.

| Change | Tests to add | Where |
|---|---|---|
| Service logic | A unit test with mocked repositories and clients | `agent-manager-service/services/<service>_unit_test.go`, or the service's existing unit test file |
| Repository, SQL or migration | An integration test, passing on SQLite, PostgreSQL and SQL Server. Never unit-test a repository with a mocked repository | Next to the repository, `//go:build integration` |
| Core schema (`db_migrations/schema/001_baseline.yaml`) | Run `make schema`; `TestBaselinesAreGenerated` fails if the rendered migrations are stale. Add an integration test when the change carries a constraint or data the code relies on | `agent-manager-service/db_migrations/` |
| A REST route in the core | A unit test for the service, an API-level integration test when the behaviour spans controller, service and repository, and an e2e spec when it changes a user flow. The spec and code generation steps are in the `add-api-resource` skill | `agent-manager-service/tests/<operation>_test.go`, `test/e2e/tests/<domain>/` |
| A new permission or scope | The invariants fail until the permission is granted to a role, listed in the ThunderID bootstrap (`ampinit/templates/thunder/bootstrap/50-amp-api-client.yaml` and `60-amp-resource-server.yaml`) and requested by the e2e client (`ampScopes` in `test/e2e/framework/auth.go`). Add the route to the scope matrix when it deletes, disables or archives something, or changes roles, credentials or membership | `test/e2e/security/authz/scope_matrix_test.go` |
| A role or role policy | A live security spec | `test/e2e/security/roles/` |
| A new module or module routes | Unit tests, an integration test in the style of `TestModuleContract`, the invariant registrations, and smoke checks for the module's routes | [Writing a module → Testing](platform/modules.md#testing) |
| Anything on the line between the core and a module | Run all three smoke variants (`amp`, `amp-core`, `amp-off`) | `deployments/compose/scripts/smoke.sh` |
| An `amctl` command | A unit test of `runX` built from a hand-made `*XxxOptions`; an e2e CLI spec for a user-visible flow | `cli/pkg/cmd/<group>/<command>_test.go`, `test/e2e/tests/cli/<group>/` |
| A console hook, API function or component | A Vitest test next to the file. API functions live in `apis/` and hooks in `hooks/` (`add-console-api-feature` skill) | `<name>.test.ts` or `<name>.test.tsx` |
| A console page a critical journey passes through | Update the journey's page object and spec; a new critical journey gets its own spec | `test/ui-e2e/pages/`, `test/ui-e2e/tests/` |
| Sign-in or configuration | Unit tests, plus the file sign-in smoke (runs on its own) and the e2e suites (ThunderID sign-in) | — |
| The Compose stack | `make up` and `make smoke`; add smoke checks for new routes | `deployments/compose/` |
| The Helm charts | `bash .github/scripts/test-gateway-chart.sh`, `bash .github/scripts/test-amp-chart.sh`, `helm lint --strict` on each chart and `IMPORT_IMAGES=amp-api:dev bash .github/scripts/helm-smoke.sh deployments/helm/amp`; a gateway setting goes into the gateway chart and `deployments/compose/gateway/config.toml.tmpl` together (`check-gateway-policy-defaults.sh`); a setting the Compose stack gains usually needs a chart value too | `deployments/helm/amp/` |
| The release workflows, a release script or a product | The matching script test, and a release run on your fork ([Releases](developer-guide.md#releases)) | `.github/scripts/test-*.sh` |
| The instrumentation library, or the span attributes the observability module reads | pytest or Go tests, a matrix cell when the emitted spans change, and `make gen-instrumentation-contract` when the module's reads change | [RUNBOOK](../test/instrumentation-matrix/RUNBOOK.md) |
| A sample | Its local smoke, and its platform smoke if it has one | `test/sample-smoke/<sample>/` |
| An evaluator | pytest | `libs/amp-evaluation/tests/` |

## Conventions

### API (`agent-manager-service`)

- The build tag on line 1 decides the tier: none is a unit test, `//go:build integration` is an integration test. The details, mocks and shared helpers are in [agent-manager-service/AGENTS.md → Testing](../agent-manager-service/AGENTS.md#testing).
- Mocks are generated with moq (`make mocks`). Don't hand-write a mock for an interface that has a `//go:generate moq` directive.
- CI lints test files with the same rules as other code.
- API-level tests in `tests/` build the router with `apitestutils.MakeAppClientWithDeps` and the dependencies they replace in `wiring.TestClients`; `tests/modules/testmod` is a complete example module.
- Route authorization invariants are named `TestSecurityInvariant*`; `make security-test-static` selects them by that prefix.
- Use `make test-integration`, not `make test`: `make test` runs against the database in `.env`.
- On PostgreSQL, `scripts/run_tests_isolated.sh` treats the user in `.env.test` as an admin: it recreates the database, applies `deployments/compose/db/postgres/schema.sql` as an owner role, and runs the tests as a role that can only read and write data, as a real install does. A test that needs to create a database or a table (a scratch database, a test-only module) connects as the admin through `db/dbtest` (`PostgresAdmin`, `AdminDB`, `ScratchPostgres`).
- On SQL Server it does the same through `scripts/sqlserver_provision.sh`: the database with row versioning on, `deployments/compose/db/sqlserver/schema.sql` applied by an owner user, and the tests run as a user that can only read and write data. The scratch helpers are `SQLServerAdmin` and `ScratchSQLServer`. To run it locally, start a server and put its admin login in `.env.test` with `DB_PORT=1433`, then run `DB_DRIVER=sqlserver make test-integration`; with `MSSQL_CONTAINER=<container>` set, `sqlcmd` runs inside that container:

  ```bash
  docker run -d --name amp-mssql -e ACCEPT_EULA=Y -e MSSQL_SA_PASSWORD='<password>' -p 1433:1433 mcr.microsoft.com/mssql/server:2025-latest
  ```

  The image is amd64 only: on Apple silicon, run it in a Docker VM with Rosetta (for example `colima start --vm-type vz --vz-rosetta`). The SQL Server container's certificate is self-signed, so set `DB_SSL_MODE=require` in `.env.test`.
- Write a test's own SQL (a scratch table, a raw update) so it runs on all three databases, or give SQL Server its form: it has no `CREATE TABLE IF NOT EXISTS` (`IF OBJECT_ID(N'name', N'U') IS NULL CREATE TABLE …`), no `TRUE`/`FALSE` literals and no `LIMIT`; its `TIMESTAMP` is a row version, not a time; and text compared with the schema's columns needs their collation, `Latin1_General_100_BIN2`. JSON goes in as text, not `[]byte`.

### End-to-end and live security (`test/e2e`)

- Put the raw API call in `operations/<domain>/`, the spec in `tests/<domain>/`, and shared fixtures in `testsetup/`. [test/e2e/README.md](../test/e2e/README.md) covers the layout and [test/e2e/AGENTS.md](../test/e2e/AGENTS.md) the HTTP and CLI stacks.
- Suites run with several processes. Create a resource that several `Describe` blocks share in `SynchronizedBeforeSuite`, never in `BeforeSuite`.
- Name resources with a prefix constant from `test/e2e/framework/shared_agent.go` (`e2e-test-` for API specs), so leftovers are easy to find and the cleanup suite can remove them.
- Live security suites live in `test/e2e/security/`, outside `tests/`, so `make e2e-test` does not run them. They run with one process by default.
- A spec that needs a real model provider key skips itself when the key is not set, because pull requests from forks get no repository secrets.

### Smoke tests

- `smoke-gateway-standalone.sh` runs `gateway-standalone/` against a running Compose stack (`make up`) and checks the gateway connects; the Compose smoke workflow and the release run it.

- `smoke.sh` names the routes each distribution serves. A new module route needs a line there.
- The smoke test signs in as the admin, so the stack must run with file sign-in, the default. The e2e suites need ThunderID sign-in instead; see [Running the suites that need a stack](#running-the-suites-that-need-a-stack).

### Console browser journeys (`test/ui-e2e`)

- Playwright, Chromium only, in its own npm package (not the console's pnpm workspace). One page object per page in `pages/`; find elements by role and accessible name. A control with no accessible name gets an `aria-label` in the component.
- Import `test` from `support/fixtures.ts`: tests start signed in as the admin, each worker gets its own project, and `api` sets up, cleans up and reads back through the API. Name resources with `uniqueName()` (prefix `uie2e-`).
- The suite needs file sign-in, the stack's default, so it can't share a stack with `make e2e-test`. It reads the admin password like the smoke test: `AMP_ADMIN_PASSWORD`, else the running `amp-api` container.
- CI also runs it with `AMP_AUTH_MODE=idp` (ThunderID) and, as `UI E2E (oidc)`, with `AMP_AUTH_MODE=oidc`: idp sign-in through the mock OpenID Connect provider of `.github/compose/oidc.yml`, which checks the console's OIDC client against a provider that isn't ThunderID. The [suite's README](../test/ui-e2e/README.md) has the commands.
- To run it: `make up`, then in `test/ui-e2e` run `npm ci`, `npx playwright install chromium` and `npx playwright test`. A failed test keeps a trace and a screenshot; `npx playwright show-report` opens them. CI uploads the report when the job fails.

### CLI (`cli`)

- Test `runX(ctx, opts)`, not the cobra `RunE` path. Capture output with `iostreams.Test()`. [cli/AGENTS.md → Testing](../cli/AGENTS.md#testing).

### Console (`console`)

- Vitest with jsdom and `globals: true`; one `vitest.config.ts` per package. To add the first test to a package, copy the `test` script and `vitest.config.ts` from `workspaces/libs/shared-component`. Keep `console/vitest.jsdom-storage.ts` in `setupFiles`: Node 25 and later define their own `localStorage` and `sessionStorage`, which would otherwise shadow jsdom's. The path is relative to the package, so adjust it to the package's depth: `../../../vitest.jsdom-storage.ts` from `workspaces/libs/<lib>`, `../../../../../vitest.jsdom-storage.ts` from `workspaces/ui-modules/<module>/pages/<page>`.
- `pnpm test` in `console` runs every package, as CI does: two at a time, because each starts a worker for nearly every core, and with a 30-second limit per test instead of Vitest's 5. If a run fails with `Timeout calling "onTaskUpdate"` although its tests passed, add `console/vitest.yield-between-tests.ts` to the package's `setupFiles`.
- Tests import the other workspace packages from their built output: run `pnpm build` before `pnpm test`, and again after changing a package that a test imports.

### Python

- Each library has its own `AGENTS.md` with lint, type-check and test commands. Sample platform smokes need the stack in ThunderID sign-in mode (`make up THUNDER=1` with `auth.mode: idp` in `amp.yaml`).

## Running the suites that need a stack

The suites need different sign-in modes, so they can't all run against one stack. The stack's default is file sign-in (`auth.mode: file`), where the API accepts only tokens it issues itself.

| Suites | Sign-in mode | Stack |
|---|---|---|
| `make smoke`, `make smoke-core`, `smoke.sh amp-off`, the console browser journeys | file (the default) | `make up` or `make up-core` as shipped |
| `make e2e-test`, `make security-test-live`, sample platform smokes | ThunderID (`idp`): they sign in with client credentials against ThunderID | `make up THUNDER=1`, which adds ThunderID (`.github/compose/thunder.yml`), with idp sign-in set in `deployments/compose/amp.yaml` |

```yaml
auth:
  mode: idp
default:
  org_ou_id: 01900000-0000-7000-8000-000000000001   # ThunderID's organization, so the bundled gateway registers there
```

Set them in `amp.yaml`, the file mounted into `amp-api`: `.env` only fills in the Compose files, which pass neither setting to `amp-api`. Don't set `KEY_MANAGER_JWKS_URL`: with no `idp.issuer`, the overlay's ThunderID is the provider and the API uses its key set. Set `org_ou_id` before the stack's first start, as [the Compose README explains](../deployments/compose/README.md#starting-with-an-identity-provider). Run `make down` and `make up THUNDER=1` after changing `amp.yaml`. To go back to file sign-in for the smoke test, set `auth.mode: file` and run `make down` and `make up`.

For the e2e and live security suites:

1. Start the stack in ThunderID mode as above (or `make dev-up THUNDER=1` to run the API from source).
2. Copy `test/e2e/.env.example` to `test/e2e/.env`. Set `OPENAI_API_KEY` to run the specs that call a model; without it they skip. `make e2e-test` reads the stack's generated client secrets from the `amp-api` container.
3. Run `make e2e-test` and `make security-test-live`.

The full stack (`make up`) and the core stack (`make up-core`) use the same ports. Stop one with `make down` or `make down-core` before you start the other.

CI starts the same stack with `.github/actions/amp-dev-stack`, which fixes the client secrets and the admin password through `.github/scripts/compose-ci-settings.sh`. Change both that script and `test/e2e/framework/config.go` if one of those values changes.

## Coverage

CI checks coverage on every pull request for the API, the CLI and the console, with two rules from each part's `coverage-gate.json`. Nothing needs updating after a normal change.

- **Minimums.** The part's overall coverage must stay at or above `overall_min`, and every area (a Go package, a console package) at or above `area_min`, new areas included. Areas below `area_min` today are listed in `area_exceptions` with their own floor; when you raise one past `area_min`, remove its entry (the job summary warns about entries that no longer apply). Go areas count statements, console areas lines. Lowering a minimum means changing `coverage-gate.json` in the pull request, where reviewers see it.
- **Changed lines.** Of the lines your pull request adds or changes that coverage counts, at least `changed_min` percent (80) must be covered by tests. Comments, blank lines, imports, test files and excluded files don't count. Below `changed_min_lines` (10) such lines, the result is reported but doesn't fail. The Go coverage runs compile every package, tested or not, so a Go file missing from the profile doesn't count: a build tag or platform left it out (`//go:build`, `_windows.go`), or it holds only types, vars and consts. A Go block can span comments and blank lines; only the lines that hold code count. A change to the source of a console package that has no coverage report fails the check (add tests, or list the package in `no_coverage_packages` if it deliberately runs none).

When the changed-line rule fails for a good reason (code only an end-to-end test can reach, for example), a maintainer adds the `coverage-exception` label and re-runs the failed coverage job; the rule is then reported, not enforced. The label never relaxes the minimums.

Generated code (OpenAPI types, moq mocks, wire, generated clients) is left out; each Go module's exclusions are in its `coverage-excludes.txt`, the console's in `console/vitest.coverage.ts`. The job summary lists every area against its minimum and the uncovered changed lines per file.

| Area | Config | Check locally |
|---|---|---|
| API (`agent-manager-service`), unit and integration tests merged | `agent-manager-service/coverage-gate.json` | `make test-coverage && make coverage-check` in `agent-manager-service`: a report only, because CI also runs the PostgreSQL integration tests, so packages with PostgreSQL-only code (such as `db`) read lower on SQLite |
| CLI | `cli/coverage-gate.json` | `make amctl-coverage-check` at the repository root (a report only) |
| Console, lines per package | `console/coverage-gate.json` | `pnpm build && pnpm test:coverage` in `console`, then `python3 ../scripts/coverage/console_summary.py /tmp/console.json && python3 ../scripts/coverage/gate.py /tmp/console.json coverage-gate.json --console-root . --repo-root .. --report-only` |

Changed lines are counted against `upstream/amp-2.x` by default; set `BASE=` for the Make targets, or `--base` for `gate.py`, when your branch targets something else. Locally, without a reachable base the changed-line check is skipped; in CI a missing base fails the job.

### How the check runs

Each part's CI job runs its tests with coverage, then two scripts from `scripts/coverage/`:

1. A summary script turns the raw coverage into one number per area: `go_summary.py` reads the Go cover profiles (for the API, the unit, SQLite, PostgreSQL and SQL Server 2025 runs merged, a block counting as covered if any run hit it), `console_summary.py` reads each console package's `coverage/coverage-summary.json`.
2. `gate.py` checks that summary against `coverage-gate.json`, then finds the lines your pull request adds or changes (`git diff` against the merge base with the target branch) and looks each one up in the line-level report: the Go cover profiles, or each console package's `coverage/lcov.info` (`changed_lines.py` does the mapping). A line the report doesn't list, such as a comment or a declaration, isn't counted.

| Part | CI job | Workflow |
|---|---|---|
| API | `Coverage`, after the unit and both integration jobs | `agent-manager-service-pr-checks.yaml` |
| CLI | `PR Checks` | `amctl-pr-checks.yaml` |
| Console | `test` | `amp-console-package-pr-checks.yaml` |

A change under `scripts/coverage/` runs all three, and the scripts' own unit tests run in `coverage-scripts-checks.yaml` (`python3 -m unittest discover -s scripts/coverage/tests`).

### When the check fails

Open the failed job's summary: it lists the areas below their minimum and, per file, the uncovered changed lines (for example `gwsvc/llm.go: 40-52`).

- **Changed lines below 80%:** add tests that run those lines. If they can't be reached from a unit or integration test, say why in the pull request and ask a maintainer for the `coverage-exception` label.
- **An area below its minimum:** add tests to that package. A new package starts at `area_min` like any other.
- **An intended drop** (code removed or moved to another package): lower the minimum or the area's exception in `coverage-gate.json` in the same pull request, and say why.
- **A console package has no coverage report:** add tests so `pnpm test:coverage` writes one, or, for a package with nothing to test (types, config), add it to `no_coverage_packages`.
- **An exception warning:** the area is now at or above `area_min`, or no longer exists; remove its entry from `area_exceptions`.

The e2e job also reports which API routes the e2e and live security suites called. The API logs each request's matched route when `LOG_ROUTE_HITS` is on, and `scripts/coverage/route_coverage.py` compares the hits with every registered route. Routes no user calls are listed with a reason in `test/e2e/route-exemptions.yaml`. The report doesn't fail the job yet.

## What CI does not run on a pull request

- The evaluation library's lint, type check and tests on Python 3.10 to 3.12 (`libs/amp-evaluation`): they run by hand. A change to the library does run its tests on Python 3.13, in the evaluation runner's checks.
- The heavy tier of the instrumentation matrix: it is off (repository variable `AMP_MATRIX_HEAVY_TIER`), because the released `amp-instrumentation` sends the agent key only as `x-amp-api-key`, and the observability collector takes it only as a bearer token.
- Sample platform smokes run only when their sample changes, apart from the manual-instrumentation sample.
- `compose-smoke` builds the image without the console, so a change to how the API serves the console needs `make up` and `make smoke` locally.
- Scheduled workflows run on `main` only, and PRs to `main` don't run the end-to-end suites.

Run these yourself when your change touches them, and say so in the pull request's *Automation tests* section.
