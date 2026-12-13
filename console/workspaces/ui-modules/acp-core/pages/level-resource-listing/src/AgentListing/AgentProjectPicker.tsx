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

import { useState } from "react";
import { generatePath, useLocation, useNavigate, useParams } from "react-router-dom";
import { Alert, Box, Button, Card, MenuItem, Skeleton, Stack, Typography } from "@wso2/oxygen-ui";
import { Box as ProjectIcon, Plus } from "@wso2/oxygen-ui-icons-react";
import { useListAllProjects } from "@agent-management-platform/api-client";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { getErrorMessage } from "@agent-management-platform/shared-component";
import { absoluteRouteMap } from "@agent-management-platform/types";
import {
  NoDataFound,
  PageLayout,
  SecondaryText,
  TextInput,
  returnToState,
} from "@agent-management-platform/views";

const orgRoutes = absoluteRouteMap.children.org.children;

/**
 * The Agents page outside a project. Agents live in a project, so it asks which one
 * and then opens that project's agents.
 */
export function AgentProjectPicker() {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  const location = useLocation();
  // Every project, not just the first page: the picker must offer all of them.
  const { data, isLoading, error } = useListAllProjects({ orgName: orgId });
  const { canWrite: canCreateProject } = useResourceAccess("project");
  const projects = data?.list ?? [];
  const [choice, setChoice] = useState<string>();
  // A choice made in another organization (the page stays mounted when switching) is
  // dropped rather than opening a project this one doesn't have.
  const projectId =
    (choice && projects.some((p) => p.metadata.name === choice) ? choice : undefined) ??
    projects[0]?.metadata.name;

  const openAgents = () => {
    if (!projectId) return;
    navigate(
      generatePath(orgRoutes.projects.children.agentListing.path, { orgId, projectId }),
    );
  };
  const createProject = () =>
    navigate(generatePath(orgRoutes.newProject.path, { orgId }), {
      state: returnToState(location),
    });

  let body: React.ReactNode;
  if (isLoading) {
    body = <Skeleton variant="rounded" height={160} />;
  } else if (error) {
    body = (
      <Alert severity="error" variant="outlined">
        {getErrorMessage(error)}
      </Alert>
    );
  } else if (projects.length === 0) {
    body = (
      <NoDataFound
        iconElement={ProjectIcon}
        message="No projects yet"
        subtitle="Agents live in a project. Create one to add your first agent."
        action={
          canCreateProject ? (
            <Button variant="contained" startIcon={<Plus size={16} />} onClick={createProject}>
              Create a project
            </Button>
          ) : undefined
        }
      />
    );
  } else {
    body = (
      <Card variant="outlined" sx={{ p: { xs: 2, md: 3 } }}>
        <Typography variant="h6" component="h2" fontWeight={600}>
          Agents live in a project.
        </Typography>
        <SecondaryText variant="body1">
          Select a project to see and manage its agents.
        </SecondaryText>
        <Stack
          direction={{ xs: "column", sm: "row" }}
          spacing={2}
          alignItems={{ xs: "stretch", sm: "flex-end" }}
          sx={{ mt: 3 }}
        >
          <Box sx={{ flex: 1, maxWidth: { sm: 560 } }}>
            <TextInput
              select
              label="Project"
              // The select's own name: its label doesn't reach MUI's combobox.
              slotProps={{ select: { inputProps: { "aria-label": "Project" } } }}
              value={projectId ?? ""}
              onChange={(event) => setChoice(event.target.value)}
            >
              {projects.map((project) => (
                <MenuItem key={project.metadata.name} value={project.metadata.name}>
                  {project.spec.displayName || project.metadata.name}
                </MenuItem>
              ))}
            </TextInput>
          </Box>
          <Button
            variant="contained"
            onClick={openAgents}
            disabled={!projectId}
            sx={{ height: 40, flexShrink: 0 }}
          >
            Go to agents
          </Button>
        </Stack>
      </Card>
    );
  }

  return (
    <PageLayout title="Agents" avatar={null}>
      {body}
    </PageLayout>
  );
}

export default AgentProjectPicker;
