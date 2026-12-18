# API v2 and `acp.choreolabs.com` Rename — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Move the product REST API from `/api/v1` to `/api/v2` and the document group from `ai-control-plane.choreolabs.com/v1` to `acp.choreolabs.com/v1alpha1`, across the whole monorepo, with both codegen pipelines regenerated.

**Architecture:** The OpenAPI spec is the root — it is renamed and edited first, then everything downstream regenerates from it. Hand-written Go constants, route mounts and client base paths follow. Three sibling surfaces that merely *look* like the product API are deliberately untouched.

**Tech Stack:** Go 1.26 (net/http, oapi-codegen v2.4.1, openapi-generator 7.0.0), React 19 + TS + pnpm, Python (e2e/instrumentation), Make, GitHub Actions.

**Spec:** [`docs/superpowers/specs/2026-12-18-api-v2-and-acp-domain-design.md`](../specs/2026-12-18-api-v2-and-acp-domain-design.md)

## Global Constraints

- **New strings:** URL prefix `/api/v2`; document group `acp.choreolabs.com/v1alpha1`; annotation keys `acp.choreolabs.com/project-id`, `acp.choreolabs.com/agent`, `acp.choreolabs.com/org-id`.
- **Generated code is never hand-edited** — regenerate and commit (root `AGENTS.md`).
- **Do not bump `oapi-codegen` (pinned v2.4.1, lockstep with `github.com/oapi-codegen/runtime` in `go.mod`) or `openapi-generator` (pinned 7.0.0 in `gen_client.sh`).**
- **No dual-run, no shim, no `/api/v1` catch-all.** Everything ships on the new version at once.
- **Scopes in the spec are out of scope** for this change (design §3).
- **`/api/internal/v1` does not change** — separate gateway-facing surface, mounted at `api/app.go:278`.
- **The PR carries the `api-breaking-change` label.** The breaking-change workflow reads it (`api-spec-breaking-changes.yaml:32`). It does *not* override spec invalidity.
- **Never use occurrence counts as a completion check** — the branch is active. Use the greps in Task 6.

### Do-not-touch list (verbatim from design §7.2)

| Surface | Why |
|---|---|
| `cli/pkg/clients/observersvc/` — `apiPrefix: "/api/v1"` (`client.go:77`) and `/api/v1/traces…` in `client_test.go` | observability-query / "the observer" versions its API independently |
| `agent-manager-service/modules/observability/query/api/openapi.yaml` | that service's own spec; "runs outside Agent Manager" |
| `console/.../ai-observability/apis/runtime-logs.ts:60`, `metrics.ts:54` (`httpGETObserver`) | observer surface, not amp-api |
| `libs/amp-evaluation/src/amp_evaluation/trace/fetcher.py:450,605` | query service base URL (`:8001`) |
| `/v1/traces`, `/v1/metrics`, `/v1/logs` everywhere | OpenTelemetry's version |
| `cli/pkg/cloud/cloud_test.go:35` | deliberate *wrong path* fixture for an external WSO2 cloud gateway |
| `gwmodels/budget.go:126` `gateway.choreolabs.com/v1`, `gwsvc/budget_service.go:56` `gateway.choreolabs.com/org-id`, and their assertions in `budget_usage_cost_unit_test.go` | the **data plane's own group** — sits one line from constants that *do* change |
| `agent-manager-service/api/app.go:278` `/api/internal/v1` | gateway-facing internal surface |

## Review Focus

Failure modes the tests do not exercise, most likely first. Each has a guard assigned to a task.

