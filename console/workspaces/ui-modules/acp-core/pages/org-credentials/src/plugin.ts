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
import { KeyRound } from "@wso2/oxygen-ui-icons-react";
import {
  absoluteRouteMap,
  PLUGIN_API_VERSION,
  type PluginManifest,
} from "@agent-management-platform/types";
import { useCredentialsFeatures } from "@agent-management-platform/feature-management";

/**
 * Shown when the user can read OAuth2 clients or LLM service providers' API keys: each tab
 * follows its own access, so a user who manages only provider keys still reaches theirs. The API
 * Keys tab is the AI Gateway's; while it is off, the tab shows locked.
 */
function useCredentialsActivation(): boolean {
  const { canViewOAuth2Keys, canViewAPIKeys } = useCredentialsFeatures();
  return canViewOAuth2Keys || canViewAPIKeys;
}

export const credentialsPlugin: PluginManifest = {
  id: "credentials",
  name: "Credentials",
  apiVersion: PLUGIN_API_VERSION,
  useActivation: useCredentialsActivation,
  contributions: [
    {
      type: "route",
      id: "page",
      level: "org",
      path: absoluteRouteMap.children.org.children.credentials.path + "/*",
      load: () =>
        import("./Credentials.Organization").then((m) => ({
          default: m.CredentialsOrganization,
        })),
    },
    {
      type: "nav-item",
      id: "nav",
      level: "org",
      // A standalone item before Analytics (5) and Events (10), not in a section.
      section: "footer",
      order: 3,
      dividerBefore: true,
      label: "Credentials",
      icon: KeyRound,
      route: absoluteRouteMap.children.org.children.credentials,
    },
  ],
};
