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

// AI Hub UI module, for the backend `ai-hub` module. Lists the module's page plugins;
// the console registers modules, and the server turns a whole module or a single page on or off
// (GET /api/v1/ui-manifest lists "ai-hub/subscription-plans" and "ai-hub/api-portals" while the
// backend module is active and the caller may read them).
//
// Import only each page package's `/plugin` entry: the package root pulls in its page components
// and would put them in the shell's main chunk.
import { PLUGIN_API_VERSION, type UIModuleManifest } from "@agent-management-platform/types";
import { subscriptionPlansPlugin } from "@agent-management-platform/subscription-plans/plugin";
import { apiPortalsPlugin } from "@agent-management-platform/api-portals/plugin";

export const aihubModule: UIModuleManifest = {
  id: "ai-hub",
  name: "AI Hub",
  description:
    "The catalog where MCP servers and agents are offered: the subscription plans they offer, and the API portals they are published to.",
  apiVersion: PLUGIN_API_VERSION,
  plugins: [subscriptionPlansPlugin, apiPortalsPlugin],
};
