# API v2 and the `acp.choreolabs.com` domain — design

**Date:** 2026-12-18
**Branch:** `amp-2.x`
**Status:** approved approach (B), pending plan

---

## 1. Intent

Two renames, done together in one change:

1. **The product REST API moves from `/api/v1` to `/api/v2`.**
2. **The document group domain moves from `ai-control-plane.choreolabs.com` to
   `acp.choreolabs.com`** — both the `apiVersion` group *and* the three
   annotation keys.

The document group does **not** take the URL's version. It becomes
`acp.choreolabs.com/v1alpha1` — see §1.2.

### Why the group stays at v1

This is not an oversight. `agent-manager-service/docs/proposals/v2-PROPOSAL.md`
§1 already decided it, Kubernetes-style: **the URL version and the document
schema version are independent axes.** The URL version tracks breaking
transport changes (paths, auth, scoping). The group version tracks breaking
*document schema* changes. Conflating them would force a URL bump on every
payload change. This is still the first version of the AMP document format, so
it stays `v1` even while it ships on `/api/v2`.

The domain rename is a separate, orthogonal change that happens to touch the
same strings.

### 1.2 Why the group is `v1alpha1`, not `v1`

`v2-PROPOSAL.md` §1 argued for `v1`. That reasoning settled *which axis gets
bumped*, and it still holds — but it did not weigh the **stability suffix**,
which is a signal on the schema axis and independent of the URL version.
`acp.choreolabs.com/v1alpha1` served on `/api/v2` is fully coherent under the
same two-axes logic.

`v1alpha1` is right here because:

- **The schema is not settled.** `v2-PROPOSAL.md` still has document-model work
  in flight — the document-only payload model, `metadata.project`, the deletion
  of the `*ListItem` family. `v1` would be a promise that work would break.
- **The on-prem product is in alpha.** The suffix reserves the right to change
  the schema incompatibly without a migration path, which is exactly the
  latitude an alpha needs.
- **Precedent exists in-tree.** `cli/pkg/cmd/agent/create/manifest.go:29`
  already ships `agent-manager.choreolabs.com/v1alpha1`. Not new vocabulary.
- **It costs nothing extra.** Every check is literal string equality
  (`if doc.ApiVersion != GroupVersion`). No conversion machinery, no
  multi-version serving. Same one-line change as `v1`.
- **The costs are asymmetric.** `v1alpha1` → `v1beta1` → `v1` is a signposted
  progression. `v1` followed by a forced break costs the same customer-file
  migration *and* the promise.

**Accepted cost:** promoting to `v1` later forces another edit of every customer
file unless conversion is built. The trade is one more *planned* migration
later against an *unplanned* broken promise later.

**Consequence:** `v2-PROPOSAL.md` §1's document-schema row now contradicts this
and must be rewritten (§9).

**Explicitly not in scope:** amctl's own local manifest group
(`agent-manager.choreolabs.com/v1alpha1`, `cli/pkg/cmd/agent/create/manifest.go`)
is a third group, validated client-side and never sent as an `apiVersion`.
Folding it into `acp.choreolabs.com` is a separate decision.

---

## 2. Goals

- Every request the console, `amctl`, the e2e suites and the samples make
  against amp-api goes to `/api/v2`.
- Every document amp-api accepts, emits or validates carries
  `apiVersion: acp.choreolabs.com/v1alpha1`.
- Every annotation key amp-api reads or writes is under `acp.choreolabs.com`.
- The version is legible in the source, not just on the wire: the spec file,
  the generated Go package and the codegen commands say `v2`.
- The full test suite, both codegen pipelines and the smoke scripts pass on the
  renamed surface.

## 3. Non-goals

- **No dual-run.** `/api/v1` is removed, not deprecated alongside `/api/v2`.
  `v2-PROPOSAL.md` already decided there is no dual-run period and that every
  consumer migrates at once.
- **No payload, path-shape, scoping or auth changes.** The broader v2 work in
  `v2-PROPOSAL.md` (dropping `{orgName}` from paths, removing the 501 routes,
  the document-only payload model) is explicitly *not* in this change. This is
  the version-string and domain rename only.
- **No migration shim** that rewrites old annotation keys to new ones on read.
- **Scopes in the spec are NOT part of this change.** Declaring per-operation
  `security:` scopes was considered and deliberately split out as a separate
  task. It is safe to defer: enforcement already lives in the code (`rbac` plus
  the route registrars) and is covered by `api/route_authz_invariant_test.go`
  and the e2e authz matrix, so spec `security:` blocks would only *document*
  behaviour that already exists — no runtime or wire change. Nothing in
  `release.yml` reads the spec, and there is no release checklist that requires
  them. Deferring costs one later codegen pass, because declaring scopes needs
  `bearerAuth` switched from `type: http, scheme: bearer` to `oauth2` (an HTTP
  bearer scheme cannot carry scopes in OpenAPI).

