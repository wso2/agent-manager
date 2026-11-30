/**
 * Copyright (c) (2025-2026), Choreo Labs LLC. (https://choreolabs.com).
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

import { useGetAgent } from "@agent-management-platform/api-client";
import { useParams } from "react-router-dom";
import { Box, Skeleton } from "@wso2/oxygen-ui";
import { PageLayout } from "@agent-management-platform/views";
import { ExternalAgentOverview } from "./ExternalAgentOverview";

function AgentOverviewSkeleton() {
  return (
    <Box display="flex" flexDirection="column" gap={4} width="100%">
      <Skeleton variant="rounded" width="100%" height="40vh" />
    </Box>
  );
}

/**
 * An agent's Overview tab. The agent header, breadcrumb and tabs come from the
 * console shell (see AgentFrame in core-ui); the title here is the page's
 * fallback header and the browser tab title.
 */
export function AgentOverview() {
  const { orgId, agentId, projectId } = useParams();
  const { data: agent, isLoading } = useGetAgent({
    orgName: orgId,
    projName: projectId,
    agentName: agentId,
  });

  return (
    <PageLayout
      title={agent?.displayName ?? "Agent"}
      isLoading={isLoading}
      avatar={{ shape: "rounded" }}
    >
      {isLoading ? (
        <AgentOverviewSkeleton />
      ) : (
        <Box display="flex" flexDirection="column" gap={2}>
          {agent?.provisioning?.type === "external" && (
            <ExternalAgentOverview />
          )}
        </Box>
      )}
    </PageLayout>
  );
}
