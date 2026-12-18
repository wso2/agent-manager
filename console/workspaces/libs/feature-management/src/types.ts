/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs LLC licenses this file to you under the Apache License,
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

/**
 * Feature flags, read from the runtime config's `featureFlags`. Every key defaults
 * to `false`. Augment this interface to add keys.
 */
export interface FeatureFlags {
  /** Hides the environment ThunderID console link; other Agent ID features are unchanged. */
  disableThunderConsole: boolean;
  /** Shows the Agent ID pages, identity groups/roles, and the agent overview section. */
  enableAgentIdentity: boolean;
  /** Gateways are managed outside the console; hides the Gateways pages. */
  externallyManagedGateway: boolean;
  /**
   * Shows joining another organization's observability plane and adding organizations to your
   * own.
   */
  enableObservabilityPlaneSharing: boolean;
}

/**
 * What the current user may do. Every key defaults to `true`. A resource has a
 * `<resource>_read` and a `<resource>_write` key (write = create, update, delete).
 * Augment this interface to add keys.
 */
export interface FeatureAccessConfig {
  project_read: boolean;
  project_write: boolean;
  agent_read: boolean;
  agent_write: boolean;
  /** Create agents; checked on its own so update-only roles don't get the wizard. */
  agent_create: boolean;
  /** Delete agents. */
  agent_delete: boolean;
  /**
   * Change what an agent deploys with: deploy settings and its agent card URL.
   * Needs the agent update scope and the non-production deploy scope.
   */
  agent_deploy_settings_update: boolean;
  agent_identity_read: boolean;
  agent_identity_write: boolean;
  gateway_read: boolean;
  gateway_write: boolean;
  /** Create and revoke self-hosted gateway registration tokens. */
  gateway_token_write: boolean;
  /** Identity providers have separate create, update and delete permissions, so no `_write`. */
  identity_provider_read: boolean;
  identity_provider_create: boolean;
  identity_provider_update: boolean;
  identity_provider_delete: boolean;
  /** OAuth2 keys: separate create, update and delete permissions, and one to get tokens. */
  oauth2_key_read: boolean;
  oauth2_key_create: boolean;
  oauth2_key_update: boolean;
  oauth2_key_delete: boolean;
  oauth2_key_token_manage: boolean;
  /** View Models and model endpoints. */
  model_read: boolean;
  /** Create, update and delete Models. */
  model_write: boolean;
  /** View Models' and model endpoints' gateway settings and where they are deployed. */
  model_gateway_read: boolean;
  /** Change Models' and model endpoints' gateway settings (policies, security, transformers). */
  model_gateway_write: boolean;
  /** Place Models and model endpoints on gateways. */
  model_deploy: boolean;
  /** Create, rotate and revoke model endpoint API keys. */
  model_api_key_manage: boolean;
  llm_provider_read: boolean;
  llm_provider_write: boolean;
  /** Delete an LLM provider; also needed to release one a module manages. */
  llm_provider_delete: boolean;
  /** Read an LLM provider's AI Gateway settings, deployments and consumers. */
  llm_provider_gateway_read: boolean;
  /** Change an LLM provider's AI Gateway settings (security, access control, rate limits). */
  llm_provider_gateway_write: boolean;
  /** Choose the gateways an LLM provider is deployed to. */
  llm_provider_gateway_deploy: boolean;
  /** Set an LLM provider's guardrails. */
  llm_provider_gateway_guardrail_write: boolean;
  /** Create, rotate and revoke an LLM provider's API keys. */
  llm_provider_api_key_manage: boolean;
  llm_provider_template_read: boolean;
  llm_provider_template_write: boolean;
  llm_proxy_read: boolean;
  llm_proxy_write: boolean;
  mcp_server_read: boolean;
  mcp_server_write: boolean;
  /** The organization's catalog of agents across every project; for organization admins. */
  catalog_item_read: boolean;
  /** Register MCP servers; also needed to fetch a server's tools (fetch-server-info). */
  mcp_server_create: boolean;
  /** Change a registered MCP server (its URL, credential and tools). */
  mcp_server_update: boolean;
  /** Delete a registered MCP server; also needed to release one a module manages. */
  mcp_server_delete: boolean;
  /**
   * A2A proxies: an external A2A agent served through the AI Gateway.
   * Writes also need the non-production deploy scope.
   */
  a2a_proxy_read: boolean;
  a2a_proxy_write: boolean;
  /** Route an agent through the gateway. */
  a2a_proxy_create: boolean;
  /** Change a proxy's upstream credential, or retry its deployment. */
  a2a_proxy_update: boolean;
  /** Stop routing an agent through the gateway. */
  a2a_proxy_delete: boolean;
  /** MCP proxies: MCP servers served through the AI Gateway. */
  mcp_proxy_read: boolean;
  mcp_proxy_write: boolean;
  /** View subscription plans (core resources). */
  subscription_plan_read: boolean;
  /** Create subscription plans. */
  subscription_plan_create: boolean;
  /** Edit subscription plans, including their status. */
  subscription_plan_update: boolean;
  /** Deprecate subscription plans (POST /subscription-plans/deprecate; the plan-delete scope). */
  subscription_plan_delete: boolean;
  /** See the organization's API portals (the AI Hub module). */
  api_portal_read: boolean;
  /** Register an API portal. */
  api_portal_create: boolean;
  /** Change an API portal, including replacing its access key. */
  api_portal_update: boolean;
  /** Remove an API portal. */
  api_portal_delete: boolean;
  /** See where MCP servers and agents are listed on API portals. */
  api_portal_publications_read: boolean;
  /** See the draft listings of MCP servers and agents for API portals. */
  api_portal_draft_read: boolean;
  /** Save the draft listings of MCP servers and agents for API portals. */
  api_portal_draft_update: boolean;
  /** Publish MCP servers to API portals, deprecate and unpublish them. */
  api_portal_mcp_proxy_publish: boolean;
  /** Publish A2A agents to API portals, deprecate and unpublish them. */
  api_portal_agent_publish: boolean;
  /** See an API portal's webhook secret (masked). */
  webhook_secret_read: boolean;
  /** Issue an API portal's webhook secret. */
  webhook_secret_create: boolean;
  /** Rotate an API portal's webhook secret. */
  webhook_secret_rotate: boolean;
  /** Delete an old version of an API portal's webhook secret. */
  webhook_secret_delete: boolean;
  /** See Shadow AI Discovery: its sources, scans and the agents they found. */
  shadow_ai_discovery_finding_read: boolean;
  /** Add sources, start scans and create source code scan commands. */
  shadow_ai_discovery_finding_create: boolean;
  /** Change and test sources, upload scan results and inventory files, cancel scans. */
  shadow_ai_discovery_finding_update: boolean;
  /** Delete sources, scans and the agents found. */
  shadow_ai_discovery_finding_delete: boolean;
  evaluator_read: boolean;
  evaluator_write: boolean;
  monitor_read: boolean;
  monitor_write: boolean;
  /** Start, stop and re-run monitors. */
  monitor_execute: boolean;
  /** Create, change or delete custom code evaluators. */
  evaluator_write_code: boolean;
  /** Set the organization's LLM judge connection. */
  judge_manage: boolean;
  /** Read evaluation scores. */
  score_read: boolean;
  /** Read agents' traces. */
  trace_read: boolean;
  member_read: boolean;
  /** Add or invite users to the organization. */
  member_invite: boolean;
  /** Remove users from the organization. */
  member_remove: boolean;
  role_read: boolean;
  role_write: boolean;
  group_read: boolean;
  group_write: boolean;
  /** Create and revoke agent API keys, including config-scoped keys. */
  agent_api_key_manage: boolean;
  /** Generate agent access tokens. */
  agent_token_manage: boolean;
  /** View cost management: the cost dashboard and panels, budgets and the price list. */
  cost_read: boolean;
  /** Create a budget, and import budgets (with budget_update). */
  budget_create: boolean;
  /** Edit, disable and enable a budget, and import budgets (with budget_create). */
  budget_update: boolean;
  /** Delete a budget. */
  budget_delete: boolean;
}

export type FeatureFlagKey = keyof FeatureFlags;
export type FeatureAccessKey = keyof FeatureAccessConfig;

/** Resources with a `<resource>_read` / `<resource>_write` access pair. */
export type AccessResource = {
  [K in FeatureAccessKey]: K extends `${infer R}_read`
    ? `${R}_write` extends FeatureAccessKey ? R : never
    : never;
}[FeatureAccessKey];

export interface FeatureManagement {
  featureFlags: Partial<FeatureFlags>;
  featureAccess: Partial<FeatureAccessConfig>;
  /** True while the user's access is still being worked out. */
  isAccessLoading: boolean;
  /** The flag's value; `false` when unset. */
  isFlagOn: (key: FeatureFlagKey) => boolean;
  /** Whether the user has this access; `true` when unset. */
  hasAccess: (key: FeatureAccessKey) => boolean;
}