## 4. Anti-goals

Things that would make this a failure even if the tests go green:

- **Renaming another service's API version.** Several `/api/v1` strings in this
  repo belong to *other* services. Touching them silently breaks trace reads.
- **Hand-editing generated files** instead of regenerating them. The repo rule
  (root `AGENTS.md`) is that generated code is never hand-edited.
- **A blind global `sed`.** The exclusions in §6 are not guesses; each one is a
  string that is correct as it stands.

---

## 5. Approaches considered

| | Approach | Verdict |
|---|---|---|
| **A** | **Wire only.** Change the strings that cross the wire; leave internal names alone. `pkg/apiv1` keeps its name, the spec stays `api_v1_openapi.yaml`. | Rejected. Smallest diff, but leaves a package called `apiv1` holding v2 types and a spec named `api_v1` declaring `/api/v2`. The point of a version bump is that the version is legible; this plants a trap that costs more over time than the extra files cost now. |
| **B** | **Wire plus internal names.** Everything in A, plus renaming the spec file, the generated Go package, the codegen command and the CLI client path. | **Chosen.** The extra surface (145 importing Go files) is a mechanical rename the Go compiler verifies exhaustively. `v2-PROPOSAL.md` already calls for the client path `api-client/v2`. |
| **C** | **Dual-run `/api/v1` and `/api/v2` side by side.** | Rejected. Contradicts the standing decision in `v2-PROPOSAL.md`; doubles the route surface and the test matrix for a migration nobody asked to stage. |

---

## 6. What changes

### 6.1 The wire surface

| What | Where |
|---|---|
| Spec base path | `servers: - url: /api/v1` → `/api/v2` in the API spec |
| Route mount | `agent-manager-service/api/app.go:210` (`mux.Handle("/api/v1/", http.StripPrefix("/api/v1", ...))`) |
| Unauthenticated config route | `agent-manager-service/api/config_handler.go:46` |
| `apiVersion` group constants | 10 Go constants, incl. `utils/constants.go:55`, `modules/aigateway/gwconv/document.go:34`, `modules/aihub/documents.go:33`, `controllers/agent_document.go:41`, `controllers/subscription_plan_document.go:52`, `modules/aigateway/gwmodels/budget.go:123`, and 4 in `test/e2e/framework/types.go` |
| Annotation key constants | `modkit/docmeta.go:31,37`, `modules/aigateway/gwsvc/budget_service.go:53`, `test/e2e/framework/types.go:168,172` |
| Console base path (single source of truth) | `console/workspaces/libs/api-client/src/shared/utils/utils.ts:31` — `export const SERVICE_BASE = '/api/v1'` |
| amctl base path | `cli/pkg/cmd/api/api.go:45` — `const apiBasePath = "api/v1"` (see §7.4) |
| CLI group + annotation constants | `cli/pkg/apply/doc.go:24,29,31`, `cli/pkg/apply/scaffold/scaffold.go`, `cli/pkg/cmdutil/project_annotation.go:23,36`, `cli/pkg/cmd/agent/a2acard/a2acard.go:33` |
| Test module's own spec | `agent-manager-service/tests/modules/testmod/api/openapi.yaml` (`servers: - url: /api/v1`) |
| Smoke + CI scripts | `deployments/compose/scripts/smoke.sh`, `smoke-gateway-standalone.sh`, `smoke-observability.sh`, `.github/scripts/helm-smoke.sh`, `.github/workflows/file-auth-smoke.yaml:82`, root `Makefile:112`, `scripts/coverage/route_coverage.py:28` |

**Rough scale:** `/api/v1` ≈ 850 occurrences; `ai-control-plane.choreolabs.com` ≈ 440, mostly the
`apiVersion` group, then the `project-id`, `agent` and `org-id` annotation keys. These counts drift
with the working tree — **do not use them as a completion check.** Use §8 instead.

### 6.2 Internal names (the part that makes B ≠ A)

| From | To |
|---|---|
| `agent-manager-service/docs/api_v1_openapi.yaml` | `api_v2_openapi.yaml` |
| `agent-manager-service/pkg/apiv1/` (package `apiv1`) | `pkg/apiv2/` (package `apiv2`) |
| `agent-manager-service/cmd/gen-apiv1-ops/` | `cmd/gen-apiv2-ops/` |
| ~~console `api-client/v2` subpath~~ | **Dropped — builder's call.** `v2-PROPOSAL.md` §1's "client path `api-client/v2`" means the console npm package (`CONSOLE-MIGRATION-CHECKLIST.md:46`), not the CLI. It exists so v1 and v2 console code can coexist while pages migrate one at a time — a staged migration §3 rules out. Here, `SERVICE_BASE` just changes value. |

