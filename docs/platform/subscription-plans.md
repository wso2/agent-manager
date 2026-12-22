# Subscription plans for MCP proxies

How an MCP proxy limits its agents with subscription plans, and what has to be in place for a plan to be enforced. Plans are core resources, like projects and MCP servers: the core keeps them and serves their API whichever modules are on. The `ai-hub` module copies in a developer portal's plans and keeps the subscriptions made there; the `ai-gateway` module offers plans on MCP proxies and sends plans and subscriptions to the gateways; the gateway enforces them.

## The pieces

| Piece | Where | What it is |
|---|---|---|
| Plan | The core, **Manage › Subscription Plans** or `/api/v2/subscription-plans` (permissions `subscription_plan:read`, `:create`, `:update` and `:delete`, which deletes an unused plan and deprecates one) | A set of conditions: `tool-call-count`, `request-count` and `token-count`, each with limit windows and `onExceed` (`reject` answers 429, `allow` only logs), and `custom` conditions, each with its own id and key-value settings for a custom policy |
| Offer | `ai-gateway`, the MCP proxy's **Subscription Plans** tab, or `subscriptionPlans` on the MCP proxy API; the tab is there while `ai-hub` is on, which brings the subscriptions | The plans an MCP proxy offers, for every endpoint |
| Subscription | `ai-hub`, copied in from the developer portal | A subscriber's subscription to an MCP proxy on one of its plans, with a subscription key |
| Policies | The MCP proxy's endpoint policies | `subscription-validation` v2 checks the key; `subscription-tool-ratelimit` v1 holds the subscriber to the plan's tool-call limits |

## A plan as a document

The plans API (`/api/v2/subscription-plans`) serves and takes each plan as a document, the shape Kubernetes resources have, so a plan can be kept in a file and applied as well as edited in the console:

```yaml
apiVersion: acp.choreolabs.com/v1   # the document schema's version, separate from the URL's
kind: SubscriptionPlan                           # must match the route
metadata:
  name: gold                 # the plan's handle; it can't change
  uid: 0b9e...               # set by the server, like the timestamps and createdBy
  origin: ai-control-plane   # where the plan was made: here, or the developer portal that copied it in
spec:
  displayName: Gold
  description: For production agents
  status: ACTIVE             # ACTIVE or INACTIVE
  expiryTime: 2027-01-01T00:00:00Z
  conditions:
    - type: tool-call-count
      params:
        onExceed: reject
        limits: [{count: 30, timeAmount: 1, timeUnit: MINUTE}]
status:                      # observed by the server, ignored on input
  deprecated: false          # with deprecationTimestamp once deprecated
  usage: {inUse: true, mcpProxies: 1, subscriptions: 3}   # GET of one plan only
```

- Bodies are JSON, or YAML with `Content-Type: application/yaml`. A response is YAML when the request's `Accept` names `application/yaml` first.
- `PUT /subscription-plans/{name}` takes the same document; `metadata.name` must be the plan's handle. Spec fields left out are kept, so a document read with GET can be sent back as it is, and `spec.expiryTime: null` clears the expiry.
- A list is `{list, count, pagination}`, each item a whole document; its `status` has no `usage`. Current plans come first, then deprecated ones, each newest first, on every page.
- The older single-limit form is still taken as `spec.limits`, and read as a request-count condition; it isn't returned.

## Default plans

A new organization starts with seven plans, made here (origin `ai-control-plane`) and active, which can be changed or deprecated like any other:

| Plan (handle) | Condition |
|---|---|
| Tool Calls Bronze (`tool-calls-bronze`) | 100 tool calls per minute |
| Tool Calls Silver (`tool-calls-silver`) | 200 tool calls per minute |
| Tool Calls Gold (`tool-calls-gold`) | 500 tool calls per minute |
| Tokens Bronze (`tokens-bronze`) | 10,000 tokens (total) per minute |
| Tokens Silver (`tokens-silver`) | 20,000 tokens per minute |
| Tokens Gold (`tokens-gold`) | 50,000 tokens per minute |
| Unlimited (`tool-calls-and-tokens-unlimited`) | none |

