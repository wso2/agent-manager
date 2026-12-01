# agent-manager — agent guide

WSO2 Agent Manager: an enterprise control plane to deploy, manage, govern, and observe AI agents at scale. Built on [OpenChoreo](https://github.com/openchoreo/openchoreo) for internal deployments and OpenTelemetry for observability.

This repo is a **multi-aspect monorepo**. Each aspect has its own `AGENTS.md` with the concrete patterns, commands, and gotchas for that stack — **read the aspect guide before working in it**. This root guide is the map and the cross-cutting rules.

## Aspect map

| Aspect | Dir | Stack | Guide |
|---|---|---|---|
| **Control-plane API** | `agent-manager-service/` | Go 1.25, net/http (stdlib), GORM/pgx, gRPC, wire, sqlc, oapi-codegen | [`agent-manager-service/AGENTS.md`](agent-manager-service/AGENTS.md) |
| **Web console** | `console/` | React 19, TS, Vite, pnpm workspaces, Oxygen UI (MUI 7), TanStack Query | [`console/AGENTS.md`](console/AGENTS.md) |
| **Oxygen UI library** | `console/.ai/oxygen-ui/` | WSO2 React component lib | [`console/.ai/oxygen-ui/AGENTS.md`](console/.ai/oxygen-ui/AGENTS.md) |
| **CLI (`amctl`)** | `cli/` | Go, cobra-style, factory-injected deps | [`cli/AGENTS.md`](cli/AGENTS.md) |
| **Trace/observability API** | `agent-manager-observer/` | Go, stdlib `net/http`, `slog` | [`agent-manager-observer/AGENTS.md`](agent-manager-observer/AGENTS.md) |
| **Instrumentation lib** | `libs/amp-instrumentation/` | Python, OpenTelemetry / Traceloop | [`libs/amp-instrumentation/AGENTS.md`](libs/amp-instrumentation/AGENTS.md) |
| **Evaluation lib** | `libs/amp-evaluation/` | Python, Pydantic v2 | [`libs/amp-evaluation/AGENTS.md`](libs/amp-evaluation/AGENTS.md) |
| **Evaluation job** | `evaluation-job/` | Python (Dockerized Argo job) | [`evaluation-job/AGENTS.md`](evaluation-job/AGENTS.md) |
| **Instrumentation init container** | `python-instrumentation-provider/` | Python + Docker (K8s init) | [`python-instrumentation-provider/AGENTS.md`](python-instrumentation-provider/AGENTS.md) |
| **E2E tests** | `test/e2e/` | Go, Ginkgo + Gomega | [`test/e2e/AGENTS.md`](test/e2e/AGENTS.md) |

Other dirs: `deployments/` (Helm charts), `samples/` (example agents), `scripts/` (dev tooling). These have no dedicated guide yet. The documentation site lives in a separate repository, [wso2/docs-agent-platform](https://github.com/wso2/docs-agent-platform).

## Task skills

Repeatable, error-prone procedures are captured as Claude Code skills in `.claude/skills/` (committed, team-shared). They encode the step-by-step recipe and link back to the relevant aspect guide for the "why":

| Skill | Use when |
|---|---|
| `add-api-resource` | Adding/changing a REST endpoint in `agent-manager-service` (spec-first → codegen → RBAC → layers) |
| `add-service-unit-test` | Writing a Go service unit test (mocks, CI lint traps) |
| `add-audit-event` | Recording a security-critical operation in the audit trail, or fixing a route the audit policy cannot label |
| `add-feature-telemetry` | Tracking usage of a new feature: feature taxonomy, server `growthanalytics.Track`, and console actions the UI publishes |
| `add-platform-event` | Making a new feature's operation a subscribable platform event (event catalog, route mapping, non-route publishing) |
| `add-console-api-feature` | Wiring a new backend call into the console (two-file `apis/`+`hooks/` pattern) |
| `add-evaluator` | Adding an evaluator to `amp-evaluation` (type-hint-driven level/mode) |

## How the aspects fit together

```text
console ──HTTP──▶ agent-manager-service ──▶ OpenChoreo / Postgres / Vault / NATS
   │                       │
   │                       └─ orchestrates agent deploys; agents are auto-instrumented by
   │                          python-instrumentation-provider (ships amp-instrumentation)
   │                                                     │
   └──HTTP──▶ agent-manager-observer ──▶ Observer ──▶ OTel traces from instrumented agents
                                                     │
                          evaluation-job ──uses amp-evaluation──▶ fetches those traces, scores them
cli (amctl) ──HTTP──▶ agent-manager-service   (same API as the console)
```

- **`agent-manager-service`** is the hub — the REST/gRPC/WS API the console and CLI both call.
- **Instrumented agents** emit OTel traces (via `amp-instrumentation`, injected by `python-instrumentation-provider`); `agent-manager-observer` serves them to the console; `evaluation-job` scores them via `amp-evaluation`.

## Local dev environment (from repo root)

```bash
make tools        # pinned Go dev tools (codegen, linters, ginkgo) into .tools/bin; versions in tools.mk
make setup        # first-time: tools + Colima + k3d + OpenChoreo + platform + console
make dev-up       # start service + db (compose) and the console (native, background, :3000)
make dev-down     # stop them
make dev-logs     # tail compose logs (service, db)
make dev-rebuild  # full image rebuild
make console      # (re)start the console dev server; BACKGROUND=true to detach
make stop-console # stop the console dev server
make console-logs # tail the background console's log (.make/console.log)
make dev-migrate  # run DB migrations
make e2e-test     # run the e2e suite against the local stack
```

Run `make help` at the root for the full target list (gateway setup, port-forwarding, DB access, codegen helpers, etc.).

## Cross-cutting engineering rules

These apply everywhere; each aspect guide restates the specifics for its stack.

- **Security** — never hardcode secrets (empty defaults that fail at startup). Every route/operation enforces its own authorization; validate the caller's org/tenant against the target resource (defense in depth), don't rely on a shared middleware wildcard.
- **Error handling** — distinguish "not found" from real errors; never flatten an unexpected error into not-found and never silently fall back to a default on a real error. Wrap with context (`%w` in Go).
- **Context propagation** — every I/O method takes and propagates `context.Context` (Go) / passes cancellation through (Python jobs).
- **Concurrency** — never hold a lock across I/O; use atomic upserts, not read-then-write; serialize expensive per-key side effects, not globally.
- **Config** — validate at startup, not first use; check co-dependent values together.
- **Observability** — log with correlation context (org, resource ID, request ID); hot paths at Debug, rare events at Info, destructive ops at Error.
- **Audit trail** — in `agent-manager-service`, every mutating route and MCP tool is audited automatically and a test fails the build if one is not. Operations touching credentials, privileges, membership, deployment or deletion additionally record *what changed* — see the `add-audit-event` skill. Never put a request or response body, or any secret value, into a record. Design and open questions: [discussion #1500](https://github.com/wso2/agent-manager/discussions/1500).
- **Generated code is never hand-edited** — regenerate and commit (OpenAPI types + wire + mocks in the Go service; `dist/` in the console). See the aspect guides for the exact commands.

## License headers

Source files carry the Choreo Labs Apache 2.0 header — not the WSO2 one. Adapt only the comment syntax to the language (`/** … */` for TS/JS, `//` for Go, `#` for Python/shell/YAML):

```ts
/**
 * Copyright (c) <YEAR>, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */
```

- **New file** — `<YEAR>` is the year the file is created, as a single year: `Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).`
- **Modified file** — when you change an existing file, update its header to the Choreo Labs text with a year range in brackets: the first year is the year the file was created (keep the year already in its header), the last is the year of this modification: `Copyright (c) (2017-2026), Choreo Labs LLC. (https://choreolabs.com).` If both years are the same, keep the single year. Don't touch headers of files you are not otherwise changing.
- **Shebang stays first** — in directly executable scripts (shell, Python), keep the `#!` line on line 1 and put the header immediately after it.
- **Don't copy the header from a neighbouring file** — most existing files still carry the WSO2 header. (The service Go files below are the one exception.)
- **Exception — `agent-manager-service/` Go files**: none of the rules above apply to `.go` files there. The `goheader` lint enforces `agent-manager-service/.github/copyright_header.tmpl`, so new and modified `.go` files must match that template (WSO2 text, single four-digit year — a range fails too) or CI lint fails. Use the template, or copy the header from an existing `.go` file in that service, as [`agent-manager-service/AGENTS.md`](agent-manager-service/AGENTS.md) says.

## Releases

- **Platform** — `.github/workflows/release.yml` (and `release-promote.yml` to promote an existing release): images, Helm charts and the install bundle, tagged `amp/v<version>`
- **amctl** — its own version line via `.github/workflows/amctl_release.yaml`, tagged `amctl/v<version>`. The platform release does not ship amctl; see [`cli/AGENTS.md`](cli/AGENTS.md#releases-and-updates)
- **Python libraries** — `amp_instrumentation_release.yaml`, `amp_evaluation_release.yaml`

## Contributing

Design proposals and issue/PR workflow (feature lifecycle, proposal labels) are in [`CONTRIBUTING.md`](CONTRIBUTING.md). Security vulnerabilities → security@wso2.com (do not file a public issue).
