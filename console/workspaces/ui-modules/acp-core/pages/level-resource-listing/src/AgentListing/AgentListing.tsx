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

import React from "react";
import { Button } from "@wso2/oxygen-ui";
import { Plus as Add } from "@wso2/oxygen-ui-icons-react";
import { PageLayout } from "@agent-management-platform/views";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { generatePath, useNavigate, useParams } from "react-router-dom";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { useListAgents } from "@agent-management-platform/api-client";
import { AgentList } from "./AgentList";

export const AgentListing: React.FC = () => {
  const { orgId = "", projectId = "" } = useParams<{
    orgId: string;
    projectId: string;
  }>();
  const navigate = useNavigate();
  const canCreate = useFeatureAccess("agent_create");
  // The empty state carries its own create button, so the header one waits for data.
  const { data } = useListAgents({ orgName: orgId, projName: projectId });
  const hasAgents = (data?.agents?.length ?? 0) > 0;

  return (
    <PageLayout
      title="Agents"
      avatar={null}
      actions={
        hasAgents && canCreate && (
        <Button
          variant="contained"
          color="primary"
          size="small"
          startIcon={<Add size={16} />}
          onClick={() =>
            navigate(
              generatePath(
                absoluteRouteMap.children.org.children.projects.children.newAgent.path,
                { orgId, projectId },
              ),
            )
          }
        >
          New agent
        </Button>
        )
      }
    >
      <AgentList />
    </PageLayout>
  );
};

export default AgentListing;
