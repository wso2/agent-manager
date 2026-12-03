/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import { useMemo } from "react";
import { useTokenScopes } from "@agent-management-platform/api-client";

export interface AgentRegistryAccess {
  /** Whether the scope sets are known yet. */
  resolved: boolean;
  /** May see the agent registry: every agent in the organization and its governance. */
  canRead: boolean;
}

/**
 * Whether the caller may see the agent registry (organization admins, by default). The
 * service enforces it; the console only hides what would fail.
 */
export function useAgentRegistryAccess(): AgentRegistryAccess {
  const { enforced, resolved, scopes } = useTokenScopes();
  return useMemo(() => {
    if (!enforced) return { resolved: true, canRead: true };
    return { resolved, canRead: scopes.has("amp:agent-registry:read") };
  }, [enforced, resolved, scopes]);
}
