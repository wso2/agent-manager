/**
 * Copyright (c) (2025-2026), Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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
  ListingCard,
  ListingTable,
  SearchBar,
  Skeleton,
  Stack,
  TablePagination,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import {
  Plus as Add,
  Bot,
  Trash2 as DeleteOutlineOutlined,
  LayoutGrid,
  List as TableIcon,
  User,
} from "@wso2/oxygen-ui-icons-react";
import {
  EntityAvatar,
  displayAgentSubType,
  displayProvisionTypes,
  returnToState,
} from "@agent-management-platform/views";
import {
  generatePath,
  useLocation,
  useNavigate,
  useParams,
  useSearchParams,
} from "react-router-dom";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  useDeleteAgent,
  useListAgentKinds,
  useListAgents,
} from "@agent-management-platform/api-client";
import {
  AgentTypeChips,
  LabelChips,
  ResourceListShell,
  formatRelativeTime,
  getErrorMessage,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";

import { AgentDeletionWarning } from "./AgentDeletionWarning";

const projectRoutes = absoluteRouteMap.children.org.children.projects;
const ROWS_PER_PAGE_OPTIONS = [5, 10, 25];
const CARDS_PER_PAGE_OPTIONS = [12, 24, 48];

/** How the list shows agents. Kept in the URL, so a link opens the same view. */
export type AgentListView = "table" | "cards";
const VIEW_PARAM = "view";

// Fills the width with as many columns as fit, so the grid works both full width
// (Agents page) and beside the project overview's side panel.
const CARD_GRID_TEMPLATE = "repeat(auto-fill, minmax(280px, 1fr))";

/** Timestamp swaps for the Delete button on hover/focus; touch shows both. */
const ROW_HOVER_SX = {
  "& .agent-actions": { display: "none" },
  "&:hover .agent-updated, &:focus-within .agent-updated": { display: "none" },
  "&:hover .agent-actions, &:focus-within .agent-actions": { display: "flex" },
  "@media (hover: none)": {
    "& .agent-updated": { display: "block", mr: 1 },
    "& .agent-actions": { display: "flex" },
  },
} as const;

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

interface ViewToggleProps {
  value: AgentListView;
  onChange: (value: AgentListView) => void;
}

function ViewToggle({ value, onChange }: ViewToggleProps) {
  return (
    <ToggleButtonGroup
      exclusive
      size="small"
      value={value}
      aria-label="View"
      onChange={(_, next: AgentListView | null) => {
        if (next !== null) onChange(next);
      }}
    >
      <Tooltip title="Table">
        <ToggleButton value="table" aria-label="Table view">
          <TableIcon size={16} />
        </ToggleButton>
      </Tooltip>
      <Tooltip title="Cards">
        <ToggleButton value="cards" aria-label="Card view">
          <LayoutGrid size={16} />
        </ToggleButton>
      </Tooltip>
    </ToggleButtonGroup>
  );
}

/** The project's agents: search, a table or card view, and a delete action. */
export interface AgentListProps {
  /** Shows "New agent" beside the search, for pages without a header action. */
  showCreateAction?: boolean;
}

