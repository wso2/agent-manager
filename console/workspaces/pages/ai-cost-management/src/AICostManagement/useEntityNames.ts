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
import {
  useListAllLLMProviders,
  useListAllProjects,
  useListEnvironments,
  useListOrgAgents,
} from "@agent-management-platform/api-client";
import { useFeatureManagement } from "@agent-management-platform/feature-management";
import type { CostNames } from "./costFormat";

/**
 * Display names of the organization's LLM providers, projects, environments and agents,
 * keyed by the handles budgets and cost data use (agents as project/agent). A handle with
 * no entry is shown as is; so is every handle when the user may not read that kind of
 * resource, as the names only decorate the page.
 */
export function useEntityNames(orgName: string): CostNames {
  const { hasAccess } = useFeatureManagement();
  const providers = useListAllLLMProviders(
    { orgName },
    { enabled: hasAccess("llm_provider_read"), silent: true },
  );
  const projects = useListAllProjects(
    { orgName },
    { enabled: hasAccess("project_read"), silent: true },
  );
  const agents = useListOrgAgents(
    { orgName },
    { enabled: hasAccess("agent_read"), silent: true },
  );
  const environments = useListEnvironments({
    orgName: hasAccess("env_read") ? orgName : undefined,
  });
  return useMemo<CostNames>(
    () => ({
      llmProvider: Object.fromEntries(
        (providers.data?.providers ?? []).map((p) => [p.id, p.name || p.id]),
      ),
      project: Object.fromEntries(
        (projects.data?.projects ?? []).map((p) => [
          p.name,
          p.displayName || p.name,
        ]),
      ),
      environment: Object.fromEntries(
        (environments.data ?? []).map((e) => [e.name, e.displayName || e.name]),
      ),
      agent: Object.fromEntries(
        (agents.data?.agents ?? []).map((a) => [
          `${a.projectName}/${a.name}`,
          a.displayName || a.name,
        ]),
      ),
    }),
    [providers.data, projects.data, agents.data, environments.data],
  );
}
