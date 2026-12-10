---
name: add-api-resource
description: Add or change a REST API resource in agent-manager-service (the Go control plane). Use when the user asks to add/modify an endpoint, resource, route, or API operation in agent-manager-service — anything that touches the OpenAPI spec, controllers, services, repositories, or RBAC. Enforces the spec-first, codegen, and per-route-authz workflow so generated code and permissions stay consistent.
---

# Add/change an API resource (agent-manager-service)

Spec-first, layered, per-route-authz workflow for the Go control plane. The request/response types and mocks are **generated** — never hand-write them.

**Read first:** `agent-manager-service/AGENTS.md` → "Golden path", "Layering", "Permissions (RBAC)", "Code generation". This skill is the executable checklist; that guide has the *why*.

## Steps (do in order)

1. **Edit the OpenAPI spec** — `agent-manager-service/docs/api_v1_openapi.yaml`. Add/modify the path, operation, and schemas. This is the source of truth for request/response shapes.
   Path rules (a module's operations are in the same spec, relative to `/api/v1`):
   - URL segments are kebab-case: `/destination-kinds`, `/event-types`.
   - Collections are plural nouns: `/agents`, `/environments`. An item is `/agents/{agentName}`, with a camelCase path parameter named after what it identifies (`{agentName}`, `{envID}`, `{destinationId}`).
   - An operation that isn't CRUD is a `POST` on the item, followed by a kebab-case verb: `POST /events/destinations/{destinationId}/rotate-secret`, `/test`, `/identities/retry`. Don't create a new resource just for the operation.
   - Filter and page a list with query parameters (`?project=`, `?environment=`, `?limit=`, `?offset=`), not with extra path segments or property paths.
   - Nest under a parent only when the child can't exist without it: `/projects/{projName}/agents/{agentName}/...`.
   - Existing exceptions are `/agents/{agentName}/token` (a singleton) and `/organizations/current`. Don't add more without a reason.
2. **`make spec`** (needs Docker) — regenerates `pkg/apiv1/` and `pkg/apiv1/operations_gen.go` from the YAML. The whole `pkg/apiv1/` dir is deleted and rebuilt, so **never** hand-edit a struct there; your edits would be lost.
3. **Add permission(s)** in `rbac/permissions.go` — name them `resource:action` in snake_case (`:create`/`:read`/`:update`/`:delete`, or `:manage` only where peers already do); the `name-permissions-and-scopes` skill has the full naming rules and the ThunderID handle constraints. Its scope also goes in the ThunderID bootstrap (`ampinit/templates/thunder/bootstrap/60-amp-resource-server.yaml`; the client and role files are rendered from `rbac`) and in `ampScopes` in `test/e2e/framework/auth.go`; `make test-unit` fails until all of them agree.
4. **Implement controller → service → repository** (`controllers/` → `services/` → `repositories/`):
   - Controller: HTTP only — parse/validate, map result→status, translate sentinel errors→HTTP.
   - Service: business logic; depend on repo/client **interfaces**, never concrete types.
   - Repository: persistence only (interface + impl). Add an interface if you introduce a new one.
5. **Register the route with authz** in `api/<resource>_routes.go` using `HandleFuncWithValidationAndAuthz(pattern, rbac.<Perm>, ctrl.<Handler>)`. Every route declares its own permission.
6. **Grant the permission to at least one role** in `rbac/predefined_roles.go` (`PredefinedRolePermissions`). An ungranted permission is unreachable.
7. **`make codegen`** — only if you added/changed an interface (regenerates wire DI + mocks; needs `moq` on PATH). A new repo interface needs a `//go:generate moq ...` directive above its declaration — copy an existing one.
8. **Add the tests** — use the `add-tests` skill: a service unit test (`add-service-unit-test`), an API-level integration test, and an e2e or scope-matrix spec where the route changes a user flow or guards something destructive.

## A module operation

A module's operations are part of the same spec and the same `make spec` run; the module contract is in `docs/amp-lite/modules.md` (API spec, Route options, Testing), so only the steps are here.

1. In the spec, tag the operation `x-amp-module: <module name>` and give it `"501": $ref: "#/components/responses/ModuleDisabled"` (an off module's operations answer `501 module_disabled`). If the route raises a webhook event, add `x-amp-event` with its `type` and `scope`, as the existing operations do.
2. `make spec` regenerates `pkg/apiv1/` and `pkg/apiv1/operations_gen.go` (every operation with its module, every event type). Commit both; `make codegenfmt-check` fails on drift.
3. Register the route in the module with `rt.Handle(method, path, permission, handler, options...)`, not in `api/`. The permission is one of the module's own manifest permissions (the `name-permissions-and-scopes` skill).
4. Add the module's `Test<Module>SpecMatchesRoutes` to `api/module_routes_invariant_test.go` if it has none, written like `TestAIHubSpecMatchesRoutes`: it mounts the module with `mountedModule` and passes `specOperations(<name>)` and `host.Routes(<name>)` to `checkRoutesDocumented`, which fails when a route and a tagged operation differ. `TestNoCoreRouteIsTagged` fails if you tag a core route, and `TestSpecTagsOnlyKnownModules` if the tag names an unknown module.
5. Add a `Test<Module>RoutesAreAudited` there for a mutating route, or for a module whose routes name only manifest permissions, a `Test<Module>PermissionsGateRoutes` (see `manifestOnlyModules` in `api/permission_owner_invariant_test.go`).

## Breaking changes

A pull request that touches the spec is checked for breaking changes against its base branch (`.github/workflows/api-spec-breaking-changes.yaml`). Run the same check locally with `make tools-api-check` once, then `make api-check`: by default it compares with the merge base of `HEAD` and `origin/amp-2.x`, so for a pull request to another branch pass `API_BASE=<ref>` (for example `API_BASE=$(git merge-base HEAD origin/main)`). A removed operation or a newly required field fails it. A deliberate break passes when the pull request carries the label `api-breaking-change`.

## Audit logging

Step 5 audits the route automatically — a mutating route cannot ship unaudited, and `api/audit_coverage_test.go` fails the build if one does. Two cases need you:

- **The build says `cannot derive an action for audited route`**, or the route's `rbac.Permission` does not describe what it does (one permission gating several operations, or naming a different resource). Add one line to `actionOverrides` in `audit/policy.go`.
- **The operation touches credentials, privileges, membership, deployment or deletion.** The envelope record cannot say *what changed*, so add a semantic event — use the **`add-audit-event` skill**.

Never read a request or response body into a record; pass named fields via `audit.Detail`, which takes scalars and `[]string` only.

## Guardrails

- **Multi-tenancy:** the service must validate the caller's org against the **target resource it loads**, not just the path (`RequireOrgMatch` is a first-pass filter, not the enforcement layer).
- **Errors:** map `gorm.ErrRecordNotFound` → the specific `utils.ErrXxxNotFound`; wrap everything else with `%w`. Never flatten an unexpected error into not-found; never silently fall back to a default on a real error. Compare with `errors.Is`.
- **Context:** every I/O method takes `context.Context` first and propagates it.
- **Don't re-fetch** a resource already loaded earlier in the request path — pass it down.

## Done checklist

- [ ] `pkg/apiv1/` regenerated (`make spec`) and committed if the YAML changed.
- [ ] New permission exists in `rbac/permissions.go` **and** is granted in `rbac/predefined_roles.go`.
- [ ] Route registered with an authz registrar (not plain `HandleFuncWithValidation` unless deliberate).
- [ ] A module operation is tagged `x-amp-module` with the `ModuleDisabled` response, and its `Test<Module>SpecMatchesRoutes` passes.
- [ ] `make api-check` is clean, or the pull request carries the `api-breaking-change` label.
- [ ] `make codegen` run + mocks committed if an interface changed.
- [ ] Tests added per the `add-tests` skill; `make test-unit` passes (includes `TestEveryMutatingRouteIsAudited` and the `TestSecurityInvariant*` checks).
- [ ] Semantic audit event added if the operation is security-critical (`add-audit-event` skill).
- [ ] `go build -tags=integration ./...` compiles.
- [ ] CI lint clean: `golangci-lint run --config .github/linters/.golangci.yaml ./...`