Each limit rejects over it (`onExceed: reject`). Their handles are ones a developer portal doesn't send (a portal's own plans are named, for example, `Unlimited` or `requests-gold`), so a portal's plan is still copied in rather than refused as a handle made here. They are created with the organization (with its default environment, on its first request), so an organization that exists already never gets them. `DEFAULT_SUBSCRIPTION_PLANS_ENABLED=false` turns them off.

## Changing and deprecating a plan

- **In use.** A plan with subscriptions, or one a developer portal listing offers (a draft or a published one), is in use (the core counts them through the AI Hub's `subscription.plan-subscriptions/v1` and `subscription.plan-publications/v1` capabilities; while `ai-hub` is off, its plan hook still refuses these changes for such a plan, though the usage shows none): it keeps its name, conditions and expiry (`409 SUBSCRIPTION_PLAN_IN_USE`); its description and status (`ACTIVE`/`INACTIVE`) can still change, and are only saved here. Offering a plan on an MCP proxy alone doesn't put it in use. To change what subscribers get, make a new plan.
- **Deprecate, and delete only an unused plan.** `POST /subscription-plans/deprecate` with `{"id": "<plan id>"}` (the console's **Deprecate**; the id is the plan's handle, as in GET and DELETE) deprecates a plan, in use or not, and answers with the deprecated plan. `DELETE /subscription-plans/{name}` deletes a plan only while nothing uses it (it has no subscriptions, and no developer portal listing, draft or published, and no MCP proxy offers it), and answers `204` with no body; otherwise it answers `409 SUBSCRIPTION_PLAN_IN_USE`, as it does while that can't be checked (the `ai-hub` or `ai-gateway` module is off). They are counted under the plan's lock, which a new subscription, listing draft or MCP proxy offer also takes, so none can land on a plan being deleted. The console offers no delete. A developer portal's `subscription_plan.deprecated` deprecates the plan here, and its `subscription_plan.deleted` deletes it (one with subscriptions, a listing (draft or published) or an MCP proxy offer here, or while those can't be checked, is deprecated instead). Only a plan that came from that portal follows its deprecations and deletions; a plan made here, or at another portal, with the same handle is left as it is. A deprecated plan stays, read only, for the subscriptions on it:
  - it can't be changed, its status included (`409 SUBSCRIPTION_PLAN_DEPRECATED`), and its handle can't be used again;
  - it can't be offered on an MCP proxy anew. An MCP proxy that already offers it keeps it whatever else its plans change, until it is removed (unticked); once removed it can't be added back. The console's **Deprecate** dialog says how many MCP proxies offer the plan;
  - it takes no new subscriptions, and no subscription can move onto it; the developer portal's delivery is refused with `409 SUBSCRIPTION_PLAN_DEPRECATED`, which it doesn't retry. Subscriptions already on it keep working and can still change;
  - gateways still get it, with its subscriptions, and pull it when they connect.
