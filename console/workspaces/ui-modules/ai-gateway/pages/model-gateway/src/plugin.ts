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
import type { ComponentType } from "react";
import { useFeatureManagement } from "@agent-management-platform/feature-management";
import {
  PLUGIN_API_VERSION,
  PLUGIN_MOUNT_POINTS,
  PLUGIN_PAGE_TABS,
  type PluginContribution,
  type PluginManifest,
} from "@agent-management-platform/types";

type Export =
  | "ModelPoliciesTab"
  | "ModelDeploymentsTab"
  | "ModelAPIKeysTab"
  | "ModelGatewaySummary"
  | "EndpointDeploymentTab"
  | "EndpointTransformersTab"
  | "EndpointSecurityTab"
  | "EndpointAPIKeysTab"
  | "EndpointGatewaySummary";

const useGatewayRead = () => useFeatureManagement().hasAccess("model_gateway_read");
// The keys tabs load the gateway config first, so they need gateway read as well.
const useKeysManage = () => {
  const { hasAccess } = useFeatureManagement();
  return hasAccess("model_api_key_manage") && hasAccess("model_gateway_read");
};

const load = (component: Export) => () =>
  import("./index").then((m) => ({ default: m[component] as ComponentType }));

const tab = (
  page: string,
  id: string,
  label: string,
  order: number,
  component: Export,
  useActivation = useGatewayRead,
): PluginContribution => ({
  type: "page-tab",
  id,
  page,
  label,
  order,
  useActivation,
  load: load(component),
});

/** The AI Gateway's tabs and Overview panels on the core's Model and model endpoint pages. */
export const modelGatewayPlugin: PluginManifest = {
  id: "model-gateway",
  name: "Model gateway settings",
  apiVersion: PLUGIN_API_VERSION,
  contributions: [
    tab(PLUGIN_PAGE_TABS.model, "policies", "Policies", 10, "ModelPoliciesTab"),
    tab(PLUGIN_PAGE_TABS.model, "deployments", "Deployments", 20, "ModelDeploymentsTab"),
    tab(PLUGIN_PAGE_TABS.model, "api-keys", "API keys", 30, "ModelAPIKeysTab", useKeysManage),
    tab(PLUGIN_PAGE_TABS.modelEndpoint, "deployment", "Deployment", 10, "EndpointDeploymentTab"),
    tab(
      PLUGIN_PAGE_TABS.modelEndpoint,
      "transformers",
      "Transformers",
      20,
      "EndpointTransformersTab",
    ),
    tab(PLUGIN_PAGE_TABS.modelEndpoint, "security", "Security", 25, "EndpointSecurityTab"),
    tab(
      PLUGIN_PAGE_TABS.modelEndpoint,
      "api-keys",
      "API keys",
      30,
      "EndpointAPIKeysTab",
      useKeysManage,
    ),
    {
      type: "panel",
      id: "model-overview",
      mountPoint: PLUGIN_MOUNT_POINTS.modelOverview,
      useActivation: useGatewayRead,
      load: load("ModelGatewaySummary"),
    },
    {
      type: "panel",
      id: "model-endpoint-overview",
      mountPoint: PLUGIN_MOUNT_POINTS.modelEndpointOverview,
      useActivation: useGatewayRead,
      load: load("EndpointGatewaySummary"),
    },
    // [agent-model-binding] Agents calling Models is held for the next cut. Uncomment to restore.
    // {
    //   type: "panel",
    //   id: "model-used-by",
    //   mountPoint: PLUGIN_MOUNT_POINTS.modelOverview,
    //   useActivation: useGatewayRead,
    //   load: load("ModelUsedByPanel"),
    // },
  ],
};
