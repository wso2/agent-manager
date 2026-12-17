/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

import { useListMCPProxies, useListProjectMCPProxies } from "@agent-management-platform/api-client";

/** A listing page's MCP proxies: the project's own, or the organization's without a project. */
export function useScopedMCPProxies(orgId: string, projectId?: string) {
  const org = useListMCPProxies({ orgName: projectId ? "" : orgId });
  const project = useListProjectMCPProxies({ orgName: orgId, projName: projectId });
  return projectId ? project : org;
}
