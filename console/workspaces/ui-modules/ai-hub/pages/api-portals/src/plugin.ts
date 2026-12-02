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

// Plugin manifest. The shell imports this module eagerly, so it must not import
// the page components: they are reached only through the dynamic import() in
// each `load`, which keeps them in the package's own chunk.
import { Store } from "@wso2/oxygen-ui-icons-react";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  absoluteRouteMap,
  PLUGIN_API_VERSION,
  type PluginManifest,
} from "@agent-management-platform/types";

const orgNav = absoluteRouteMap.children.org.children;

export const apiPortalsPlugin: PluginManifest = {
  id: "api-portals",
  name: "Portals",
  apiVersion: PLUGIN_API_VERSION,
  contributions: [
    {
      // The organization's API portal registry.
      type: "route",
      id: "page",
      level: "org",
      path: orgNav.apiPortals.path + "/*",
      load: () => import("./APIPortalsPage").then((m) => ({ default: m.OrgAPIPortals })),
    },
    {
      type: "nav-item",
      id: "nav",
      level: "org",
      section: "infrastructure",
      order: 20,
      label: "Portals",
      icon: Store,
      route: orgNav.apiPortals,
      useActivation: () => useFeatureAccess("api_portal_read"),
    },
  ],
};
