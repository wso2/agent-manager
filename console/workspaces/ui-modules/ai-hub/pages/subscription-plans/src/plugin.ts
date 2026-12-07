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

// Plugin manifest. The shell imports this module eagerly, so it must not import the page
// components: they are reached only through the dynamic import() in `load`, which keeps them in
// the package's own chunk.
import type { ComponentType } from "react";
import { ReceiptText } from "@wso2/oxygen-ui-icons-react";
import { useUIManifest } from "@agent-management-platform/api-client";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  absoluteRouteMap,
  PLUGIN_API_VERSION,
  type PluginActivationState,
  type PluginManifest,
} from "@agent-management-platform/types";

const orgNav = absoluteRouteMap.children.org.children;

/**
 * Who sees the nav item. Until the server's AI Hub module is installed, no role holds its
 * plan-read permission (the module grants it on install), so the item shows to everyone, locked
 * and saying what to install, as other modules' items do. Once it is installed, the item shows,
 * open, to users who can read plans.
 */
export function useSubscriptionPlansNav(): PluginActivationState {
  const canReadPlans = useFeatureAccess("subscription_plan_read");
  const { data, isLoading } = useUIManifest();
  if (isLoading) return undefined;
  // A manifest that couldn't be read says nothing about AI Hub: hide the item, as the shell does.
  if (!data) return false;
  const installed = data.modules.some((m) => m.name === "ai-hub");
  return installed ? canReadPlans : true;
}

export const subscriptionPlansPlugin: PluginManifest = {
  id: "subscription-plans",
  name: "Subscription Plans",
  apiVersion: PLUGIN_API_VERSION,
  contributions: [
    {
      type: "route",
      id: "org-page",
      level: "org",
      path: orgNav.subscriptionPlans.path + "/*",
      load: () =>
        import("./index").then((m) => ({
          default: m.metaData.levels!.organization as ComponentType,
        })),
    },
    {
      type: "nav-item",
      id: "nav",
      level: "org",
      section: "manage",
      order: 10,
      label: "Subscription Plans",
      icon: ReceiptText,
      route: orgNav.subscriptionPlans,
      useActivation: useSubscriptionPlansNav,
    },
  ],
};