1. **A sweep catches `/api/internal/v1`** — `/api/v1` is a substring of nothing here, but `api/internal/v1` → a careless `s|/api/v1|/api/v2|` leaves it alone while `s|v1|v2|` destroys it. Gateway controllers (another repo's image) would silently fail to register. *Guard: Task 6 grep asserts the literal `/api/internal/v1/` still appears exactly twice in `api/app.go`.*
2. **A sweep catches `gateway.choreolabs.com`** — renames the data plane's group; gateway documents are then rejected by the gateway. *Guard: Task 3 step asserts `gateway.choreolabs.com` count is unchanged.*
3. **A sweep catches observability-query's `/api/v1`** — trace, log and metric reads 404 in console and amctl, with no compile error. *Guard: Task 6 grep asserts `observersvc` and `httpGETObserver` call sites are unchanged.*
4. **Regeneration renames generated enum constants** — `amsvc.AgentDocumentApiVersionAiControlPlaneChoreolabsComv1` becomes `…AcpChoreolabsComv1alpha1`, breaking 8+ CLI call sites. Compile error, but only once the CLI is built. *Guard: Task 4 builds the CLI.*
5. **`make spec` is not idempotent** — a hand-edit inside `pkg/apiv2` survives and drifts. *Guard: Task 2 runs `make spec` twice and asserts a clean `git diff`.*

---

### Task 1: The spec and every reference to its path

**Files:**
- Rename: `agent-manager-service/docs/api_v1_openapi.yaml` → `agent-manager-service/docs/api_v2_openapi.yaml`
- Modify: `Makefile:258,259,271,272,278`; `agent-manager-service/Makefile:143`; `agent-manager-service/scripts/gen_client.sh:7,24,39,54,63`; `.github/workflows/api-spec-breaking-changes.yaml:10,30`; `.github/workflows/cli-codegen-check.yaml`

**Interfaces:**
- Produces: the spec at its new path, declaring `servers: - url: /api/v2` and 23 `apiVersion` enum values of `acp.choreolabs.com/v1alpha1`. Every later task regenerates from this file.

- [ ] **Step 1: Rename the spec file**

```bash
git mv agent-manager-service/docs/api_v1_openapi.yaml agent-manager-service/docs/api_v2_openapi.yaml
```

- [ ] **Step 2: Edit the spec's three string classes**

In `agent-manager-service/docs/api_v2_openapi.yaml`:
- line 6: `  - url: /api/v1` → `  - url: /api/v2`
- line 2021: `description: Served from root path (not /api/v1)` → `(not /api/v2)`
- all 23 occurrences of `ai-control-plane.choreolabs.com/v1` → `acp.choreolabs.com/v1alpha1` (enum values, and any prose naming the annotation keys → `acp.choreolabs.com/project-id`, `/agent`, `/org-id`)

- [ ] **Step 3: Repoint every reference to the spec's path**

Replace `api_v1_openapi.yaml` with `api_v2_openapi.yaml` in the files listed above. In `gen_client.sh` this includes the `INPUT` default (line 7) **and** the three internal temp-file paths (lines 24, 39/54, 63) — they are a copy of the spec inside `$OUT`, not the spec itself, but the name must match or the generator cannot find its input.

- [ ] **Step 4: Verify the spec is valid and clean**

Run:
```bash
oasdiff validate agent-manager-service/docs/api_v2_openapi.yaml --fail-on ERR
grep -c "ai-control-plane\.choreolabs\.com\|/api/v1" agent-manager-service/docs/api_v2_openapi.yaml
grep -rn "api_v1_openapi" --include=Makefile --include="*.sh" --include="*.yaml" . | grep -v node_modules
```
Expected: validate exits 0; grep count `0`; the third grep returns nothing.

- [ ] **Step 5: Commit**

```bash
git add -A agent-manager-service/docs Makefile agent-manager-service/Makefile agent-manager-service/scripts/gen_client.sh .github/workflows
git commit -m "refactor(api): move the spec to /api/v2 and acp.choreolabs.com/v1alpha1"
```

---

### Task 2: Rename the generated Go package and regenerate

**Files:**
- Rename: `agent-manager-service/pkg/apiv1/` → `pkg/apiv2/`; `agent-manager-service/cmd/gen-apiv1-ops/` → `cmd/gen-apiv2-ops/`
- Modify: `agent-manager-service/scripts/gen_client.sh:8,9` (`OUT`, `PKG` defaults); `agent-manager-service/Makefile:141,143`; `agent-manager-service/cmd/gen-apiv2-ops/main.go:17,22,39,50,156,158`; `.coderabbit.yaml:14`; 145 importing Go files

**Interfaces:**
- Consumes: the spec from Task 1.
- Produces: Go package `apiv2` at `github.com/wso2/agent-manager/agent-manager-service/pkg/apiv2`, with enum constants named `…ApiVersionAcpChoreolabsComv1alpha1`. Task 4 depends on the CLI's equivalent names.

- [ ] **Step 1: Rename the generator and the package directory**

```bash
cd agent-manager-service
git mv cmd/gen-apiv1-ops cmd/gen-apiv2-ops
git mv pkg/apiv1 pkg/apiv2
```

- [ ] **Step 2: Update the generator, the codegen script and the lint filter**

- `cmd/gen-apiv2-ops/main.go`: the command name in its doc comment and usage string (`gen-apiv1-ops` → `gen-apiv2-ops`), the generated header comment (line 156), and the emitted `package apiv1` → `package apiv2` (line 158).
- `scripts/gen_client.sh`: `OUT` default `pkg/apiv1` → `pkg/apiv2`, `PKG` default `apiv1` → `apiv2`.
- `Makefile:141,143`: the `spec` target's help text and the `gen-apiv2-ops` invocation with its `pkg/apiv2/operations_gen.go` output path.
- `.coderabbit.yaml:14`: `!agent-manager-service/pkg/apiv1/**` → `pkg/apiv2`.

- [ ] **Step 3: Sweep the imports and qualifiers**

Across `agent-manager-service` only: import path `…/pkg/apiv1` → `…/pkg/apiv2`, and the qualifier `apiv1.` → `apiv2.`. 145 files import it.

- [ ] **Step 4: Regenerate and confirm the generator is idempotent**

Run:
```bash
cd agent-manager-service && make spec && git diff --stat
make spec && git diff --exit-code
```
Expected: the first `make spec` rewrites `pkg/apiv2/`; the second leaves `git diff --exit-code` passing (exit 0). A non-empty diff on the second run means a hand-edit survived — fix it rather than committing.

- [ ] **Step 5: Build the service**

Run: `cd agent-manager-service && go build ./...`
Expected: no errors. (Tests still fail here — hand-written constants change in Task 3.)

- [ ] **Step 6: Commit**

```bash
git add -A agent-manager-service .coderabbit.yaml
git commit -m "refactor(api): rename pkg/apiv1 to pkg/apiv2 and regenerate"
```

---

### Task 3: Service constants, route mounts and test fixtures

**Files:**
- **Scope: everything under `agent-manager-service/`** that carries `/api/v1` or `ai-control-plane.choreolabs.com`, minus the do-not-touch entries. Named anchors below; the rest is a sweep of that tree.
- Anchors: `api/app.go:210`; `api/config_handler.go:46`; `utils/constants.go:55`; `modules/aigateway/gwconv/document.go:34`; `modules/aihub/documents.go:33`; `controllers/agent_document.go:41`; `controllers/subscription_plan_document.go:52`; `modules/aigateway/gwmodels/budget.go:123`; `modkit/docmeta.go:31,37`; `modules/aigateway/gwsvc/budget_service.go:53`
- Also in this tree, easy to miss: `tests/` (36 hits), `modules/` (33), `middleware/` (5), `mcp/`, `internal/`, `audit/`, `app/`, `wiring/`, `modkit/`, `events/`, `clients/`, `cmd/`, `AGENTS.md`, `.env.example`, `docs/*.md`
- **Excluded in this tree:** `api/app.go:278` (`/api/internal/v1`), `gwmodels/budget.go:126` and `gwsvc/budget_service.go:56` (`gateway.choreolabs.com`) with their `budget_usage_cost_unit_test.go` assertions, `modules/observability/routes.go:39,67,68` + `routes_test.go` (OTLP), `modules/observability/query/api/openapi.yaml` (the query service's own spec), `pkg/apiv2/` (generated — Task 2 owns it), `localdata/` (git-ignored)

**Interfaces:**
- Produces: `utils.DocumentGroupVersion`, `gwconv.GroupVersion`, `aihub.GroupVersion`, `gwmodels.BudgetAPIVersion` = `"acp.choreolabs.com/v1alpha1"`; `modkit.AnnotationProjectID`, `modkit.AnnotationAgent`, `gwsvc.AnnotationOrgID` under `acp.choreolabs.com`.

- [ ] **Step 1: Move the two route mounts**

`api/app.go:210` — `mux.Handle("/api/v1/", http.StripPrefix("/api/v1", …))` → `/api/v2`, both occurrences on the line.
`api/config_handler.go:46` — `mux.Handle("/api/v1/config", …)` → `/api/v2/config`.

**Leave `api/app.go:278` (`/api/internal/v1/`) exactly as it is.**

- [ ] **Step 2: Update the group-version and annotation constants**

The nine constants listed in Files. **Do not touch** `gwmodels/budget.go:126` or `gwsvc/budget_service.go:56` — those are `gateway.choreolabs.com`, the data plane's own group.

- [ ] **Step 3: Update the service's own test fixtures**

Every remaining literal `ai-control-plane.choreolabs.com/…` and `/api/v1` under `agent-manager-service/` that belongs to amp-api, including `tests/`, `modules/**/*_test.go`, `gwctl/mcp_proxy_issuer_integration_test.go:42`, and `tests/modules/testmod/api/openapi.yaml` (its own `servers: - url: /api/v1`).

Re-read `controllers/agent_controller_unit_test.go:345` rather than sweeping it — it builds its negative case with `strings.Replace(valid, "choreolabs.com/v1", "choreolabs.com/v2", 1)` and needs the replacement pair to still produce a *wrong* version.

Leave `modules/observability/routes.go:39,67,68` and `routes_test.go` — OTLP `/v1/traces`.

- [ ] **Step 4: Assert the data plane's group is untouched**

Run:
```bash
cd agent-manager-service && grep -rc "gateway\.choreolabs\.com" modules/aigateway/gwmodels/budget.go modules/aigateway/gwsvc/budget_service.go
```
Expected: `budget.go:1`, `budget_service.go:1` — unchanged from before this task.

- [ ] **Step 5: Run the service suites**

Run: `cd agent-manager-service && make test-unit && make test-integration`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add -A agent-manager-service
git commit -m "refactor(api): serve /api/v2 and emit acp.choreolabs.com/v1alpha1 documents"
```

---

### Task 4: amctl

**Files:**
- **Scope: everything under `cli/`** carrying the old strings, minus the do-not-touch entries. Includes `cli/AGENTS.md`.
- Anchors: `pkg/cmd/api/api.go:45`; `pkg/apply/doc.go:24,29,31`; `pkg/apply/scaffold/scaffold.go`; `pkg/cmdutil/project_annotation.go:23,36`; `pkg/cmd/agent/a2acard/a2acard.go:33,106`; `pkg/cmd/agent/llm/set.go:165`; `pkg/cmd/agent/mcp/set.go:165`; `pkg/cmd/agent/create/request.go:276`; `pkg/cmd/project/create.go:101`
- **Excluded:** `pkg/clients/observersvc/` entirely, `pkg/cloud/cloud_test.go:35`
- Regenerate: `cli/pkg/clients/amsvc/gen/types.gen.go`

**Interfaces:**
- Consumes: the spec from Task 1; the generated enum names from Task 2's regeneration pattern.

- [ ] **Step 1: Update the hand-written CLI constants**

`api.go:45` `const apiBasePath = "api/v1"` → `"api/v2"`. The group and annotation constants in `apply/doc.go`, `apply/scaffold/scaffold.go`, `cmdutil/project_annotation.go` and `a2acard.go:33` → `acp.choreolabs.com/v1alpha1` and the `acp.choreolabs.com/*` annotation keys.

**Leave `cli/pkg/clients/observersvc/` and `cli/pkg/cloud/cloud_test.go:35` alone.**

- [ ] **Step 2: Regenerate the amctl client**

Run: `make amctl-gen-client`
Expected: `cli/pkg/clients/amsvc/gen/types.gen.go` rewritten; its enum constants now end `…ApiVersionAcpChoreolabsComv1alpha1`.

- [ ] **Step 3: Fix the call sites the regeneration renamed**

Replace `amsvc.<Kind>DocumentApiVersionAiControlPlaneChoreolabsComv1` with the regenerated `…AcpChoreolabsComv1alpha1` name at every site, including `a2acard.go:106`, `llm/set.go:165`, `mcp/set.go:165`, `create/request.go:276`, `project/create.go:101` and the tests. Read the regenerated file for the exact spelling rather than guessing it — `SubscriptionPlanDocumentApiVersion` in particular has an irregular constant name (`AiControlPlaneChoreolabsComv1`, with no kind prefix).

- [ ] **Step 4: Build and test the CLI**

Run:
```bash
cd cli && go build ./... && go test ./...
cd .. && make amctl-gen-client && git diff --exit-code cli/pkg/clients/amsvc/gen/
```
Expected: build and tests PASS; the regeneration leaves `git diff --exit-code` clean (design §8 requires the committed client to reproduce exactly).

- [ ] **Step 5: Commit**

```bash
git add -A cli
git commit -m "refactor(amctl): call /api/v2 and emit acp.choreolabs.com/v1alpha1 documents"
```

---

### Task 5: Console

**Files:**
- **Scope: everything under `console/`** carrying the old strings (65 hits in `workspaces/`), plus `console/README.md` and `console/AGENTS.md`.
- Anchor: `workspaces/libs/api-client/src/shared/utils/utils.ts:31`
- **Excluded:** `workspaces/ui-modules/ai-observability/.../runtime-logs.ts:60` and `metrics.ts:54` (`httpGETObserver`), `obs.example.com/api/v1/traces` fixtures, every `dist/` (generated)

**Interfaces:**
- Produces: `SERVICE_BASE = '/api/v2'`, the single base-path source of truth for every console API call.

- [ ] **Step 1: Change the base path and the remaining console strings**

`utils.ts:31` `export const SERVICE_BASE = '/api/v1';` → `'/api/v2'`. Then the remaining `/api/v1` and `ai-control-plane.choreolabs.com/…` literals under `console/workspaces/` — annotation keys in fixtures, doc comments in `libs/types/src/api/*`, `libs/auth/src/thunderid/backendSession.test.ts`.

**Leave `ai-observability/apis/runtime-logs.ts:60` and `metrics.ts:54` alone** — `httpGETObserver` targets the observer. Leave `obs.example.com/api/v1/traces` fixtures for the same reason. Do not hand-edit any `dist/`.

- [ ] **Step 2: Build and test the console**

Run: `cd console && pnpm run build && pnpm run test`
Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add -A console
git commit -m "refactor(console): call /api/v2 and use acp.choreolabs.com annotations"
```

---

### Task 6: e2e, smoke scripts, CI, docs, and a drift guard

**Files:**
- **Scope: everything left** — whatever the Step 4 greps still report outside the do-not-touch list. By directory: `test/e2e/` (43 hits, ~25 files), `test/ui-e2e/` (7), `test/instrumentation-matrix/` (4), `docs/platform/` (9), `docs/user-guide.md`, `docs/developer-guide.md`, `docs/ai-cost-management.md`, `deployments/compose/` (4), `deployments/helm/` (1), `scripts/coverage/route_coverage.py:28`, `shadow-agent-runner/tests/`, root `Makefile:112`, root `AGENTS.md`, `.github/scripts/helm-smoke.sh`, `.github/workflows/file-auth-smoke.yaml:82`
- Anchors: `test/e2e/framework/types.go:156,168,172,503,626,1102` (six constants — four group versions, two annotation keys); `test/ui-e2e/support/api.ts:94`
- Also modify: `agent-manager-service/docs/proposals/v2-PROPOSAL.md` (Step 2)
- Create: `agent-manager-service/api/version_strings_invariant_test.go`

- [ ] **Step 1: Sweep the remaining surfaces**

Work from the Step 4 greps rather than a fixed file list — this branch is active and new files appear between sessions.

**Leave** `test/instrumentation-matrix` OTLP references and every do-not-touch entry. `shadow-agent-runner/tests/test_terminal.py:213` is an `example.com` fixture — change it only if it names amp-api's own surface.

- [ ] **Step 2: Rewrite the proposal's decision row**

`agent-manager-service/docs/proposals/v2-PROPOSAL.md` §1: the document-schema row currently reads `apiVersion: ai-control-plane.choreolabs.com/v1` — deliberately *not* v2. Replace the value with `acp.choreolabs.com/v1alpha1` and fold in design §1.2's reasoning (the suffix is a stability signal on the schema axis, independent of the URL version). Leave the `option-*` files and the dated "Changed 2026-11-23" notes as historical record. Note the file mirrors to a shared doc that will now drift.

- [ ] **Step 3: Write the drift guard**

Create `agent-manager-service/api/version_strings_invariant_test.go` — a test in the style of the existing `route_authz_invariant_test.go` (bidirectional: a stale exemption fails as loudly as a missing one):

```go
func TestNoLegacyVersionStrings(t *testing.T)
```
It walks the repository from the module root, skipping `node_modules`, `.git`, `dist` and `localdata`, and fails on any file containing `ai-control-plane.choreolabs.com`. It asserts that `/api/internal/v1/` still appears in `api/app.go`, and that `gateway.choreolabs.com` still appears in `gwmodels/budget.go` and `gwsvc/budget_service.go`.

- [ ] **Step 4: Run the guard and the full greps**

Run:
```bash
cd agent-manager-service && go test ./api/ -run TestNoLegacyVersionStrings -v
cd .. && grep -rn "ai-control-plane\.choreolabs\.com" . | grep -v node_modules | grep -v "/.git/" | grep -v docs/superpowers
grep -rn "/api/v1" . | grep -v node_modules | grep -v "/.git/" | grep -v docs/superpowers
```
Expected: the test PASSES; the second grep returns nothing; the third returns **only** do-not-touch entries — `observersvc`, `httpGETObserver`, `amp-evaluation/trace/fetcher.py`, `cloud_test.go:35`, `modules/observability/query/api/openapi.yaml`, and OTLP `/v1/...` paths.

- [ ] **Step 5: Run the whole suite**

Run:
```bash
cd agent-manager-service && make test-unit && make test-integration
cd ../cli && go test ./...
cd ../console && pnpm run test
```
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add -A
git commit -m "refactor: move e2e, smoke, CI and docs to /api/v2 and acp.choreolabs.com/v1alpha1"
```

- [ ] **Step 7: Open the PR with the breaking-change label**

```bash
gh pr create --label api-breaking-change \
  --title "Move the product API to /api/v2 and the document group to acp.choreolabs.com/v1alpha1"
```
The label is what makes `api-spec-breaking-changes.yaml` treat the break as deliberate. State in the body that the break is intentional and link the design doc.

- [ ] **Step 8: Verify the stack end to end**

Run: `make dev-up`, then `deployments/compose/scripts/smoke.sh amp`
Expected: PASS — it exercises ~20 hard-coded `$API/api/v2/...` paths and is the only check that the mount actually moved.
