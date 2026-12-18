/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

import type { FeatureAccessConfig } from '@agent-management-platform/am-core-ui';

/** Granted by any scope in anyOf, and only when the token also holds every scope in allOf. */
type ScopeRule = { anyOf: string[]; allOf?: string[] };

const crud = (resource: string) => [`amp:${resource}:create`, `amp:${resource}:update`, `amp:${resource}:delete`];

/** Read = the resource's read scope; write = any of its create, update or delete scopes. */
const resource = (name: string) => ({
  read: { anyOf: [`amp:${name}:read`] },
  write: { anyOf: crud(name) },
});

/** A resource of the AI Gateway module, whose scopes are amp:ai_gateway:<resource>:<action>. */
const gatewayScope = (name: string, action: string) => `amp:ai_gateway:${name}:${action}`;
const gatewayResource = (name: string) => ({
  read: { anyOf: [gatewayScope(name, 'read')] },
  write: { anyOf: ['create', 'update', 'delete'].map((action) => gatewayScope(name, action)) },
});

const project = resource('project');
const agent = resource('agent');
const agentIdentity = gatewayResource('agent_identity');
const gateway = gatewayResource('gateway');
const llmProvider = resource('llm_provider');
const llmProviderTemplate = resource('llm_provider_template');
const llmProxy = gatewayResource('llm_proxy');
const mcpServer = resource('mcp_server');
const model = resource('model');
const modelEndpoint = resource('model_endpoint');
const mcpProxy = gatewayResource('mcp_proxy');
// These writes also deploy to a non-production environment, so the server requires that scope too.
const deployNonProduction = 'amp:ai_gateway:deploy:non_production';
const a2aProxyWrite = (actions: string[]): ScopeRule => ({
  anyOf: actions.map((action) => gatewayScope('a2a_proxy', action)),
  allOf: [deployNonProduction],
});
const portalScope = (name: string, action: string) => `amp:ai_hub:${name}:${action}`;
const apiPortal = {
  read: { anyOf: [portalScope('api_portal', 'read')] },
  create: { anyOf: [portalScope('api_portal', 'create')] },
  update: { anyOf: [portalScope('api_portal', 'update')] },
  delete: { anyOf: [portalScope('api_portal', 'delete')] },
};
/** A resource of the observability module, whose scopes are amp:observability:<resource>:<action>. */
const observabilityScope = (name: string, action: string) => `amp:observability:${name}:${action}`;
const observabilityResource = (name: string) => ({
  read: { anyOf: [observabilityScope(name, 'read')] },
  write: { anyOf: ['create', 'update', 'delete'].map((action) => observabilityScope(name, action)) },
});
const evaluator = observabilityResource('evaluator');
const monitor = observabilityResource('monitor');
const idp = resource('identity_provider');
const oauth2Key = resource('oauth2_key');
const members = ['amp:org:invite_member', 'amp:org:remove_member'];
const roleScopes = ['amp:role:read', ...crud('role')];
const groupScopes = ['amp:group:read', ...crud('group')];

