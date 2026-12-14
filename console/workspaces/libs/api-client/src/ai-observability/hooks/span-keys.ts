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
import type { AgentPathParams, TokenRequest, TokenResponse } from "@agent-management-platform/types";
import { useApiQuery } from "../../shared/react-query-notifications";
import { useUIModulePresent } from "../../shared/useUIModulePresent";
import { createSpanKey } from "../apis/span-keys";

/**
 * An agent's span key, asked for only once `enabled` is set and never again on its own (mount,
 * focus, reconnect); callers ask for a new one with refetch(). It stays cached for the session so
 * the key remains visible while the drawer remounts. `environment` only scopes that cache, so a
 * key shown for one environment never shows for another. Errors are left to the caller to show.
 */
export function useSpanKey(
  params: AgentPathParams,
  body?: TokenRequest,
  enabled: boolean = false,
  environment?: string,
) {
  const { getToken } = useAuthHooks();
  const observabilityPresent = useUIModulePresent("ai-observability");
  return useApiQuery<TokenResponse>({
    // The lifetime is not in the key: changing it must not ask for a key on its own.
    queryKey: ["span-key", params.orgName, params.projName, params.agentName, environment],
    queryFn: () => createSpanKey(params, body, getToken),
    enabled: observabilityPresent && enabled,
    silent: true,
    retry: false,
    staleTime: Infinity,
    gcTime: Infinity,
    refetchOnMount: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });
}
