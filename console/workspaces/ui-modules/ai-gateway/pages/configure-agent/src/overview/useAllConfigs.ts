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

import type {
  AgentModelConfigListResponse,
  ListAgentModelConfigsPathParams,
  ListAgentModelConfigsQuery,
} from "@agent-management-platform/types";

// Configs are agent-wide but only some are deployed to any given environment, so the
// ones that apply here could be anywhere in the full list. FIRST_PAGE_LIMIT is just the
// first page; useAllConfigs fetches the rest once the first page reveals the total.
const FIRST_PAGE_LIMIT = 10;
// The list endpoints reject a larger page (gwutil.MaxLimit); more configs than this are
// left off the map rather than failing the whole request.
const MAX_PAGE_LIMIT = 100;

type ListConfigsHook = (
  params: ListAgentModelConfigsPathParams,
  query?: ListAgentModelConfigsQuery,
) => { data?: AgentModelConfigListResponse; isError: boolean };

/**
 * Fetches every config (not just the first page) by escalating to a second request sized
 * to the true total once the first page reveals it: at most 2 requests, and only 1 when
 * everything fit on the first page. The second call is skipped (empty orgName) otherwise.
 */
export function useAllConfigs(
  useListConfigs: ListConfigsHook,
  orgId: string,
  projectId: string,
  agentId: string,
) {
  const firstPage = useListConfigs(
    { orgName: orgId, projName: projectId, agentName: agentId },
    { limit: FIRST_PAGE_LIMIT, offset: 0 },
  );
  const total = firstPage.data?.pagination.count ?? 0;
  const needsMore = total > FIRST_PAGE_LIMIT;
  const fullList = useListConfigs(
    { orgName: needsMore ? orgId : "", projName: projectId, agentName: agentId },
    { limit: Math.min(total, MAX_PAGE_LIMIT), offset: 0 },
  );
  return needsMore ? fullList : firstPage;
}
