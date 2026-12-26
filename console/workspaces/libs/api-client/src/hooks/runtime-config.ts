/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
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

import { useApiQuery } from "./react-query-notifications";
import { getRuntimeConfig } from "../apis/runtime-config";
import type { ConfigResponse } from "@agent-management-platform/types";

export function useRuntimeConfig() {
  return useApiQuery<ConfigResponse>({
    queryKey: ["runtime-config"],
    queryFn: () => getRuntimeConfig(),
    staleTime: Infinity,
    retry: 1,
  });
}

/**
 * Whether cost management is on. The service decides, through GET /api/v1/config; the
 * console has no flag of its own. On unless the service says it is off, so a service that
 * does not say yet keeps the Cost pages.
 */
export function useCostManagementEnabled(): boolean {
  const { data } = useRuntimeConfig();
  return data?.costManagementEnabled !== false;
}
