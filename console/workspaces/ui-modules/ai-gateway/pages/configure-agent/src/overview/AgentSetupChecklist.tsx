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

import type { ReactNode } from "react";
import { Link, useLocation } from "react-router-dom";
import { Box, Button, Card, Divider, Stack, Typography } from "@wso2/oxygen-ui";
import { Cpu, Network, Wrench } from "@wso2/oxygen-ui-icons-react";
import {
  buildConfigureTabHref,
  returnToState,
  SecondaryText,
} from "@agent-management-platform/views";
import {
  NESTED_CARD_SX,
  useAgentOverviewActions,
  useAgentSetupState,
} from "@agent-management-platform/shared-component";
import { buildAddLLMProviderHref } from "./configureTabLink";

interface AgentSetupChecklistProps {
  orgId: string;
  projectId: string;
  agentId: string;
  envId: string;
  external?: boolean;
}

interface StepProps {
  icon: ReactNode;
  title: string;
  optional?: boolean;
  description: string;
  actionLabel: string;
  href: string;
  primary?: boolean;
  /** The last row sits flush with the card's bottom padding, as the title does at the top. */
  last?: boolean;
}

function SetupStep({
  icon, title, optional, description, actionLabel, href, primary, last,
}: StepProps) {
  const location = useLocation();
  return (
    <Stack direction="row" alignItems="center" spacing={2} sx={{ pt: 2, pb: last ? 0 : 2 }}>
      <Box
        aria-hidden="true"
        sx={{
          width: 40,
          height: 40,
          flexShrink: 0,
          borderRadius: "50%",
          border: "1px dashed",
          borderColor: "divider",
          color: "text.secondary",
          display: "flex",
          alignItems: "center",
          justifyContent: "center",
        }}
      >
        {icon}
      </Box>
      <Box sx={{ flex: 1, minWidth: 0 }}>
        <Stack direction="row" spacing={1} alignItems="baseline">
          <Typography variant="subtitle1">{title}</Typography>
          {optional && <SecondaryText variant="caption">Optional</SecondaryText>}
        </Stack>
        <SecondaryText>{description}</SecondaryText>
      </Box>
      <Button
        component={Link}
        to={href}
        // Create pages return to the overview they were opened from.
        state={returnToState(location)}
        variant={primary ? "contained" : "outlined"}
        sx={{ borderRadius: 999, flexShrink: 0 }}
      >
        {actionLabel}
      </Button>
    </Stack>
  );
}

/**
 * First-run prompt on an agent's overview: shown while the agent has no LLM
 * configuration, no MCP server and no A2A agent card, and gone once any of them
 * is added (the other overview sections then show how the agent is connected).
 * Counts are agent-wide, not per environment.
 */
export function AgentSetupChecklist({
  orgId, projectId, agentId, envId, external,
}: AgentSetupChecklistProps) {
  const { status, isA2A } = useAgentSetupState(orgId, projectId, agentId, envId);
  // Buttons other modules add, such as observability's "Configure instrumentation".
  const actions = useAgentOverviewActions({
    orgId, projectId, agentId, envId, external, variant: "text",
  });
  if (status !== "needed") {
    return null;
  }

  return (
    // A card of its own, like the cards around it on the overview.
    <Card variant="outlined" sx={{ ...NESTED_CARD_SX, px: 2.5, py: 2 }}>
      <Stack
        direction="row"
        alignItems="flex-start"
        justifyContent="space-between"
        spacing={2}
        sx={{ pb: 2 }}
      >
        <Box>
          <Typography variant="h5" component="h2">
            Set up your agent
          </Typography>
          <SecondaryText>
            Once these are added, this page shows how the agent is connected.
          </SecondaryText>
        </Box>
        {actions}
      </Stack>
      <Divider />
      <SetupStep
        icon={<Cpu size={18} />}
        title="Add an LLM configuration"
        description="Connect a model provider such as OpenAI."
        actionLabel="Add LLM"
        href={buildAddLLMProviderHref(orgId, projectId, agentId)}
        primary
      />
      <Divider />
      <SetupStep
        icon={<Wrench size={18} />}
        title="Add tools"
        optional
        description="Connect MCP servers the agent can call."
        actionLabel="Add MCP server"
        href={buildConfigureTabHref(orgId, projectId, agentId, "tools")}
        last={!isA2A}
      />
      {isA2A && (
        <>
          <Divider />
          <SetupStep
            icon={<Network size={18} />}
            title="Configure A2A interfaces"
            description="Set the endpoints and skills other agents use to reach this agent."
            actionLabel="Open A2A"
            href={buildConfigureTabHref(orgId, projectId, agentId, "a2a", envId)}
            last
          />
        </>
      )}
    </Card>
  );
}
