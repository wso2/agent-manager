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
import { planeServes, type AgentSetup } from "@agent-management-platform/types";
import { useApiQuery } from "../../shared/react-query-notifications";
import { getAgentSetup } from "../apis/setup";

/** How often the setup is read again while no plane keeps the organization's traces. */
const NO_PLANE_POLL_MS = 15_000;

/**
 * Where agents send traces; enable it only while the observability module is active. Read again
 * once stale, as the app's queries are, so a plane change made elsewhere shows here too.
 */
export function useAgentSetup(enabled: boolean) {
  const { getToken } = useAuthHooks();
  return useApiQuery<AgentSetup>({
    queryKey: ["observability-setup"],
    queryFn: () => getAgentSetup(getToken),
    enabled,
    refetchInterval: (query) =>
      query.state.data && !planeServes(query.state.data) ? NO_PLANE_POLL_MS : false,
  });
}
