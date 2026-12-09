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
import { useAPIKeySources, useAPIKeySourcesPending } from "@agent-management-platform/views";

/**
 * Shown when the user can read OAuth2 clients or some module gives them API keys to list: each tab
 * follows its own access, so a user who manages only LLM provider keys still reaches theirs.
 */
function useCredentialsActivation(): boolean | undefined {
  const { canViewOAuth2Keys } = useCredentialsFeatures();
  const apiKeySources = useAPIKeySources();
  const sourcesPending = useAPIKeySourcesPending();
  if (canViewOAuth2Keys || apiKeySources.length > 0) return true;
  // Pending while a source is still settling, so a link to the page doesn't show Not Found first.
  return sourcesPending ? undefined : false;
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
      // First in Identity & Access, ahead of Agent identities (5).
      section: "agent-identities",
      order: 1,
      label: "Credentials",
      icon: KeyRound,
      route: absoluteRouteMap.children.org.children.credentials,
    },
  ],
};
