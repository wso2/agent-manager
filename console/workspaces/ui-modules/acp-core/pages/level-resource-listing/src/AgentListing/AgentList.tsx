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

import React, { useCallback, useEffect, useMemo, useState } from "react";
import {
  Alert,
  Box,
  Button,
  Link,
  Menu,
  MenuItem,
  SearchBar,
  Skeleton,
  Stack,
  TablePagination,
} from "@wso2/oxygen-ui";
import {
  Plus as Add,
  Trash2 as DeleteOutlineOutlined,
  User,
} from "@wso2/oxygen-ui-icons-react";
import {
  RESOURCE_ROW_ACTIONS,
  RESOURCE_ROW_ACTIONS_SX,
  RESOURCE_ROW_TIME,
  ResourceTable,
  displayAgentSubType,
  displayProvisionTypes,
  returnToState,
} from "@agent-management-platform/views";
import {
  Link as RouterLink,
  generatePath,
  useLocation,
  useNavigate,
  useParams,
} from "react-router-dom";
import { absoluteRouteMap } from "@agent-management-platform/types";
import {
  useFeatureAccess,
  useResourceAccess,
} from "@agent-management-platform/feature-management";
import {
  useDeleteAgent,
  useListAgents,
  useListAllAgents,
  useListAllProjects,
} from "@agent-management-platform/api-client";
import {
  ResourceListShell,
  formatRelativeTime,
  getErrorMessage,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";

const projectRoutes = absoluteRouteMap.children.org.children.projects;
const ROWS_PER_PAGE_OPTIONS = [5, 10, 25];


function AgentListSkeleton() {
  return (
    <Stack direction="column" spacing={2}>
      <Skeleton variant="rounded" width="100%" height={40} />
      <Skeleton variant="rounded" width="100%" height={48} />
      {Array.from({ length: 5 }).map((_, index) => (
        <Skeleton key={index} variant="rounded" width="100%" height={64} />
      ))}
    </Stack>
  );
}

/**
 * Agents with search and a delete action: the project's, or, outside a project, every
 * project's with a Project column that opens that project's agents.
 */
export interface AgentListProps {
  /** Shows "New agent" beside the search, for pages without a header action. */
  showCreateAction?: boolean;
}

export const AgentList: React.FC<AgentListProps> = ({ showCreateAction = false }) => {
  const [search, setSearch] = useState("");
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(ROWS_PER_PAGE_OPTIONS[0]);

  const { orgId = "", projectId = "" } = useParams<{
    orgId: string;
    projectId: string;
  }>();
  const navigate = useNavigate();
  const location = useLocation();
  // No project in the URL: the org-level page, listing every project's agents.
  const allProjects = !projectId;
  const projectAgents = useListAgents({ orgName: orgId, projName: projectId });
  const orgAgents = useListAllAgents({ orgName: allProjects ? orgId : "" });
  const { data, isLoading, error } = allProjects ? orgAgents : projectAgents;
  // Project display names for the Project column; the handle stands in until they load.
  const { data: projectList, error: projectsError } = useListAllProjects({
    orgName: allProjects ? orgId : "",
  });
  const projectNames = useMemo(
    () =>
      new Map(
        (projectList?.list ?? []).map((p) => [
          p.metadata.name,
          p.spec.displayName || p.metadata.name,
        ]),
      ),
    [projectList],
  );
  const projectLabel = useCallback(
    (name: string) => projectNames.get(name) ?? name,
    [projectNames],
  );
  const { mutate: deleteAgent } = useDeleteAgent();
  const canCreate = useFeatureAccess("agent_create");
  const canDelete = useFeatureAccess("agent_delete");
  const { canWrite: canCreateProject } = useResourceAccess("project");
  // An org with no projects has nowhere to put an agent yet: offer to create a project.
  const noProjects = allProjects && projectList !== undefined && !projectList.list?.length;
  // A failed projects lookup is not "no projects": with no agents to show, the page
  // can't tell which empty state applies, so it shows the error instead.
  const projectsUnknown = allProjects && projectList === undefined && !!projectsError;
  const [projectMenuAnchor, setProjectMenuAnchor] = useState<HTMLElement | null>(null);
  const { addConfirmation } = useConfirmationDialog();

  const handleCreateProject = useCallback(() => {
    navigate(generatePath(absoluteRouteMap.children.org.children.newProject.path, { orgId }), {
      state: returnToState(location),
    });
  }, [navigate, orgId, location]);

  // Outside a project, the project is picked first (the org-level empty state's menu).
  const handleAddAgent = useCallback(
    (projName: string = projectId) => {
      navigate(generatePath(projectRoutes.children.newAgent.path, { orgId, projectId: projName }), {
        state: returnToState(location),
      });
    },
    [navigate, orgId, projectId, location],
  );

  const filteredAgents = useMemo(() => {
    const term = search.toLowerCase();
    return (data?.agents ?? []).filter(
      (agent) =>
        agent.displayName.toLowerCase().includes(term) ||
        agent.name.toLowerCase().includes(term) ||
        (allProjects && projectLabel(agent.projectName).toLowerCase().includes(term)) ||
        // Labels match as `key:value`, so "env:prod" (or a fragment) filters by label.
        Object.entries(agent.labels ?? {}).some(([k, v]) =>
          `${k}:${v}`.toLowerCase().includes(term),
        ),
    );
  }, [data?.agents, search, allProjects, projectLabel]);

  useEffect(() => {
    setPage(0);
  }, [search]);

  // Deleting rows can leave the current page past the end; step back to the last page.
  useEffect(() => {
    const lastPage = Math.max(0, Math.ceil(filteredAgents.length / rowsPerPage) - 1);
    if (page > lastPage) setPage(lastPage);
  }, [filteredAgents.length, rowsPerPage, page]);

  const paginatedAgents = useMemo(
    () => filteredAgents.slice(page * rowsPerPage, (page + 1) * rowsPerPage),
    [filteredAgents, page, rowsPerPage],
  );

  const confirmDelete = (projName: string, agentName: string, displayName: string) =>
    addConfirmation({
      analytics: { entity: "agent", action: "delete" },
      title: "Delete Agent?",
      description: `Are you sure you want to delete the agent "${displayName}"? This action cannot be undone.`,
      onConfirm: () =>
        deleteAgent({ orgName: orgId, projName, agentName }),
      confirmButtonColor: "error",
      confirmButtonIcon: <DeleteOutlineOutlined size={16} />,
      confirmButtonText: "Delete",
    });

  if (isLoading) return <AgentListSkeleton />;

  return (
    <Stack direction="column" spacing={2}>
      {error ? (
        <Alert severity="error" variant="outlined">
          {getErrorMessage(error)}
        </Alert>
      ) : null}
      {!error && !data?.agents?.length && projectsUnknown ? (
        <Alert severity="error" variant="outlined">
          {getErrorMessage(projectsError)}
        </Alert>
      ) : null}
      {(error && !data) || (!data?.agents?.length && projectsUnknown) ? null : (

      <ResourceListShell
        resourceName="agents"
        contentSpacing={1}
        searchValue={search}
        onSearchChange={setSearch}
        toolbar={
          <Stack direction="row" alignItems="center" spacing={1}>
            <SearchBar
              placeholder="Search agents"
              size="small"
              width="standard"
              onChange={(e: React.ChangeEvent<HTMLInputElement>) =>
                setSearch(e.target.value)
              }
              value={search}
              disabled={!data?.agents?.length}
            />
            <Box flexGrow={1} />
            {showCreateAction && canCreate && !allProjects && (
              <Button
                variant="contained"
                color="primary"
                size="small"
                startIcon={<Add size={16} />}
                onClick={() => handleAddAgent()}
              >
                New agent
              </Button>
            )}
          </Stack>
        }
        isEmpty={!data?.agents?.length}
        isSearchEmpty={filteredAgents.length === 0}
        loadingPlaceholder={<AgentListSkeleton />}
        emptyState={
          noProjects
            ? {
              illustration: <User size={64} />,
              title: "No projects yet",
              description: "Agents live in a project. Create one to add your first agent.",
              action: canCreateProject ? (
                <Button variant="contained" startIcon={<Add />} onClick={handleCreateProject}>
                  Create a project
                </Button>
              ) : undefined,
            }
            : {
              illustration: <User size={64} />,
              title: "No agents found",
              description: allProjects
                ? "Agents live in a project. Pick one to create the first."
                : "Create a new agent to get started",
              action: !canCreate ? undefined : allProjects ? (
                <>
                  <Button
                    variant="contained"
                    startIcon={<Add />}
                    aria-haspopup="menu"
                    // The menu lists the projects, so it waits for them.
                    disabled={!projectList}
                    onClick={(e) => setProjectMenuAnchor(e.currentTarget)}
                  >
                    New agent
                  </Button>
                  <Menu
                    anchorEl={projectMenuAnchor}
                    open={!!projectMenuAnchor}
                    onClose={() => setProjectMenuAnchor(null)}
                  >
                    {(projectList?.list ?? []).map((p) => (
                      <MenuItem
                        key={p.metadata.name}
                        onClick={() => {
                          setProjectMenuAnchor(null);
                          handleAddAgent(p.metadata.name);
                        }}
                      >
                        {p.spec.displayName || p.metadata.name}
                      </MenuItem>
                    ))}
                  </Menu>
                </>
              ) : (
                <Button variant="contained" startIcon={<Add />} onClick={() => handleAddAgent()}>
                  New agent
                </Button>
              ),
            }
        }
        searchEmptyState={{
          illustration: <User size={64} />,
          title: "No agents found",
          description: "No agents match your search criteria. Try adjusting your search.",
        }}
      >
        <Box>
          <ResourceTable>
            <ResourceTable.Head>
              <ResourceTable.Row variant="table">
                <ResourceTable.Cell>Name</ResourceTable.Cell>
                {allProjects && <ResourceTable.Cell>Project</ResourceTable.Cell>}
                <ResourceTable.Cell>Type</ResourceTable.Cell>
                <ResourceTable.Cell align="right">Created</ResourceTable.Cell>
              </ResourceTable.Row>
            </ResourceTable.Head>
            <ResourceTable.Body>
              {paginatedAgents.map((agent) => (
                <ResourceTable.Row
                  // Names are unique only within a project.
                  key={`${agent.projectName}/${agent.name}`}
                  hover
                  clickable
                  sx={canDelete ? RESOURCE_ROW_ACTIONS_SX : undefined}
                  onClick={() =>
                    navigate(
                      generatePath(projectRoutes.children.agents.path, {
                        orgId,
                        projectId: agent.projectName,
                        agentId: agent.name,
                      }),
                      // The agent page's first breadcrumb leads back here.
                      { state: returnToState(location) },
                    )
                  }
                >
                  <ResourceTable.Cell>
                    <ResourceTable.Name name={agent.displayName} />
                  </ResourceTable.Cell>
                  {allProjects && (
                    <ResourceTable.Cell>
                      <Link
                        component={RouterLink}
                        to={generatePath(projectRoutes.children.agentListing.path, {
                          orgId,
                          projectId: agent.projectName,
                        })}
                        underline="hover"
                        variant="body2"
                        // The row opens the agent; this opens its project's agents.
                        onClick={(e: React.MouseEvent) => e.stopPropagation()}
                      >
                        {projectLabel(agent.projectName)}
                      </Link>
                    </ResourceTable.Cell>
                  )}
                  <ResourceTable.Cell>
                    <ResourceTable.Text>
                      {[
                        displayProvisionTypes(agent.provisioning?.type),
                        displayAgentSubType(agent.agentType?.subType),
                      ]
                        .filter(Boolean)
                        .join(" · ")}
                    </ResourceTable.Text>
                  </ResourceTable.Cell>
                  <ResourceTable.Cell align="right">
                    <Stack
                      direction="row"
                      alignItems="center"
                      justifyContent="flex-end"
                      sx={{ minWidth: 150 }}
                    >
                      <ResourceTable.Time className={RESOURCE_ROW_TIME}>
                        {formatRelativeTime(agent.createdAt, { fallback: "—" })}
                      </ResourceTable.Time>
                      {canDelete && (
                        <Box className={RESOURCE_ROW_ACTIONS}>
                          <Button
                            variant="outlined"
                            color="error"
                            size="small"
                            startIcon={<DeleteOutlineOutlined size={14} />}
                            onClick={(e) => {
                              e.stopPropagation();
                              confirmDelete(agent.projectName, agent.name, agent.displayName);
                            }}
                          >
                            Delete
                          </Button>
                        </Box>
                      )}
                    </Stack>
                  </ResourceTable.Cell>
                </ResourceTable.Row>
              ))}
            </ResourceTable.Body>
          </ResourceTable>
          {filteredAgents.length > ROWS_PER_PAGE_OPTIONS[0] && (
            <TablePagination
              rowsPerPageOptions={ROWS_PER_PAGE_OPTIONS}
              component="div"
              count={filteredAgents.length}
              rowsPerPage={rowsPerPage}
              page={page}
              onPageChange={(_, newPage) => setPage(newPage)}
              onRowsPerPageChange={(e) => {
                setRowsPerPage(parseInt(e.target.value, 10));
                setPage(0);
              }}
            />
          )}
        </Box>
      </ResourceListShell>
      )}
    </Stack>
  );
};

export default AgentList;
