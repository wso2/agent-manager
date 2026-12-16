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

import { Box, Card, CardContent, Skeleton, Typography } from "@wso2/oxygen-ui";
import { CircleDollarSign } from "@wso2/oxygen-ui-icons-react";
import { generatePath } from "react-router-dom";
import {
  NESTED_CARD_SX,
  OverviewCardHeader,
  type AgentOverviewPanelProps,
} from "@agent-management-platform/shared-component";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { formatUsdCents } from "../AICostManagement/costFormat";
import { useEntityCost } from "./EntityCostPanel";

const agentNav = absoluteRouteMap.children.org.children.projects.children.agents.children;

/** This month against last, as "+21% vs last month"; nothing to compare without last month. */
export function monthOverMonth(current: number, last: number) {
  if (last <= 0) return null;
  const change = Math.round(((current - last) / last) * 100);
  return {
    label: `${change > 0 ? "+" : ""}${change}% vs last month`,
    // More spend reads as a warning, less as good news.
    color: change > 0 ? "warning.main" : change < 0 ? "success.main" : "text.secondary",
  };
}

function Figure({
  label,
  value,
  loading,
  note,
}: {
  label: string;
  value: string;
  loading: boolean;
  note?: { label: string; color: string } | null;
}) {
  return (
    <Box flex={1} minWidth={0}>
      <Typography variant="body2" color="text.secondary" noWrap>
        {label}
      </Typography>
      {loading ? (
        <Skeleton variant="text" width={80} height={36} />
      ) : (
        <Typography
          variant="h5"
          fontWeight={700}
          sx={{ fontVariantNumeric: "tabular-nums" }}
        >
          {value}
        </Typography>
      )}
      {note && !loading && (
        <Typography variant="caption" color={note.color} display="block">
          {note.label}
        </Typography>
      )}
    </Box>
  );
}

/**
 * The agent overview's Cost card: the agent's LLM cost this month so far, last month and
 * over the three kept months, linking to the agent's Cost tab.
 */
export function AgentOverviewCostPanel({ orgId, projectId, agentId }: AgentOverviewPanelProps) {
  // The agent as cost names it: names are unique only per project.
  const cost = useEntityCost(orgId, `agent:${projectId}/${agentId}`);
  const href = generatePath(agentNav.costManagement.path, { orgId, projectId, agentId });
  return (
    <Card variant="outlined" sx={{ ...NESTED_CARD_SX, height: "100%" }}>
      <CardContent sx={{ "&:last-child": { pb: 2 } }}>
        <OverviewCardHeader title="Cost" icon={CircleDollarSign} actionHref={href} />
        {cost.error ? (
          <Typography variant="body2" color="text.secondary" mt={1}>
            Couldn&apos;t load cost. Reload the page to try again.
          </Typography>
        ) : (
          <Box
            display="flex"
            flexDirection={{ xs: "column", sm: "row" }}
            gap={{ xs: 1.5, sm: 3 }}
            mt={1}
          >
            <Figure
              label="This month"
              value={formatUsdCents(cost.current)}
              loading={cost.isLoading}
              note={monthOverMonth(cost.current, cost.last)}
            />
            <Figure label="Last month" value={formatUsdCents(cost.last)} loading={cost.isLoading} />
            <Figure
              label="Past 3 months"
              value={formatUsdCents(cost.window)}
              loading={cost.isLoading}
            />
          </Box>
        )}
      </CardContent>
    </Card>
  );
}
