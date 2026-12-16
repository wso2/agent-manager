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
import { Button, Stack, Typography } from "@wso2/oxygen-ui";
import { Plus as Add } from "@wso2/oxygen-ui-icons-react";
import {
  EmptyStateAnimation,
  PageLayout,
  returnToState,
  SecondaryText,
} from "@agent-management-platform/views";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { generatePath, useLocation, useNavigate, useParams } from "react-router-dom";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { useListAgents } from "@agent-management-platform/api-client";
import { AgentList } from "./AgentList";

export const AgentListing: React.FC = () => {
  const { orgId = "", projectId = "" } = useParams<{
    orgId: string;
    projectId: string;
  }>();
  const navigate = useNavigate();
  const location = useLocation();
  const canCreate = useFeatureAccess("agent_create");
  // The empty state carries its own create button, so the header one waits for data.
  // Outside a project (every project's agents) there is no project to create in.
  const { data, isLoading, error } = useListAgents({ orgName: orgId, projName: projectId });
  const hasAgents = !!projectId && (data?.agents?.length ?? 0) > 0;
  // A project with no agents gets a page-wide invitation instead of an empty table.
  const isEmpty = !!projectId && !isLoading && !error && !!data && !hasAgents;
  const openNewAgent = () =>
    navigate(
      generatePath(absoluteRouteMap.children.org.children.projects.children.newAgent.path, {
        orgId,
        projectId,
      }),
      { state: returnToState(location) },
    );

  return (
    <PageLayout
      title="Agents"
      description={
        projectId
          ? "Register, trace, and govern the agents in this project."
          : "Trace and govern the agents in every project of this organization."
      }
      avatar={null}
      actions={
        hasAgents && canCreate && (
        <Button
          variant="contained"
          color="primary"
          startIcon={<Add size={16} />}
          onClick={openNewAgent}
        >
          New agent
        </Button>
        )
      }
    >
      {isEmpty ? (
        <Stack alignItems="center" spacing={2} sx={{ pt: { xs: 2, md: 4 }, pb: 6 }}>
          <EmptyStateAnimation kind="agent" scale={0.8} />
          <Stack alignItems="center" spacing={1} sx={{ maxWidth: 560, textAlign: "center" }}>
            <Typography variant="h5" component="h2" fontWeight={600}>
              Create your first agent
            </Typography>
            <SecondaryText>
              Agents call models and MCP tools on your behalf. Register one to trace every run
              and govern what it can access.
            </SecondaryText>
          </Stack>
          {canCreate && (
            <Button
              variant="contained"
              size="small"
              startIcon={<Add size={16} />}
              onClick={openNewAgent}
              sx={{ mt: 1 }}
            >
              New agent
            </Button>
          )}
        </Stack>
      ) : (
        <AgentList />
      )}
    </PageLayout>
  );
};

export default AgentListing;
