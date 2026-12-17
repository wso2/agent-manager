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

import { Box, Skeleton, Stack, Typography } from "@wso2/oxygen-ui";
import { CircleDollarSign } from "@wso2/oxygen-ui-icons-react";
import { generatePath } from "react-router-dom";
import {
  OverviewCardHeader,
  type AgentOverviewPanelProps,
} from "@agent-management-platform/shared-component";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { formatUsdCents } from "../AICostManagement/costFormat";
import { useEntityCost } from "./EntityCostPanel";

const agentNav = absoluteRouteMap.children.org.children.projects.children.agents.children;

/** A figure under its label; the lead one large, the others small. */
function Figure({
  label,
  value,
  loading,
  lead = false,
}: {
  label: string;
  value: string;
  loading: boolean;
  lead?: boolean;
}) {
  return (
    <Box minWidth={0}>
      <Typography variant="caption" color="text.secondary" noWrap display="block">
        {label}
      </Typography>
      {loading ? (
        <Skeleton variant="text" width={lead ? 96 : 56} height={lead ? 40 : 24} />
      ) : (
        <Typography
          variant={lead ? "h4" : "body1"}
          fontWeight={lead ? 700 : 600}
          sx={{ fontVariantNumeric: "tabular-nums" }}
        >
          {value}
        </Typography>
      )}
    </Box>
  );
}

/**
 * The agent overview's Cost section: the agent's LLM cost this month so far, then last
 * month and the three kept months; linking to the agent's Cost tab. A section of the
 * overview's side column, whose card it sits in.
 */
export function AgentOverviewCostPanel({ orgId, projectId, agentId }: AgentOverviewPanelProps) {
  // The agent as cost names it: names are unique only per project.
  const cost = useEntityCost(orgId, `agent:${projectId}/${agentId}`);
  const href = generatePath(agentNav.costManagement.path, { orgId, projectId, agentId });
  return (
    <Box>
      <OverviewCardHeader title="Cost" icon={CircleDollarSign} actionHref={href} />
      {cost.error ? (
        <Typography variant="body2" color="text.secondary" mt={1}>
          Couldn&apos;t load cost. Reload the page to try again.
        </Typography>
      ) : (
        <Stack spacing={1.5} mt={1}>
          {/* No change from last month: costs come as monthly totals, and a part month
              against a whole one always reads as a saving. */}
          <Figure
            label="This month so far"
            value={formatUsdCents(cost.current)}
            loading={cost.isLoading}
            lead
          />
          <Stack direction="row" spacing={3}>
            <Figure label="Last month" value={formatUsdCents(cost.last)} loading={cost.isLoading} />
            <Figure
              label="Past 3 months"
              value={formatUsdCents(cost.window)}
              loading={cost.isLoading}
            />
          </Stack>
        </Stack>
      )}
    </Box>
  );
}