Pulled in by those renames: 145 importing Go files, root `Makefile` (`amctl-gen-client`, `api-check`),
`agent-manager-service/Makefile` (`spec`), `agent-manager-service/scripts/gen_client.sh` (its
`INPUT`/`OUT`/`PKG` defaults and the two internal `api_v1_openapi.yaml` temp-file references),
`.coderabbit.yaml` (the `!agent-manager-service/pkg/apiv1/**` filter), and the two CI workflows
`.github/workflows/api-spec-breaking-changes.yaml` and `cli-codegen-check.yaml`.

> **Re-verified 2026-12-18 against the updated branch.** Every anchor above still
> holds at the same line. New document kinds have since landed (`McpProxyIssuer`,
> `Model`, `ModelEndpoint`, `OAuth2Key`); they carry the group version and are
> handled by regeneration, not by hand. **The branch is active — the plan must
> re-run the inventory at execution time rather than trust this file list.**

### 6.3 Regenerated, never hand-edited

- `agent-manager-service/pkg/apiv2/` — 461 files, via `make spec`
  (`scripts/gen_client.sh` + `cmd/gen-apiv2-ops`).
- `cli/pkg/clients/amsvc/gen/types.gen.go` — via `make amctl-gen-client`.

Edit the spec and the hand-written source; then regenerate and commit the
output. The `apiVersion` enum constants in the generated Go
(`…ApiVersionAiControlPlaneChoreolabsComv1`) are derived from the spec's enum
values and will be renamed by regeneration, not by hand.

---

## 7. Constraints

### 7.1 `make api-check` will fail, and that is correct

Root `Makefile` `api-check` runs `oasdiff breaking` between the merge base and
the working spec, `--fail-on ERR`. `.github/workflows/api-spec-breaking-changes.yaml`
runs the same check in CI. Changing `servers.url` and every `apiVersion` enum
value *is* breaking by definition — that is the whole point of the change.

**The bypass is sanctioned and already built in:** the workflow reads
`DELIBERATE: ${{ contains(github.event.pull_request.labels.*.name, 'api-breaking-change') }}`
(`.github/workflows/api-spec-breaking-changes.yaml:32`), and the trigger
includes `labeled`/`unlabeled` so adding the label re-runs the check without a
new push. **Apply the `api-breaking-change` label to this PR.**

Two things the label does *not* do: it does **not** override spec invalidity
(`oasdiff validate` failure is fatal regardless — the workflow says so
explicitly at line 63), and it does not help the local `make api-check`, which
has no label to read.

Both the Makefile target and the workflow also read the spec by its old
filename (`git show "$base:…/api_v1_openapi.yaml"`, and `SPEC:` at workflow
line 30). Those paths stop resolving once the spec is renamed, so both need
updating as part of this change.

### 7.2 Strings that must NOT change

Each of these is a different service's API version, or a deliberate fixture:

1. **observability-query / "the observer".** It `runs outside Agent Manager`
   (its own spec: `agent-manager-service/modules/observability/query/api/openapi.yaml`)
   and versions its API independently. `/traces` does not appear in amp-api's
   spec at all. Leave alone: `cli/pkg/clients/observersvc/` (its
   `apiPrefix: "/api/v1"` default at `client.go:77` and the `/api/v1/traces…`
   paths in `client_test.go`), that spec file, and every console reference to
   trace-reading URLs on the query service's own origin.
2. **OTLP paths.** `/v1/traces`, `/v1/metrics`, `/v1/logs` are OpenTelemetry's
   version, not ours — in `modules/observability/routes.go:39,67,68`, its
   tests, `docs/platform/observability.md`, `docs/platform/configuration.md`
   and the sample stubs.
3. **`cli/pkg/cloud/cloud_test.go:35`** uses `https://production-wso2cloud.gateway.cloud.wso2.com/api/v1`
   as a deliberate *wrong path* negative fixture for an external WSO2 cloud
   gateway. Not our surface.
4. **More observability-query callers**, beyond the trace URLs:
   `console/workspaces/libs/api-client/src/ai-observability/apis/runtime-logs.ts:60`
   (`httpGETObserver("/api/v1/logs")`) and `metrics.ts:54` (`"/api/v1/metrics"`);
   `libs/amp-evaluation/src/amp_evaluation/trace/fetcher.py:450,605` (base URL
   defaults to the query service on `:8001`). The `httpGETObserver` helper is
   the tell: it targets the observer, not amp-api.
5. **The data plane's own group**, one line away from constants that *do*
   change: `modules/aigateway/gwmodels/budget.go:126`
   `GatewayBudgetAPIVersion = "gateway.choreolabs.com/v1"` and
   `gwsvc/budget_service.go:56` `GatewayAnnotationOrgID = "gateway.choreolabs.com/org-id"`,
   plus their assertions in `budget_usage_cost_unit_test.go`. `gateway.choreolabs.com`
   is the gateway's group and is **not** being renamed — only
   `ai-control-plane.choreolabs.com` is.