- **Origin.** A plan made here has the origin `ai-control-plane`; one the developer portal copies in has the portal's name, `developer-portal` unless the module's `webhook_source_name` setting (`MODULE_AI_HUB_WEBHOOK_SOURCE_NAME`) names it. The portal can't create a plan with the handle of a plan made elsewhere (`409 SUBSCRIPTION_PLAN_ORIGIN_CONFLICT`).
- **From the developer portal.** The portal creates, changes and deletes its plans by webhook (`subscription_plan.*`), which the `ai-hub` module receives and copies into the core (`rt.Core().ApplySubscriptionPlanSourceChange`, `DeprecateSubscriptionPlanFromSource` and `DeleteSubscriptionPlanFromSource`), with the same rules as a plan made here. A deprecation there deprecates the plan here, and a later change of it is ignored; a deletion there deletes it here (or deprecates it while it has subscriptions, or a listing or an MCP proxy here offers it, or while those can't be checked).

## End to end

```
 developer portal                      AI Control Plane                                   AI gateway
 ───────────────                       ────────────────                                   ──────────
 plan (refId = ACP plan handle) ──webhook subscription_plan.*──▶ ai-hub ──▶ core plan
 MCP server (referenceId = ACP MCP proxy handle, offering the plan)
                                       MCP proxy offers the plan, policies attached ──deploy──▶ MCP route
 subscribe ─▶ subscription key
           ──webhook subscription.*──▶ ai-hub subscription ──subscriptionPlan.created─────────▶ plan
                                                             then subscription.*──────────────▶ key (hashed)
 agent ── tools/call with Subscription-Key ─────────────────────────────────────────▶ 200, then 429 over the limit
```

1. **The plan.** Make it in the ACP, or in the developer portal, which copies it in by webhook (the portal plan's `refId` is the ACP plan's handle). A plan doesn't reach the gateways when it is made or changed: it reaches them with its first subscription.
2. **The offer.** On the MCP proxy, tick the plans it offers. Only an active plan that isn't deprecated can be added. An offered plan since deactivated or deprecated stays ticked, marked with an **Inactive** or **Deprecated** status chip, and the offer can still change around it; once it is unticked it leaves the list.
3. **The policies.** Attach `subscription-validation` v2 and `subscription-tool-ratelimit` v1 to every endpoint (the tab offers to when a plan is ticked), and save to deploy them.
4. **The portal's MCP server.** Publish the MCP proxy to the AI Hub (save its draft listing with `PUT /api/v2/ai-hubs/{portalHandle}/mcp-proxies/{proxyId}/draft`, then `POST .../change-status?action=PUBLISH`), or set it up in the portal: its `referenceId` is the ACP MCP proxy's handle, and it offers the same plans (by the portal plan's id). The portal lets only one MCP server use a `referenceId`. Publishing creates each plan the listing offers on the portal when the portal lacks it, and updates its name and request limits when they differ.
5. **Subscribe** in the portal. The portal sends `subscription.created` to the ACP with the key sealed; the ACP stores it (the key in the core's secret store) and sends its plan, then the subscription, to the gateways. A subscribed plan is in use. A subscription to a deprecated plan is refused.
6. **Call** the MCP proxy with the key in the `Subscription-Key` header.

The developer portal's webhook subscriber for the ACP must take `subscription_plan.*` and `subscription.*` events, at `https://<internal server>/m/ai-hub/webhooks/events`, signed with one of the organization's **webhook secrets**. Each delivery names its secret by `secret_hash`, and the secret decides the organization; a delivery not signed with a secret held here is refused (`401`). There is no secret shared by every organization: until an organization makes a webhook secret, no delivery reaches it.

- **Make one** for each portal that sends to the organization, or each portal organization: `POST /api/v2/webhook-secrets` with `id`, `name` and, optionally, `type` (at most 20 characters, stored as given; `PORTAL` when left out, and only `PORTAL` secrets verify deliveries) and `referenceId` (what the secret is for, such as the portal's id; at most 50 characters, stored and returned, never used to route a delivery) (permission `ai_hub:webhook_secret:create`). The value is returned once; set it on the portal's webhook subscriber. `GET /api/v2/webhook-secrets?referenceId=<reference>` lists the secrets created with a reference; a blank `referenceId` gets 400 (permission `ai_hub:webhook_secret:read`).
- **The delivery is for** the organization that made the secret: the receiver finds the secret by `secret_hash` alone and takes the organization from it. The delivery's `org.ref_id` isn't read, so a portal organization whose control plane reference is set for another control plane (such as that control plane's organization handle) can still send here. A secret never signs for another organization.

So one organization can take deliveries from several portals (a secret each), each organization of one portal can send to its own organization here, and two organizations here can each take deliveries from portal organizations with the same reference, each with its own secret.

**Rotate** a webhook secret with `POST /api/v2/webhook-secrets/{id}/rotate`: it adds a version and returns its value once. The older versions keep verifying deliveries that name them by `secret_hash`, so the portal can switch to the new value with no refused delivery; then delete the old version (`DELETE …/{id}/versions/{version}`). A secret keeps at most `webhook_secret_max_versions` versions (3 by default, at least 2; `409 WEBHOOK_SECRET_VERSION_LIMIT` until one is deleted), and its last version can't be deleted on its own (delete the secret). The values are kept in the core's secret store; the module's tables hold only their hashes and masked forms. A delivery with no `secret_hash` is refused. Set `webhook_enabled` to `false` to refuse every delivery. A webhook setting that is set but invalid (`webhook_enabled: flase`, say) fails the module's `Start` and stops the server, rather than leaving a default in place. Every webhook setting, with its default, is in the [configuration reference](configuration.md#module-ai-hub).

## What must be in place, and what happens if it isn't

| If… | Then… |
|---|---|
| The MCP proxy offers plans but has **no subscription policies** | Nothing is enforced: every call goes through as before. Offering a plan doesn't attach the policies; the tab warns while they are missing. |
| `subscription-validation` v2 is attached | **Calls without an active subscription get 403**, existing agents included, until they subscribe. This is intended: whoever attaches the plans decides when subscriptions start to count, so there is no default plan. |
| Only `subscription-validation` **v1** is attached | It checks the key but records no plan, so the rate-limit policy after it limits nothing. Use v2. |
| `subscription-tool-ratelimit` is missing | Subscribers are checked but not limited. |
| A gateway doesn't have the policies | The policy list (MCP proxy › Policies) shows them as not installed, naming the gateways that lack them. You can add them, but deploying fails until they are installed there. The gateway images from `2026.09.24` on ship both. |
| A plan has **request** limits | They aren't enforced on MCP proxies: every MCP protocol message (`initialize`, `tools/list`, pings) is a request. Only tool-call limits are. |
| A plan has **token** conditions | Not enforced on MCP proxies: MCP calls carry no LLM tokens. |
| A plan has **custom** conditions | Enforced by a custom policy you provide and attach to the endpoint after `subscription-validation` v2, which puts the subscriber's plan conditions, custom ones included, in the request's metadata (`x-wso2-subscription-plan-conditions`) for the policy to read. Without such a policy, a custom condition limits nothing. |
| The `ai-hub` module is off | Plans can still be made, changed and deprecated (they are the core's), but no developer portal delivery is taken, plans count no subscriptions, and the MCP proxy's **Subscription Plans** tab is gone. The gateways keep what they have until they reconnect, then pull no plans and no subscriptions, and calls get 403 while `subscription-validation` is attached. |

## Which MCP proxies

An MCP server is registered in the core (**MCP Servers** in the console, `/api/v2/mcp-servers`): its upstream, its credential and its tools. It offers no plans itself. The organization-level MCP proxies that front it do (**MCP Proxies** in the console, `/api/v2/mcp-proxies`, where `spec.subscriptionPlans` lists the plans a proxy offers), so two proxies of one server can offer different plans. An agent picks the MCP proxies it uses as tools in its configuration (Agent › Configure › MCP tools); the plans the proxy offers apply to it there.

## The policy catalog

The console lists every MCP policy the policy hub named by `MODULE_AI_GATEWAY_POLICY_HUB_BASE_URL` (`policy_hub_base_url` in the ai-gateway module's config) has, each saved at its major version. Policies are saved per endpoint, so the gateways checked are those the selected endpoint is deployed on (in the selected environment, when it is bound to one) or, while it is deployed nowhere, the organization's active managed gateways. A policy every checked gateway reports at that major version is installed. Its settings are those of the highest version every checked gateway reports; during a rolling upgrade, when no version is common to all of them, those of the lowest version any of them reports. The others are listed as not installed, naming the gateways that lack them; they can still be added, but deploying fails until they are installed on those gateways. `subscription-validation` (v2) and `subscription-tool-ratelimit` (v1) are listed for MCP proxies only, never as LLM guardrails, whenever the gateways report them, whatever categories the policy hub gives them; a policy hub entry that lists them under MCP only supplies their name and description.

## What the gateways get

| Change | Gateway event | Pulled on connect from |
|---|---|---|
| Subscription created or changed (plan, status, key) | Its plan first, as `subscriptionPlan.created` (a gateway stores it, or replaces the one it has); then `subscription.created` or `.updated`, once for each deployment of the MCP proxy | Plans: `GET /api/internal/v1/subscription-plans`, only those a subscription to a deployed MCP proxy is on. Subscriptions: `GET /api/internal/v1/apis/{deployment id}/subscriptions` |
| Subscription deleted | `subscription.deleted`, once for each deployment; the plan stays until the gateway next connects | |
| Plan created, changed or deprecated, here or in the developer portal | Nothing: plans are subscribed to in the developer portal, so a plan reaches the gateways with its subscriptions. A deprecated plan still does, for the subscriptions on it | |

A gateway holds an MCP proxy as one deployed artifact per endpoint and environment, so a subscription is sent for each. Each copy has its own ID, derived from the subscription's, so a gateway holding two deployments of one proxy keeps both.
