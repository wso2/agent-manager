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

import {
  useGetAgent,
  useGetAgentCard,
  useListAgentMCPConfigs,
  useListAgentModelConfigs,
} from "@agent-management-platform/api-client";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { servesA2A } from "@agent-management-platform/views";

export interface AgentSetupState {
  /**
   * "loading": a source has not answered yet. "needed": nothing is configured, so the
   * first-run checklist shows. "done": the checklist does not show (configured, a failed
   * fetch, or no write access).
   */
  status: "loading" | "needed" | "done";
  /** The agent serves A2A, so an agent card can be set up. */
  isA2A: boolean;
}

/**
 * Whether the agent still needs its first-run setup: no model configuration, no MCP server
 * and no A2A agent card. Counts are agent-wide, not per environment. A failed fetch is not
 * proof that nothing is configured, so it reads as "done".
 */
export function useAgentSetupState(
  orgId: string,
  projectId: string,
  agentId: string,
  envId: string,
): AgentSetupState {
  const { canWrite } = useResourceAccess("agent");
  const { data: agent } = useGetAgent({ orgName: orgId, projName: projectId, agentName: agentId });
  const isA2A = servesA2A(agent);
  const params = { orgName: orgId, projName: projectId, agentName: agentId };
  const page = { limit: 1, offset: 0 };
  const { data: models, isError: modelsFailed } = useListAgentModelConfigs(params, page);
  const { data: mcps, isError: mcpsFailed } = useListAgentMCPConfigs(params, page);
  const {
    data: card, isLoading: cardLoading, isError: cardFailed,
  } = useGetAgentCard({ ...params, envId }, { enabled: isA2A });

  // A failed request has no data but has answered: it settles as "done", never "loading".
  const waiting =
    (!models && !modelsFailed) || (!mcps && !mcpsFailed) || (isA2A && cardLoading);
  if (waiting) {
    return { status: "loading", isA2A };
  }
  const failed = modelsFailed || mcpsFailed || (isA2A && cardFailed && card !== null);
  const nothingConfigured =
    (models?.pagination.count ?? 0) === 0 &&
    (mcps?.pagination.count ?? 0) === 0 &&
    (!isA2A || card === null);
  return { status: canWrite && !failed && nothingConfigured ? "needed" : "done", isA2A };
}

/** Opens the agent setup drawer (API key and connection details) via its search param. */
export const SETUP_SEARCH_PARAM = "setup";