Routes *we* own that merely have "observability" in the path — e.g.
`GET /api/v1/observability/setup`, `/api/v1/observability/plane`,
`/api/v1/observability/agents/{agent}/span-key` — **do** change. They are
amp-api's own module routes. The discriminator is the host/service, not the
word in the path.

### 7.4 The surface outside this repo — RESOLVED

A builder check found five ways this reaches past the repo. All now decided:

| Finding | Decision |
|---|---|
| `cli/pkg/cmd/api/api.go:45` hard-codes `apiBasePath = "api/v1"`, and one amctl binary served both on-prem and hosted Choreo Cloud | **Not a constraint.** This is a new version; amctl and the other clients are no longer tied to Cloud v1. The constant just changes value — no per-context or server-advertised base path needed. |
| `app/app.go:72` `ExtraAPIRoutes` is used by no code here; `v2-PROPOSAL.md` §2.3 attributes it to a cloud build that imports this Go module, and so probably `pkg/apiv1` | **Rename anyway** *(author's call, from "we build a new version")*. An out-of-tree consumer picks up `pkg/apiv2` at its next bump, which is the expected path when everything moves together. No alias package, no coordinated PR. |
| `/api/internal/v1`, mounted separately at `api/app.go:278`, invisible to a `/api/v1` grep, called by the gateway-controller image from another repo | **Stays `/api/internal/v1`.** It is the gateway-facing internal surface, not the product REST API. Explicitly out of scope — do not touch it, and do not let a sweep catch it. |
| `.github/workflows/publish-core-ui-npm.yml` publishes `@agent-management-platform/*`; neither package sets `"private": true` | **Treat as in-tree** *(author's call)*. Change `SERVICE_BASE` and move on. Recorded as a **release-time check**, not a blocker: if an external consumer turns up, it needs a coordinated major publish, and the workflow defaults to `source_ref: main` while this work is on `amp-2.x`. |
| No version negotiation exists, so older amctl and customer `amctl apply` files would 404 | **No affordance.** No `/api/v1/` catch-all, no deprecation route, no migration shim. Everything ships on the new version at once. |

### 7.3 Other constraints

- `oapi-codegen` is pinned to v2.4.1 and must stay in lockstep with
  `github.com/oapi-codegen/runtime` in `go.mod`. Don't bump it here.
- `openapi-generator` is pinned to 7.0.0 in `gen_client.sh`. Same.
- `agent-manager-service/localdata/coverage.html` matches the strings but is
  git-ignored. Ignore it.
- The historical proposal documents in `agent-manager-service/docs/proposals/`
  are a record of decisions already taken. See §9.

---

## 8. Verification

The change is done when, from a clean tree:

- `make spec` and `make amctl-gen-client` reproduce the committed generated
  files with no diff.
- The Go service, CLI and e2e suites build and pass.
- The console builds, type-checks and its tests pass.
- `grep -r "ai-control-plane\.choreolabs\.com"` returns only intentional
  historical references (§9).
- `grep -r "/api/v1"` returns only the §7.2 exclusions and §9 history.
- `deployments/compose/scripts/smoke.sh` passes against a running stack — it
  hard-codes `$API/api/v1/...` in ~20 places and is the closest thing to an
  end-to-end check that the mount actually moved.

---

## 9. Left to the builder

- **`v2-PROPOSAL.md` §1's document-schema row must be rewritten** to
  `acp.choreolabs.com/v1alpha1`, with the §1.2 reasoning. This is no longer
  optional — the row as written contradicts this design.
- **Whether to rewrite the other proposal documents** in
  `agent-manager-service/docs/proposals/` (`v2-PROPOSAL.md`, `V2-SUMMARY.md`,
  the four `option-*` files, `aigateway-v2-target.yaml`,
  `CONSOLE-MIGRATION-CHECKLIST.md`). *Builder's call, with a recommendation:*
  update `v2-PROPOSAL.md` §1's document-schema row to say the live decision record people will read; leave the `option-*`
  files and the dated "Changed 2026-11-23" notes as the historical record they
  are. Note `v2-PROPOSAL.md` also mirrors to a shared doc that will drift.
- **Commit shape** — one sweep or separate commits for the path bump, the
  domain rename and the internal renames. Separate commits are easier to
  review and to revert independently.
- **`agent-manager-service/controllers/agent_controller_unit_test.go:345`**
  builds its negative case with `strings.Replace(valid, "choreolabs.com/v1", "choreolabs.com/v2", 1)`.
  It keeps working after the rename, but re-read it rather than sed it.
- Ordinary judgment on doc prose, comment wording and test-fixture naming.
