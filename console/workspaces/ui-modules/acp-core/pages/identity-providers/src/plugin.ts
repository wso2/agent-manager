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
// `load`, which keeps them in their own chunk.
import { UserRoundCog } from "@wso2/oxygen-ui-icons-react";
import {
  absoluteRouteMap,
  PLUGIN_API_VERSION,
  type PluginManifest,
} from "@agent-management-platform/types";
import { useIdentityProviderFeatures } from "@agent-management-platform/feature-management";

export const identityProvidersPlugin: PluginManifest = {
  id: "identity-providers",
  name: "Identity providers",
  apiVersion: PLUGIN_API_VERSION,
  // Hidden when the user lacks identity provider read access.
  useActivation: () => useIdentityProviderFeatures().canView,
  contributions: [
    {
      type: "route",
      id: "page",
      level: "org",
      path: absoluteRouteMap.children.org.children.idps.path + "/*",
      load: () =>
        import("./IdentityProviders.Organization").then((m) => ({
          default: m.IdentityProvidersOrganization,
        })),
    },
    {
      type: "nav-item",
      id: "nav",
      level: "org",
      // The slot the navigation design reserves for identity providers.
      section: "infrastructure",
      order: 30,
      label: "Identity providers",
      icon: UserRoundCog,
      route: absoluteRouteMap.children.org.children.idps,
    },
  ],
};
