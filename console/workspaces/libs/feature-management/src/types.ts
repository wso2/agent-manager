/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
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

/**
 * Feature flags, read from the runtime config's `featureFlags`. Every key defaults
 * to `false`. Augment this interface to add keys.
 */
export interface FeatureFlags {
  /** Hides the environment ThunderID console link; other Agent ID features are unchanged. */
  disableThunderConsole: boolean;
  /** Shows the private Git repository option when building agents from source. */
  enablePrivateRepoSupport: boolean;
  /** Identity provider management calls the REST API instead of showing the script. */
  enableIdentityProviderManagedMode: boolean;
  /**
   * Enables Profile Settings editing and the organization Settings navigation. Off for
   * deployments where an external identity platform owns users and the organization.
   */
  enableProfileManagement: boolean;
  /** Enables the Add User, Invite User, Create Role and Create Group buttons. */
  enableUserManagement: boolean;
  /** Shows the Agent ID pages, identity groups/roles, and the agent overview section. */
  enableAgentIdentity: boolean;
  /** Offers self-hosted gateways: registering one and issuing its tokens. */
  enableSelfHostedGateways: boolean;
  /** Environments are managed outside the console; hides the Environments pages. */
  externallyManagedEnv: boolean;
  /** Gateways are managed outside the console; hides the Gateways pages. */
  externallyManagedGateway: boolean;
  /** Deployment pipelines are managed outside the console; hides their pages. */
  externallyManagedPipeline: boolean;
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
  agent_kind_read: boolean;
  agent_kind_write: boolean;
  agent_identity_read: boolean;
  agent_identity_write: boolean;
  env_read: boolean;
  env_write: boolean;
  gateway_read: boolean;
  gateway_write: boolean;
  /** Create and revoke self-hosted gateway registration tokens. */
  gateway_token_write: boolean;
  /** Key managers have separate create, update and delete permissions, so no `_write`. */
  key_manager_read: boolean;
  key_manager_create: boolean;
  key_manager_update: boolean;
  key_manager_delete: boolean;
  /** OAuth2 keys: separate create, update and delete permissions, and one to get tokens. */
  oauth2_key_read: boolean;
  oauth2_key_create: boolean;
  oauth2_key_update: boolean;
  oauth2_key_delete: boolean;
  oauth2_key_token_manage: boolean;
  pipeline_read: boolean;
  pipeline_write: boolean;
  git_secret_read: boolean;
  git_secret_write: boolean;
  llm_provider_read: boolean;
  llm_provider_write: boolean;
  /** Create, rotate and revoke an LLM provider's API keys. */
  llm_provider_api_key_manage: boolean;
  llm_provider_template_read: boolean;
  llm_provider_template_write: boolean;
  llm_proxy_read: boolean;
  llm_proxy_write: boolean;
  mcp_server_read: boolean;
  mcp_server_write: boolean;
  evaluator_read: boolean;
  evaluator_write: boolean;
  monitor_read: boolean;
  monitor_write: boolean;
  /** Start, stop and re-run monitors. */
  monitor_execute: boolean;
  member_read: boolean;
  /** Add or invite users to the organization. */
  member_invite: boolean;
  /** Remove users from the organization. */
  member_remove: boolean;
  role_read: boolean;
  role_write: boolean;
  group_read: boolean;
  group_write: boolean;
  /** Deploy, promote or change an agent's deployment in non-production environments. */
  agent_deploy: boolean;
  /** Also needed, beside `agent_deploy`, to act on production environments. */
  agent_deploy_production: boolean;
  /** Suspend or resume an agent's deployment. */
  agent_suspend: boolean;
  /** Trigger an agent build. */
  agent_build: boolean;
  /** Create and revoke agent API keys, including config-scoped keys. */
  agent_api_key_manage: boolean;
  /** Generate agent access tokens. */
  agent_token_manage: boolean;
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
