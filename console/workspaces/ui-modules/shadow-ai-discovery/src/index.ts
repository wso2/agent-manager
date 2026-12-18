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

// Shadow AI Discovery UI module, for the backend `shadow-ai-discovery` module.
// Lists the module's page plugins; the console registers modules and runs these
// pages while GET /api/v2/config lists "shadow-ai-discovery" in its modules.
//
// Import only each page package's `/plugin` entry: the package root pulls in its
// page components and would put them in the shell's main chunk.
import { PLUGIN_API_VERSION, type UIModuleManifest } from "@agent-management-platform/types";
import { shadowAIDiscoveryPlugin } from "@agent-management-platform/shadow-ai-discovery/plugin";

export const shadowAIDiscoveryModule: UIModuleManifest = {
  id: "shadow-ai-discovery",
  name: "Shadow AI Discovery",
  serverModule: "shadow-ai-discovery",
  description:
    "Finds the agents your organization runs on AI platforms and in code, outside Agent Manager.",
  apiVersion: PLUGIN_API_VERSION,
  plugins: [shadowAIDiscoveryPlugin],
};
