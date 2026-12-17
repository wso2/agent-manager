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

// Plugin manifest. The shell imports this module eagerly, so it must not import the tab
// components: they are reached only through the dynamic import() in each `load`.
//
// The AI Gateway's parts of an LLM provider (a core resource): tabs on the provider's page,
// locked while the gateway is off, and the gateway summary on its Overview. Also the providers'
// API keys as a tab on the organization's Credentials page.
import type { ComponentType } from "react";
import {
  useCredentialsFeatures,
  useFeatureManagement,
} from "@agent-management-platform/feature-management";
import {
  PLUGIN_API_VERSION,
  PLUGIN_MOUNT_POINTS,
  PLUGIN_PAGE_TABS,
  type PluginContribution,
  type PluginManifest,
} from "@agent-management-platform/types";

const useGatewayRead = () => useFeatureManagement().hasAccess("llm_provider_gateway_read");
const useKeysRead = () => {
  const { hasAccess } = useFeatureManagement();
  return hasAccess("llm_provider_gateway_read") || hasAccess("llm_provider_api_key_manage");
};

type TabExport =
  | "DeploymentTab"
  | "AccessControlTab"
  | "SecurityTab"
  | "APIKeysTab"
  | "RateLimitingTab"
  | "GuardrailsTab"
  | "ConsumersTab";

const tab = (
  id: string,
  label: string,
  order: number,
  component: TabExport,
  useActivation = useGatewayRead,
): PluginContribution => ({
  type: "page-tab",
  id,
  page: PLUGIN_PAGE_TABS.llmProvider,
  label,
  order,
  useActivation,
  load: () => import("./index").then((m) => ({ default: m[component] as ComponentType })),
});

export const llmProviderGatewayPlugin: PluginManifest = {
  id: "llm-provider-gateway",
  name: "LLM provider gateway settings",
  apiVersion: PLUGIN_API_VERSION,
  contributions: [
    tab("deployment", "Deployment", 10, "DeploymentTab"),
    tab("access-control", "Access Control", 20, "AccessControlTab"),
    tab("security", "Security", 30, "SecurityTab"),
    tab("api-keys", "API Keys", 40, "APIKeysTab", useKeysRead),
    tab("rate-limiting", "Rate Limiting", 50, "RateLimitingTab"),
    tab("guardrails", "Guardrails", 60, "GuardrailsTab"),
    tab("consumers", "Consumers", 70, "ConsumersTab"),
    {
      // Settings > LLM provider templates: where the gateway reads a template's token usage.
      type: "page-tab",
      id: "token-extraction",
      page: PLUGIN_PAGE_TABS.llmProviderTemplate,
      label: "Token extraction",
      order: 10,
      useActivation: useGatewayRead,
      load: () =>
        import("./index").then((m) => ({
          default: m.LLMProviderTemplateTokenExtractionTab as ComponentType,
        })),
    },
    {
      type: "panel",
      id: "overview-summary",
      mountPoint: PLUGIN_MOUNT_POINTS.llmProviderOverview,
      useActivation: useGatewayRead,
      load: () =>
        import("./index").then((m) => ({
          default: m.LLMProviderGatewaySummary as ComponentType,
        })),
    },
  ],
};

/**
 * LLM service providers' API keys, all together, as a tab on the organization's Credentials page:
 * a plugin of its own, as the tab's id ("api-keys", the page's ?tab= value) is also a provider
 * page tab's.
 */
export const llmProviderAPIKeysPlugin: PluginManifest = {
  id: "llm-provider-api-keys",
  name: "LLM service providers' API keys",
  apiVersion: PLUGIN_API_VERSION,
  contributions: [
    {
      type: "page-tab",
      id: "api-keys",
      page: PLUGIN_PAGE_TABS.credentials,
      label: "API Keys",
      order: 10,
      useActivation: () => useCredentialsFeatures().canViewAPIKeys,
      load: () =>
        import("./index").then((m) => ({ default: m.CredentialsAPIKeysTab as ComponentType })),
    },
  ],
};
