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

import { useRouteAgent } from "@agent-management-platform/api-client";
import { useIsUIModuleInstalled } from "@agent-management-platform/views";
import type { PluginActivationState } from "@agent-management-platform/types";

export function useCoreAgentIdentity(): PluginActivationState {
  const { data: agent, isLoading } = useRouteAgent();
  const legacyInstalled = useIsUIModuleInstalled("agent-identity");
  if (isLoading) return undefined;
  if (!agent) return false;
  if (agent.identity?.source === "trusted_idp") return true;
  if (legacyInstalled === undefined) return undefined;
  return (
    !agent.identity &&
    agent.provisioning.type === "external" &&
    !legacyInstalled
  );
}

// The legacy module owns the Agent ID tab until a trusted IdP is configured,
// but its page still needs a route into core's external identity editor.
export function useCoreAgentIdentityEdit(): PluginActivationState {
  const { data: agent, isLoading } = useRouteAgent();
  if (isLoading) return undefined;
  return !!agent && (agent.identity?.source === "trusted_idp" ||
    (!agent.identity && agent.provisioning.type === "external"));
}
