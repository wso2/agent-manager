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

// ACP Core UI module. Lists the module's page plugins; the console registers
// modules and runs a module's pages while its server module is on
// (GET /api/v2/config lists the modules that are on).
//
// Import only each page package's `/plugin` entry: the package root pulls in
// its page components and would put them in the shell's main chunk.
import {
  PLUGIN_API_VERSION,
  type UIModuleManifest,
} from "@agent-management-platform/types";
import { overviewPlugin } from "@agent-management-platform/overview/plugin";
import { resourceListingPlugin } from "@agent-management-platform/level-resource-listing/plugin";
import { addNewProjectPlugin } from "@agent-management-platform/add-new-project/plugin";
import { addNewAgentPlugin } from "@agent-management-platform/add-new-agent/plugin";
import { settingsPlugin } from "@agent-management-platform/settings/plugin";
import { externalAgentPlugin } from "@agent-management-platform/external-agent/plugin";
import { llmProvidersPlugin } from "@agent-management-platform/llm-providers/plugin";
import { mcpServersPlugin } from "@agent-management-platform/mcp-servers/plugin";
import { modelsPlugin } from "@agent-management-platform/models/plugin";
import { identityProvidersPlugin } from "@agent-management-platform/identity-providers/plugin";
import { credentialsPlugin } from "@agent-management-platform/credentials/plugin";
import { catalogPlugin } from "@agent-management-platform/catalog/plugin";
import { subscriptionPlansPlugin } from "@agent-management-platform/subscription-plans/plugin";

export const acpCoreModule: UIModuleManifest = {
  id: "acp-core",
  name: "ACP Core",
  description:
    "Overview, the catalog, project and agent listings, create flows (including externally-hosted " +
    "agents), LLM providers, MCP servers, subscription plans, settings, events, identity providers and credentials.",
  apiVersion: PLUGIN_API_VERSION,
  // Always on: the server's modules list gates the other modules only.
  core: true,
  plugins: [
    overviewPlugin,
    catalogPlugin,
    resourceListingPlugin,
    addNewProjectPlugin,
    addNewAgentPlugin,
    settingsPlugin,
    externalAgentPlugin,
    llmProvidersPlugin,
    mcpServersPlugin,
    modelsPlugin,
    identityProvidersPlugin,
    credentialsPlugin,
    subscriptionPlansPlugin,
  ],
};
