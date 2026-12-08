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

import { generatePath, useParams } from "react-router-dom";
import { Box } from "@wso2/oxygen-ui";
import { PageLayout } from "@agent-management-platform/views";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { useEntityNames } from "../AICostManagement/useEntityNames";
import {
  AddBudget,
  budgetRoutes,
  CostSummary,
  dashboardHref,
} from "../panels/OverviewCostPanels";

const orgNav = absoluteRouteMap.children.org.children;

/**
 * An agent's Cost tab: the summary the LLM provider page shows, for the agent. It opens the
 * project's Dashboard picked to the agent.
 */
export function AgentCost() {
  const {
    orgId = "",
    projectId = "",
    agentId = "",
  } = useParams<{ orgId: string; projectId: string; agentId: string }>();
  // The agent as budgets and cost name it: names are unique only per project.
  const agent = `${projectId}/${agentId}`;
  const name = useEntityNames(orgId).agent?.[agent] ?? agentId;
  const dashboard = generatePath(orgNav.projects.children.costManagement.path, {
    orgId,
    projectId,
  });
  return (
    <PageLayout
      title="Cost"
      description={
        <span>
          Monthly LLM cost of agent <strong>{name}</strong>.
        </span>
      }
      disableIcon
    >
      {/* In the tab: as a page action it would sit up in the agent's header. */}
      <Box
        display="flex"
        justifyContent="flex-end"
        mb={1.5}
        sx={{ "&:empty": { display: "none" } }}
      >
        <AddBudget
          orgName={orgId}
          start={{ agent }}
          kind="Agent"
          label={name}
          {...budgetRoutes(orgId)}
        />
      </Box>
      <CostSummary
        orgName={orgId}
        filter={`agent:${agent}`}
        detailsHref={dashboardHref(dashboard, "agent", agent)}
      />
    </PageLayout>
  );
}
