# AI cost management: budgets

How to see what your agents spend on LLM calls, and how to cap it with budgets. A budget limits spend for a day, week or month, can warn people by mail as spend grows, and can refuse requests once the limit is reached. Budgets work on traffic that goes through the AI Gateway.

## What you get

- **Cost tracking.** The gateway prices every LLM request from the model's token usage and reports it to ACP. **Cost > Dashboard** shows the totals by project, agent, API key, user, LLM provider and model.
- **Budgets.** A budget says how much a group of usage may spend, over what period, and what happens at the limit.
- **Warnings.** A budget can send a mail (or any other notification channel you have set up) when spend reaches percentages you choose, such as 50% and 100%.

## Before you start

- The AI Gateway module is on (see [Route LLM and MCP calls through the gateway](user-guide.md#route-llm-and-mcp-calls-through-the-gateway)).
- ACP serves the budget, cost and pricing APIs; the **Cost** pages and the gateway's cost reports need them.
- The gateway has cost tracking and budgets switched on in its configuration:

  ```toml
  [ai_cost.tracking]
  enabled = true
  [ai_cost.budgets]
  enabled = true
  ```

  With several gateways, also turn on `[redis]` so they share one spend total. Without it each gateway counts and enforces on its own, and the console adds what they count.
- You have the cost permissions: `acp:ai_gateway:cost:read` to see budgets, costs and prices, `acp:ai_gateway:budget:create` to create a budget, `acp:ai_gateway:budget:update` to change one, and `acp:ai_gateway:budget:delete` to delete one. Importing budgets needs both create and update, because an import can change a budget that exists.
- For warnings, an organization notification channel exists (for example an email channel with the handle `cost-owners-email`) and is available to the whole organization.

## How a budget works

| Part | What it means |
|---|---|
| **Amount and period** | A positive amount in USD, up to 12 whole digits and 2 decimals, for a UTC calendar **day**, **week** (starts Monday) or **month**. Spend starts again at zero when the period changes. |
| **Applies to** | Which usage the budget counts: an LLM provider, a project, an agent (with its project), an API key, or your own condition on the request. Leave it empty to count all LLM usage. Different types must all match; repeating a type adds alternatives, so two project filters count either project. |
| **Separate limit per** | Optional. Gives each value of a type (agent, project, provider, API key or a request attribute) its own full limit, instead of one shared limit. |
| **Enforcement** | **Block** refuses requests once spend reaches the limit; **Block at** (1–100%) lets you refuse earlier. **Allow** only counts and warns, and never refuses. |
| **Exemptions** | Traffic the budget leaves out, by provider, project, agent, API key or your own condition. |
| **Warnings** | Percentages of the amount (1–1000, up to 10) and the handles of the notification channels to tell. Each percentage is sent once per usage and period. |
| **Status** | An inactive budget is kept and listed, but nothing is counted or refused. |
| **Labels** | Up to 10 one-word labels to find and group budgets. |

After a budget is created, its name, **Reset period**, **Applies to** filters and **Separate limit per** cannot change. You can change its display name, description, amount, enforcement, **Block at**, exemptions, warnings, labels and status.

When several budgets apply to a request, all of them count it, and it is refused if any **Block** budget among them has reached its limit, or its **Block at** share when one is set.

## Create a budget in the console

1. Under **Cost**, open **Budgets**, click **Create budget** and choose **Create manually**.
2. Under **General details**, enter a name, and optionally a description and labels.
3. Under **Limit**, set the **Amount**, **Reset period** and **Enforcement**. For **Block**, set **Block at** if you want refusals before the full amount.
4. Under **Applies to**, click **Add filter** for each thing the budget counts. To give each value its own limit, set that filter to **All**, then pick **Separate limit per** under **Limit**.
5. Open **Alerts and exemptions**. Under **Exemptions**, click **Add exemption** for traffic to leave out. Under **Alerts**, set **Warn at** percentages and the **Notification channels** to tell.
6. Save. The budget is sent to the organization's gateways.

The budget's page shows this period's spend against the limit, what is left, when it resets, the unpriced requests, and the spend of each usage when the limit is split.

## Create a budget with the API

A budget is a `Budget` document. This one caps the `ticket-triage` agent in the `customer-support` project at $50 a day, warns at 50% and 100%, and blocks at the limit:

```bash
curl -X POST "http://localhost:9000/api/v2/budgets" \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" -d '{
  "apiVersion": "acp.choreolabs.com/v1",
  "kind": "Budget",
  "metadata": { "name": "ticket-triage-daily-cap", "labels": ["customer-support"] },
  "spec": {
    "displayName": "Ticket triage daily cap",
    "filters": [ { "type": "agent", "project": "customer-support", "id": "ticket-triage" } ],
    "limit": { "amount": "50.00", "period": "day", "action": "block" },
    "warnings": { "thresholds": [50, 100], "channels": ["cost-owners-email"] }
  }
}'
```

The reply is the stored budget (201) with a `status` that includes who created it, when, and this period's spend. `GET`, `PUT` and `DELETE` on `/api/v2/budgets/{name}` read, replace and remove it, and `GET .../budgets/{name}/usage` lists the spend of each usage. Deleting returns 204.

Every budget has a key that gateways count its spend under, shown in the reply as `spec.budgetKey`. Leave it out and one is made from the name and 8 random characters, so a budget you delete and create again under the same name starts at zero. To carry on an earlier budget's spend, send its key when you create the budget. A key cannot be changed: an update sends it unchanged or leaves it out, and two budgets cannot have the same one.

To limit one API key, use `{ "type": "apiKey", "id": "support-portal-key" }` as the filter. To limit a provider, use `{ "type": "llmProvider", "id": "openai-production" }`.

## What a refused request looks like

Once a budget is used up, the gateway answers the next request with **429 Too Many Requests**, a `Retry-After` header, and:

```json
{
  "code": "900806",
  "message": "Budget used up. Retry after budget(s) resets.",
  "budgets": [ { "budget": "ticket-triage-daily-cap", "limit": "50.00", "period": "day", "resetsAt": "2026-12-03T00:00:00Z" } ]
}
```

`budgets` lists the budgets that refused it, and `Retry-After` is the time until the last of them resets. The request that takes spend over the limit is allowed. The gateway counts a request's cost about a second after its response, so a quick burst can go a little over.

## Warnings

When spend first reaches a percentage you chose, ACP sends one notification to each channel on the budget. For an email channel it looks like this:

```text
Subject: ACP · Ai-gateway budget threshold crossed: Ticket triage daily cap

Budget: Ticket triage daily cap
Reached: 100% of the daily limit
Spent: $50.12 of $50.00
Resets: 3 Dec (UTC)
At the limit: requests are blocked
Organization: default
Time: Wed, 02 Dec 2026 03:34:12 UTC
Event: ai-gateway.budget.threshold_crossed (budget:…)
```

- A warning arrives shortly after the spend crosses the percentage. Reported spend is written, and warnings are raised, every 5 seconds by default (`BUDGET_USAGE_FLUSH_SECONDS`).
- Each percentage is sent once per usage and period. Changing a budget does not send warnings for what was already spent. Raising the limit gives new amounts that can warn again.
- Budgets made on a gateway warn as well. Their warnings are set in ACP.
- A channel must be available to the whole organization. If you later limit it to some projects, budgets that name it stop warning, so check your budgets first.

## See spend

- **Cost > Dashboard.** Spend over time with a breakdown by project, agent, API key, user, LLM provider or model. Filter by any of them.
- **An agent's Cost tab.** What the agent cost this month, last month and over the last three months, with a chart by model, **Add budget** and a link to the details.
- **Unpriced requests.** A request to a model with no known price is counted as $0 and shown as an unpriced request, so you can see which models have no price. The model prices the gateway uses are listed under **Cost > Pricing catalog**.

## Import budgets from a CSV file

On **Budgets**, open the **Create budget** menu and choose **Import from CSV**. Download the template to see the columns:

```text
name,displayName,description,amount,period,action,blockAt,splitBy,splitByExpression,llmProvider,project,agent,apiKey,attributes,exemptions,thresholds,channels,labels
```

Choose what happens to names that already exist: reject the import, skip them, or update them. The file is checked first, and an import is all or nothing: if any row is invalid, nothing is imported, and each problem is listed with its row and column. The file can be at most 1 MB.

## Budgets made on a gateway

A budget made on a gateway shows up in ACP. A gateway connected to ACP sends each budget made on it, whether through its management API (`POST /api/management/v1/budgets`), `ap gateway apply`, the Kubernetes operator or its declarative files. It sends the budget after each create, update and delete, and again when it reconnects. This needs deployment sync to be on (`deployment_sync_enabled` under `[controller.controlplane]` in the gateway's configuration).

The budget appears under **Cost > Budgets** with the gateway badge, and its page says "On gateways: gw-1, gw-2". It counts spend and sends warnings like any other budget. It is never sent to other gateways: to cover another gateway, create the budget on it too.

- **Same name, one budget.** Budgets with the same name on several gateways are one budget in ACP, as long as they count the same traffic: the same budget key, period, split and filters. A copy that differs fails that gateway's push, naming the field that differs. The gateway logs it.
- **The newest held copy wins.** For status, amount, action, block point, exemptions and labels, ACP keeps the newest change among the gateways that still hold the budget. When the gateway with the newest change deletes its copy, the budget keeps that change until a gateway still holding it pushes a change, or the one with the newest remaining copy reconnects. ACP keeps one copy and does not show differences between gateways.
- **What you can change in the console.** Only the display name, description and warnings (percentages and channels). A change to the status, amount, action, block point, exemptions or labels is refused with 403, naming the field. The key, period, split and filters can't change on any budget (400). A later push from a gateway never overwrites the display name, description and warnings.
- **Deleted on a gateway.** That gateway's copy is marked removed. While any gateway still holds the budget, deleting it in ACP is refused (409), naming the gateways. Once none holds it, the budget stays, locked, marked "Removed from its gateways", with its spend history. You can then delete it.
- **Refused push.** When a gateway's push of a budget it held is refused (its copy counts other traffic, or ACP can't hold it), that gateway's copy is marked removed and stops counting. Its next accepted push brings the copy back.
- **Spend** counts only from gateways that hold the budget. With a shared Redis the gateways report one total. Without it their totals add up.
- **What ACP can't hold.** A push fails, naming the field, for a name with a dot or over 63 characters, an `environment` filter, split or exemption, or a budget key that another budget already uses. Filter values are not checked against ACP's LLM providers, projects or agents.
- **Same name as a console budget.** The push fails with `a budget named "x" was created in ACP; rename the gateway's budget to import it`, and that gateway's reports for the name no longer count toward the console budget. Rename the gateway's budget. Once the gateway deletes its budget, its reports count again after about a minute, so that reports it sent before are left out.

A budget deleted on a gateway while that gateway is disconnected never reaches ACP. Its copy stays held until you remove that gateway in ACP. The same goes for a gateway's budget refused because a console budget has its name: if the gateway deletes it while disconnected, the console budget doesn't count that gateway's spend, even once the gateway applies it, until you remove that gateway in ACP.

## Limits and notes

- Names: lowercase letters, digits and hyphens, up to 63 characters.
- A budget has up to 20 filters, 100 exemptions, 10 warning percentages and 20 channels.
- Periods are UTC. A budget created part-way through a period counts only usage after it exists.
- With one gateway and no `[redis]`, a gateway restart resets what it has counted this period. Use Redis for spend that must survive restarts.
- Only LLM traffic through the AI Gateway is counted.

## Troubleshooting

| What you see | What to check |
|---|---|
| A budget never refuses | Is it **Active**? Is enforcement **Block**? Do its filters match the traffic (an agent filter needs the agent's project)? Is the gateway running with budgets on? |
| Refused sooner than expected | Another budget applies as well: the refusal's `budgets` list says which. Or **Block at** is under 100%. |
| No warning mail | The budget has warnings, and its channel exists and is available to the whole organization. Allow a few seconds. |
| "Referenced … not found" when saving | A provider, project, agent or channel in the budget does not exist in this organization. |
| A new key or budget does not take effect at once | The gateway receives changes in the background. Wait a few seconds and try again. |