export const AgentList: React.FC<AgentListProps> = ({ showCreateAction = false }) => {
  const [search, setSearch] = useState("");
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(ROWS_PER_PAGE_OPTIONS[0]);
  const [cardsPerPage, setCardsPerPage] = useState(CARDS_PER_PAGE_OPTIONS[0]);
  const [searchParams, setSearchParams] = useSearchParams();
  const view: AgentListView = searchParams.get(VIEW_PARAM) === "cards" ? "cards" : "table";
  const pageSize = view === "cards" ? cardsPerPage : rowsPerPage;
  const pageSizeOptions = view === "cards" ? CARDS_PER_PAGE_OPTIONS : ROWS_PER_PAGE_OPTIONS;
  // Replace, not push: switching views shouldn't fill the back button's history.
  const setView = (next: AgentListView) => {
    setSearchParams(
      (current) => {
        const params = new URLSearchParams(current);
        if (next === "table") params.delete(VIEW_PARAM);
        else params.set(VIEW_PARAM, next);
        return params;
      },
      { replace: true },
    );
    setPage(0);
  };

  const { orgId = "", projectId = "" } = useParams<{
    orgId: string;
    projectId: string;
  }>();
  const navigate = useNavigate();
  const location = useLocation();
  const { data, isLoading, error } = useListAgents({
    orgName: orgId,
    projName: projectId,
  });
  const { mutate: deleteAgent, data: deleteResult, reset: resetDeleteResult } = useDeleteAgent();
  const canCreate = useFeatureAccess("agent_create");
  const canDelete = useFeatureAccess("agent_delete");
  const { data: kindsData } = useListAgentKinds({ orgName: orgId });
  const { addConfirmation } = useConfirmationDialog();

  const kindDisplayNameMap = useMemo(
    () => Object.fromEntries((kindsData?.kinds ?? []).map((k) => [k.name, k.displayName])),
    [kindsData?.kinds],
  );

  const handleAddAgent = useCallback(() => {
    navigate(generatePath(projectRoutes.children.newAgent.path, { orgId, projectId }), {
      state: returnToState(location),
    });
  }, [navigate, orgId, projectId, location]);

  const filteredAgents = useMemo(() => {
    const term = search.toLowerCase();
    return (data?.agents ?? []).filter(
      (agent) =>
        agent.displayName.toLowerCase().includes(term) ||
        agent.name.toLowerCase().includes(term) ||
        // Labels match as `key:value`, so "env:prod" (or a fragment) filters by label.
        Object.entries(agent.labels ?? {}).some(([k, v]) =>
          `${k}:${v}`.toLowerCase().includes(term),
        ),
    );
  }, [data?.agents, search]);

  useEffect(() => {
    setPage(0);
  }, [search]);

  // The listing stays mounted when the route changes project, so a deletion warning from one
  // project must not carry over to another.
  useEffect(() => {
    resetDeleteResult();
  }, [orgId, projectId, resetDeleteResult]);

  // Deleting rows can leave the current page past the end; step back to the last page.
  useEffect(() => {
    const lastPage = Math.max(0, Math.ceil(filteredAgents.length / pageSize) - 1);
    if (page > lastPage) setPage(lastPage);
  }, [filteredAgents.length, pageSize, page]);

  const paginatedAgents = useMemo(
    () => filteredAgents.slice(page * pageSize, (page + 1) * pageSize),
    [filteredAgents, page, pageSize],
  );

  const openAgent = (agent: { name: string; projectName: string }) =>
    navigate(
      generatePath(projectRoutes.children.agents.path, {
        orgId,
        projectId: agent.projectName,
        agentId: agent.name,
      }),
    );

  const confirmDelete = (agentName: string, displayName: string) =>
    addConfirmation({
      analytics: { entity: "agent", action: "delete" },
      title: "Delete Agent?",
      description: `Are you sure you want to delete the agent "${displayName}"? This action cannot be undone.`,
      onConfirm: () => {
        resetDeleteResult();
        deleteAgent({ orgName: orgId, projName: projectId, agentName });
      },
      confirmButtonColor: "error",
      confirmButtonIcon: <DeleteOutlineOutlined size={16} />,
      confirmButtonText: "Delete",
    });

  if (isLoading) return <AgentListSkeleton />;

  return (
    <Stack direction="column" spacing={2}>
      <AgentDeletionWarning warnings={deleteResult?.warnings} onClose={resetDeleteResult} />
      {error ? (
        <Alert severity="error" variant="outlined">
          {getErrorMessage(error)}
        </Alert>
      ) : null}
      {error && !data ? null : (

      <ResourceListShell
        resourceName="agents"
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
            <ViewToggle value={view} onChange={setView} />
            {showCreateAction && canCreate && (
              <Button
                variant="contained"
                color="primary"
                startIcon={<Add size={16} />}
                onClick={handleAddAgent}
              >
                New agent
              </Button>
            )}
          </Stack>
        }
        isEmpty={!data?.agents?.length}
        isSearchEmpty={filteredAgents.length === 0}
        loadingPlaceholder={<AgentListSkeleton />}
        emptyState={{
          illustration: <User size={64} />,
          title: "No agents found",
          description: "Create a new agent to get started",
          action: canCreate ? (
            <Button variant="contained" startIcon={<Add />} onClick={handleAddAgent}>
              New agent
            </Button>
          ) : undefined,
        }}
        searchEmptyState={{
          illustration: <User size={64} />,
          title: "No agents found",
          description: "No agents match your search criteria. Try adjusting your search.",
        }}
      >
        {view === "cards" ? (
          <Box sx={{ display: "grid", gridTemplateColumns: CARD_GRID_TEMPLATE, gap: 2 }}>
            {paginatedAgents.map((agent) => (
              <ListingCard
                key={agent.name}
                title={agent.displayName}
                description={
                  // One row: the agent's type, then as many labels as fit and a "+N".
                  <Box
                    component="span"
                    sx={{ display: "flex", alignItems: "center", gap: 0.5, minWidth: 0 }}
                  >
                    <AgentTypeChips
                      provisioning={agent.provisioning}
                      agentType={agent.agentType}
                      kindName={agent.kindName}
                      kindDisplayName={
                        agent.kindName ? kindDisplayNameMap[agent.kindName] : undefined
                      }
                    />
                    {/* Inside the card's button, so the "+N" can't be its own tab stop. */}
                    <LabelChips labels={agent.labels} insideControl />
                  </Box>
                }
                icon={<Bot size={20} />}
                updatedLabel="Created"
                updatedTime={formatRelativeTime(agent.createdAt, { fallback: "-" })}
                updatedDateTime={agent.createdAt}
                onClick={() => openAgent(agent)}
                actions={
                  canDelete ? (
                    <Button
                      variant="outlined"
                      color="error"
                      size="small"
                      startIcon={<DeleteOutlineOutlined size={14} />}
                      onClick={(e) => {
                        e.stopPropagation();
                        confirmDelete(agent.name, agent.displayName);
                      }}
                    >
                      Delete
                    </Button>
                  ) : undefined
                }
              />
            ))}
          </Box>
        ) : (
        // The table keeps its columns readable and scrolls sideways on narrow screens.
        <Box sx={{ overflowX: "auto" }}>
        <Box sx={{ minWidth: 760 }}>
          <ListingTable variant="card">
            <ListingTable.Head>
              <ListingTable.Row>
                <ListingTable.Cell>Name</ListingTable.Cell>
                <ListingTable.Cell>Runtime</ListingTable.Cell>
                <ListingTable.Cell>Interface</ListingTable.Cell>
                <ListingTable.Cell>Labels</ListingTable.Cell>
                <ListingTable.Cell align="right">Created</ListingTable.Cell>
              </ListingTable.Row>
            </ListingTable.Head>
            <ListingTable.Body>
              {paginatedAgents.map((agent) => (
                <ListingTable.Row
                  key={agent.name}
                  variant="card"
                  hover
                  clickable
                  sx={canDelete ? ROW_HOVER_SX : undefined}
                  onClick={() => openAgent(agent)}
                >
                  <ListingTable.Cell>
                    <Stack direction="row" alignItems="center" spacing={2} sx={{ minWidth: 0 }}>
                      <EntityAvatar
                        name={agent.displayName}
                        color="primary.main"
                        shape="circular"
                        size={32}
                        sx={{ flexShrink: 0 }}
                      />
                      <Typography variant="body1" noWrap>
                        {agent.displayName}
                      </Typography>
                    </Stack>
                  </ListingTable.Cell>
                  <ListingTable.Cell>
                    <Typography variant="body2" noWrap>
                      {displayProvisionTypes(agent.provisioning?.type)}
                    </Typography>
                    {agent.kindName && (
                      <Typography variant="caption" color="text.secondary" noWrap>
                        Kind: {kindDisplayNameMap[agent.kindName] ?? agent.kindName}
                      </Typography>
                    )}
                  </ListingTable.Cell>
                  <ListingTable.Cell>
                    {displayAgentSubType(agent.agentType?.subType) ? (
                      <Typography variant="body2" noWrap>
                        {displayAgentSubType(agent.agentType?.subType)}
                      </Typography>
                    ) : (
                      <Typography variant="body2" color="text.secondary">
                        -
                      </Typography>
                    )}
                  </ListingTable.Cell>
                  <ListingTable.Cell>
                    {/* A fixed width, so LabelChips can measure how many chips fit. */}
                    <Box sx={{ display: "flex", width: { xs: 160, md: 240 } }}>
                      {Object.keys(agent.labels ?? {}).length ? (
                        <LabelChips labels={agent.labels} />
                      ) : (
                        <Typography variant="body2" color="text.secondary">
                          -
                        </Typography>
                      )}
                    </Box>
                  </ListingTable.Cell>
                  <ListingTable.Cell align="right">
                    <Stack
                      direction="row"
                      alignItems="center"
                      justifyContent="flex-end"
                      sx={{ minWidth: 150 }}
                    >
                      <Typography
                        className="agent-updated"
                        variant="body2"
                        color="text.secondary"
                        noWrap
                      >
                        {formatRelativeTime(agent.createdAt, { fallback: "-" })}
                      </Typography>
                      {canDelete && (
                        <Box className="agent-actions">
                          <Button
                            variant="outlined"
                            color="error"
                            size="small"
                            startIcon={<DeleteOutlineOutlined size={14} />}
                            onClick={(e) => {
                              e.stopPropagation();
                              confirmDelete(agent.name, agent.displayName);
                            }}
                          >
                            Delete
                          </Button>
                        </Box>
                      )}
                    </Stack>
                  </ListingTable.Cell>
                </ListingTable.Row>
              ))}
            </ListingTable.Body>
          </ListingTable>
        </Box>
        </Box>
        )}
        {filteredAgents.length > pageSizeOptions[0] && (
          <TablePagination
            rowsPerPageOptions={pageSizeOptions}
            labelRowsPerPage={view === "cards" ? "Cards per page:" : "Rows per page:"}
            component="div"
            count={filteredAgents.length}
            rowsPerPage={pageSize}
            page={page}
            onPageChange={(_, newPage) => setPage(newPage)}
            onRowsPerPageChange={(e) => {
              const size = parseInt(e.target.value, 10);
              if (view === "cards") setCardsPerPage(size);
              else setRowsPerPage(size);
              setPage(0);
            }}
          />
        )}
      </ResourceListShell>
      )}
    </Stack>
  );
};

export default AgentList;