/** Which token scopes grant each access key. */
export const SCOPE_RULES: Record<keyof FeatureAccessConfig, ScopeRule> = {
  project_read: project.read,
  project_write: project.write,
  agent_read: agent.read,
  agent_write: agent.write,
  agent_create: { anyOf: ['amp:agent:create'] },
  agent_delete: { anyOf: ['amp:agent:delete'] },
  agent_deploy_settings_update: { anyOf: ['amp:agent:update'], allOf: [deployNonProduction] },
  agent_identity_read: agentIdentity.read,
  agent_identity_write: agentIdentity.write,
  gateway_read: gateway.read,
  gateway_write: gateway.write,
  gateway_token_write: { anyOf: [gatewayScope('gateway', 'token_manage')] },
  identity_provider_read: idp.read,
  identity_provider_create: { anyOf: ['amp:identity_provider:create'] },
  identity_provider_update: { anyOf: ['amp:identity_provider:update'] },
  identity_provider_delete: { anyOf: ['amp:identity_provider:delete'] },
  oauth2_key_read: oauth2Key.read,
  oauth2_key_create: { anyOf: ['amp:oauth2_key:create'] },
  oauth2_key_update: { anyOf: ['amp:oauth2_key:update'] },
  oauth2_key_delete: { anyOf: ['amp:oauth2_key:delete'] },
  oauth2_key_token_manage: { anyOf: ['amp:oauth2_key:token_manage'] },
  // The core owns Models and model endpoints; the AI Gateway their gateway settings and keys.
  model_read: { anyOf: [...model.read.anyOf, ...modelEndpoint.read.anyOf] },
  // Only Models are written from the console: an endpoint-only write scope would show Model
  // actions the server refuses.
  model_write: model.write,
  model_gateway_read: { anyOf: [gatewayScope('model_gateway', 'read')] },
  model_gateway_write: { anyOf: [gatewayScope('model_gateway', 'update')] },
  model_deploy: { anyOf: [gatewayScope('model_gateway', 'deploy')] },
  model_api_key_manage: { anyOf: [gatewayScope('model_gateway', 'api_key_manage')] },
  llm_provider_read: llmProvider.read,
  llm_provider_write: llmProvider.write,
  llm_provider_delete: { anyOf: ['amp:llm_provider:delete'] },
  llm_provider_gateway_read: { anyOf: [gatewayScope('llm_provider_gateway', 'read')] },
  llm_provider_gateway_write: { anyOf: [gatewayScope('llm_provider_gateway', 'update')] },
  llm_provider_gateway_deploy: { anyOf: [gatewayScope('llm_provider_gateway', 'deploy')] },
  llm_provider_gateway_guardrail_write: {
    anyOf: [gatewayScope('llm_provider_gateway', 'configure_guardrail')],
  },
  llm_provider_api_key_manage: { anyOf: [gatewayScope('llm_provider_gateway', 'api_key_manage')] },
  llm_provider_template_read: llmProviderTemplate.read,
  llm_provider_template_write: llmProviderTemplate.write,
  llm_proxy_read: llmProxy.read,
  llm_proxy_write: llmProxy.write,
  mcp_server_read: mcpServer.read,
  mcp_server_write: mcpServer.write,
  mcp_server_create: { anyOf: ['amp:mcp_server:create'] },
  mcp_server_update: { anyOf: ['amp:mcp_server:update'] },
  mcp_server_delete: { anyOf: ['amp:mcp_server:delete'] },
  catalog_item_read: { anyOf: ['amp:catalog_item:read'] },
  a2a_proxy_read: { anyOf: [gatewayScope('a2a_proxy', 'read')] },
  a2a_proxy_write: a2aProxyWrite(['create', 'update', 'delete']),
  a2a_proxy_create: a2aProxyWrite(['create']),
  // Update also covers retrying a failed deployment (refresh).
  a2a_proxy_update: a2aProxyWrite(['update']),
  a2a_proxy_delete: a2aProxyWrite(['delete']),
  mcp_proxy_read: mcpProxy.read,
  mcp_proxy_write: mcpProxy.write,
  // Subscription plans (core resources). Each action has its own scope, so a role
  // that may only deprecate plans doesn't get the edit page or the status switch.
  subscription_plan_read: { anyOf: ['amp:subscription_plan:read'] },
  subscription_plan_create: { anyOf: ['amp:subscription_plan:create'] },
  subscription_plan_update: { anyOf: ['amp:subscription_plan:update'] },
  subscription_plan_delete: { anyOf: ['amp:subscription_plan:delete'] },
  api_portal_read: apiPortal.read,
  // Each portal action is its own route permission, so a custom role may hold only some.
  api_portal_create: apiPortal.create,
  api_portal_update: apiPortal.update,
  api_portal_delete: apiPortal.delete,
  api_portal_publications_read: { anyOf: [portalScope('publication', 'read')] },
  api_portal_draft_read: { anyOf: [portalScope('publication', 'draft_read')] },
  api_portal_draft_update: { anyOf: [portalScope('publication', 'draft_update')] },
  api_portal_mcp_proxy_publish: { anyOf: [portalScope('publication', 'mcp_proxy_publish')] },
  api_portal_agent_publish: { anyOf: [portalScope('publication', 'agent_publish')] },
  // Webhook secrets: the AI Hub's own scopes (amp:ai_hub:webhook_secret:<action>).
  webhook_secret_read: { anyOf: ['amp:ai_hub:webhook_secret:read'] },
  webhook_secret_create: { anyOf: ['amp:ai_hub:webhook_secret:create'] },
  webhook_secret_rotate: { anyOf: ['amp:ai_hub:webhook_secret:rotate'] },
  webhook_secret_delete: { anyOf: ['amp:ai_hub:webhook_secret:delete'] },
  // Shadow AI Discovery: the module's own scopes (amp:shadow_ai_discovery:finding:<action>).
  shadow_ai_discovery_finding_read: { anyOf: ['amp:shadow_ai_discovery:finding:read'] },
  shadow_ai_discovery_finding_create: { anyOf: ['amp:shadow_ai_discovery:finding:create'] },
  shadow_ai_discovery_finding_update: { anyOf: ['amp:shadow_ai_discovery:finding:update'] },
  shadow_ai_discovery_finding_delete: { anyOf: ['amp:shadow_ai_discovery:finding:delete'] },
  evaluator_read: evaluator.read,
  evaluator_write: evaluator.write,
  monitor_read: monitor.read,
  monitor_write: monitor.write,
  monitor_execute: { anyOf: [observabilityScope('monitor', 'execute')] },
  evaluator_write_code: { anyOf: [observabilityScope('evaluator', 'write_code')] },
  judge_manage: { anyOf: [observabilityScope('judge', 'manage')] },
  score_read: { anyOf: [observabilityScope('score', 'read')] },
  trace_read: { anyOf: [observabilityScope('trace', 'read')] },

  // Cost management: cost read opens the dashboard, cost panels, budgets and prices. Each budget
  // action has its own scope, as for subscription plans: a role that may only update budgets
  // doesn't get the create page.
  cost_read: { anyOf: [gatewayScope('cost', 'read')] },
  budget_create: { anyOf: [gatewayScope('budget', 'create')] },
  budget_update: { anyOf: [gatewayScope('budget', 'update')] },
  budget_delete: { anyOf: [gatewayScope('budget', 'delete')] },
  // The Users page has no read scope of its own; either member scope opens it.
  member_read: { anyOf: members },
  member_invite: { anyOf: ['amp:org:invite_member'] },
  member_remove: { anyOf: ['amp:org:remove_member'] },
  // Any role or group scope opens its page, as the nav did before.
  role_read: { anyOf: roleScopes },
  role_write: { anyOf: crud('role') },
  group_read: { anyOf: groupScopes },
  group_write: { anyOf: crud('group') },
  agent_api_key_manage: { anyOf: [gatewayScope('agent_api_key', 'manage')] },
  agent_token_manage: { anyOf: ['amp:agent:token_manage'] },
};

export function accessFromScopes(scopes: ReadonlySet<string>): FeatureAccessConfig {
  const entries = Object.entries(SCOPE_RULES).map(([key, rule]) => [
    key,
    rule.anyOf.some((scope) => scopes.has(scope)) &&
      (rule.allOf ?? []).every((scope) => scopes.has(scope)),
  ]);
  return Object.fromEntries(entries) as FeatureAccessConfig;
}
