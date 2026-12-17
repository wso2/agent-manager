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

import { Box, Chip, Skeleton, Typography } from "@wso2/oxygen-ui";
import { IdCard } from "@wso2/oxygen-ui-icons-react";
import { generatePath } from "react-router-dom";
import {
  useIdentityProviderFeatures,
  useResourceAccess,
} from "@agent-management-platform/feature-management";
import {
  useGetAgent,
  useListIdentityProviders,
} from "@agent-management-platform/api-client";
import {
  OverviewCardHeader,
  OverviewCardLoading,
  OverviewEmptyState,
  type AgentOverviewPanelProps,
} from "@agent-management-platform/shared-component";
import { absoluteRouteMap } from "@agent-management-platform/types";

const agentIdRoute =
  absoluteRouteMap.children.org.children.projects.children.agents.children.agentId;

/**
 * The agent overview's Agent ID section, for an agent whose identity the core owns (see
 * useCoreAgentIdentity): the trusted identity provider that issues its tokens, marked
 * "Externally managed", or that none is configured yet, with a way to configure it for
 * those who may edit the agent. A section of the overview's side card, so it draws no
 * card of its own.
 */
export function AgentIdOverviewPanel({ orgId, projectId, agentId }: AgentOverviewPanelProps) {
  const { data: agent, isLoading } = useGetAgent({
    orgName: orgId,
    projName: projectId,
    agentName: agentId,
  });
  const { canView: canReadProviders } = useIdentityProviderFeatures();
  const issuer = agent?.identity?.issuer;
  const { data: providers, isLoading: isLoadingProviders } = useListIdentityProviders(
    { orgName: orgId },
    { enabled: canReadProviders && !!issuer, silent: true },
  );
  const providerName =
    (canReadProviders &&
      providers?.list.find((provider) => provider.issuer === issuer)?.displayName) ||
    "Trusted identity provider";
  const { canWrite } = useResourceAccess("agent");
  const routeParams = { orgId, projectId, agentId };
  const href = generatePath(agentIdRoute.path, routeParams);
  const editHref = generatePath(agentIdRoute.children.edit.path, routeParams);
  // Not set up, a user who may edit gets the empty state's Configure, not the header's View.
  const configurable = !isLoading && !issuer && canWrite;

  return (
    <Box>
      <OverviewCardHeader
        title="Agent ID"
        icon={IdCard}
        actionHref={isLoading || configurable ? undefined : href}
      />
      {isLoading ? (
        <OverviewCardLoading label="Loading Agent ID" />
      ) : issuer ? (
        <>
          <Typography variant="body2" color="text.secondary" mt={0.5}>
            Identity provider
          </Typography>
          <Box display="flex" alignItems="center" gap={1} flexWrap="wrap" mt={0.25}>
            {isLoadingProviders ? (
              <Skeleton variant="text" width={120} height={24} />
            ) : (
              <Typography variant="body1" fontWeight={500} noWrap title={issuer}>
                {providerName}
              </Typography>
            )}
            <Chip size="small" variant="outlined" label="Externally managed" />
          </Box>
        </>
      ) : (
        <OverviewEmptyState
          title="No external identity configured"
          description="Set the trusted provider and token claims that identify this agent."
          action={
            configurable ? { label: "Configure Agent ID", href: editHref } : undefined
          }
        />
      )}
    </Box>
  );
}
