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

// Agent Identity UI module. Lists the module's page plugins; the console registers
// modules and runs a module's pages while its server module is on
// (GET /api/v2/config lists the modules that are on).
//
// Import only each page package's `/plugin` entry: the package root pulls in
// its page components and would put them in the shell's main chunk.
import {
  PLUGIN_API_VERSION,
  type UIModuleInstallState,
  type UIModuleManifest,
} from "@agent-management-platform/types";
import { useFeatureFlag } from "@agent-management-platform/feature-management";
import { agentIdentityPlugin } from "@agent-management-platform/env-thunders/plugin";

/** Installed when the deployment turns agent identity on (featureFlags.enableAgentIdentity). */
function useDetectAgentIdentity(): UIModuleInstallState {
  return useFeatureFlag("enableAgentIdentity") ? "installed" : "not-installed";
}

export const agentIdentityModule: UIModuleManifest = {
  id: "agent-identity",
  name: "Agent Identity",
  serverModule: "ai-gateway",
  description: "Agent IDs and the groups and roles agents can hold.",
  apiVersion: PLUGIN_API_VERSION,
  installation: {
    useDetect: useDetectAgentIdentity,
    // The flag is on by default; it is off when the console doesn't sign in with ThunderID.
    notInstalledText:
      "Agent identities are kept in ThunderID, so they need the deployment to sign in with " +
      "ThunderID. With file sign-in, or another OpenID Connect provider, they are not available.",
  },
  plugins: [agentIdentityPlugin],
};
