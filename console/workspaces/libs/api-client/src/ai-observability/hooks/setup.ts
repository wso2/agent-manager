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

import { useAuthHooks } from "@agent-management-platform/auth";
import type { AgentSetup } from "@agent-management-platform/types";
import { useApiQuery } from "../../shared/react-query-notifications";
import { useUIModulePresent } from "../../shared/useUIModulePresent";
import { getAgentSetup } from "../apis/setup";

/** Where agents send traces; enable it only while the observability module is active. */
export function useAgentSetup(enabled: boolean) {
  const { getToken } = useAuthHooks();
  return useApiQuery<AgentSetup>({
    queryKey: ["observability-setup"],
    queryFn: () => getAgentSetup(getToken),
    enabled,
    staleTime: Infinity,
  });
}

/**
 * The same answer for the Observability plane page: which plane the organization uses and its
 * addresses, read again each time the page mounts, as another admin may have changed it.
 */
export function useObservabilitySetup() {
  const { getToken } = useAuthHooks();
  const present = useUIModulePresent("ai-observability");
  return useApiQuery<AgentSetup>({
    queryKey: ["observability-setup"],
    queryFn: () => getAgentSetup(getToken),
    enabled: present,
    staleTime: 0,
  });
}
