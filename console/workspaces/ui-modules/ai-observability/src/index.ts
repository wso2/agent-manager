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

// AI Observability UI module. Lists the module's page plugins; the console registers
// modules and runs a module's pages while its server module is on
// (GET /api/v2/config lists the modules that are on).
//
// Import only each page package's `/plugin` entry: the package root pulls in
// its page components and would put them in the shell's main chunk.
import {
  PLUGIN_API_VERSION,
  type UIModuleManifest,
} from "@agent-management-platform/types";
import { observabilityPlanePlugin, tracesPlugin } from "@agent-management-platform/traces/plugin";
import { evalPlugin } from "@agent-management-platform/eval/plugin";

export const aiObservabilityModule: UIModuleManifest = {
  id: "ai-observability",
  name: "AI Observability",
  serverModule: "observability",
  description: "Traces of your agents, monitors that score them, and the observability plane that keeps them.",
  apiVersion: PLUGIN_API_VERSION,
  plugins: [tracesPlugin, evalPlugin, observabilityPlanePlugin],
};
