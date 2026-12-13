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

import { useMemo, useState, type ReactNode } from "react";
import { Box, Button, Chip, Stack, Tooltip, Typography } from "@wso2/oxygen-ui";
import { LockOpen, Server, Trash } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useNavigate, useParams } from "react-router-dom";
import { OverflowTooltip } from "./OverflowTooltip";
import {
  useDeleteMCPServer,
  useListMCPServers,
  useReleaseMCPServer,
} from "@agent-management-platform/api-client";
import {
  formatRelativeTime,
  ManagedBadge,
  managedLockReason,
  ResourceListShell,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import { absoluteRouteMap } from "@agent-management-platform/types";
import {
  RESOURCE_ROW_ACTIONS,
  RESOURCE_ROW_ACTIONS_SX,
  RESOURCE_ROW_TIME,
  ResourceTable,
} from "@agent-management-platform/views";
import {
  useFeatureAccess,
  useResourceAccess,
} from "@agent-management-platform/feature-management";

interface MCPServerTableProps {
  /** CTA shown in the empty state; the page owns how a server gets registered. */
  createAction?: ReactNode;
}

export function MCPServerTable({ createAction }: MCPServerTableProps) {
  const navigate = useNavigate();
  const { orgId = "" } = useParams<{ orgId: string }>();
  const [searchValue, setSearchValue] = useState("");
  const { addConfirmation } = useConfirmationDialog();
  const { canWrite } = useResourceAccess("mcp_server");
  // Releasing is gated by the delete permission, which write alone does not imply.
  const canDelete = useFeatureAccess("mcp_server_delete");
  const { data, isLoading, error } = useListMCPServers({ orgName: orgId }, { limit: 100 });
  const { mutate: deleteServer } = useDeleteMCPServer();
  const { mutate: releaseServer } = useReleaseMCPServer();

  const servers = useMemo(() => data?.servers ?? [], [data]);
  const filtered = useMemo(() => {
    const term = searchValue.trim().toLowerCase();
    if (!term) return servers;
    return servers.filter((s) =>
      [s.name, s.id, s.upstream.url].join(" ").toLowerCase().includes(term),
    );
  }, [servers, searchValue]);

  return (
    <ResourceListShell
      resourceName="mcp-servers"
      contentSpacing={1}
      searchValue={searchValue}
      onSearchChange={setSearchValue}
      searchPlaceholder="Search MCP servers"
      error={error}
      isLoading={isLoading}
      isEmpty={!servers.length}
      isSearchEmpty={!filtered.length}
      emptyState={{
        illustration: <Server size={64} />,
        title: "No MCP servers yet",
        description: "Register an MCP server so your agents can use its tools.",
        action: createAction,
      }}
      searchEmptyState={{
        illustration: <Server size={64} />,
        title: "No MCP servers match your search",
        description: "Try a different keyword or clear the search filter.",
      }}
    >
      <ResourceTable>
        <ResourceTable.Head>
          <ResourceTable.Row variant="table">
            <ResourceTable.Cell width="300px">Name</ResourceTable.Cell>
            <ResourceTable.Cell>URL</ResourceTable.Cell>
            <ResourceTable.Cell width="100px">Tools</ResourceTable.Cell>
            <ResourceTable.Cell width="140px" align="right">
              Created
            </ResourceTable.Cell>
          </ResourceTable.Row>
        </ResourceTable.Head>
        <ResourceTable.Body>
          {filtered.map((server) => (
            <ResourceTable.Row
              key={server.id}
              hover
              clickable
              onClick={() =>
                navigate(
                  generatePath(
                    absoluteRouteMap.children.org.children.mcpServers.children.view.path,
                    { orgId, mcpServerId: server.id },
                  ),
                )
              }
              sx={canWrite ? RESOURCE_ROW_ACTIONS_SX : undefined}
            >
              <ResourceTable.Cell>
                <Stack direction="row" alignItems="center" spacing={1}>
                  <ResourceTable.Name name={server.name} />
                  <ManagedBadge managed={server.managed} />
                </Stack>
              </ResourceTable.Cell>
              <ResourceTable.Cell>
                <OverflowTooltip title={server.upstream.url}>
                  <Typography variant="body2" noWrap sx={{ maxWidth: { xs: 200, md: 360, xl: 560 } }}>
                    {server.upstream.url}
                  </Typography>
                </OverflowTooltip>
              </ResourceTable.Cell>
              <ResourceTable.Cell>
                <Chip label={server.tools?.length ?? 0} size="small" variant="outlined" />
              </ResourceTable.Cell>
              <ResourceTable.Cell align="right" onClick={(e) => e.stopPropagation()}>
                <Stack direction="row" alignItems="center" spacing={1} justifyContent="flex-end">
                  {server.createdAt && (
                    <ResourceTable.Time className={RESOURCE_ROW_TIME}>
                      {formatRelativeTime(server.createdAt)}
                    </ResourceTable.Time>
                  )}
                  {canWrite && (
                    <Box className={RESOURCE_ROW_ACTIONS} sx={{ display: "flex", gap: 1 }}>
                      {server.managed && canDelete && (
                        <Button
                          variant="outlined"
                          size="small"
                          startIcon={<LockOpen size={14} />}
                          onClick={() =>
                            addConfirmation({
                              analytics: { entity: "mcp-server", action: "release" },
                              title: "Release MCP Server",
                              description:
                                `${server.managed?.managerDisplayName} stops managing this server and it becomes yours to change or delete. A later import of the same name from ${server.managed?.sourceLabel} is refused.`,
                              confirmButtonText: "Release",
                              confirmButtonIcon: <LockOpen size={16} />,
                              onConfirm: () =>
                                releaseServer({ orgName: orgId, mcpServerId: server.id }),
                            })
                          }
                        >
                          Release
                        </Button>
                      )}
                      <Tooltip title={server.managed ? managedLockReason(server.managed) : ""}>
                        <span>
                          <Button
                            variant="outlined"
                            color="error"
                            size="small"
                            disabled={Boolean(server.managed)}
                            startIcon={<Trash size={14} />}
                            onClick={() =>
                              addConfirmation({
                                analytics: { entity: "mcp-server", action: "delete" },
                                title: "Delete MCP Server",
                                description:
                                  "Are you sure you want to delete this MCP server? A server an MCP proxy fronts can't be deleted.",
                                confirmButtonText: "Delete",
                                confirmButtonColor: "error",
                                confirmButtonIcon: <Trash size={16} />,
                                onConfirm: () =>
                                  deleteServer({ orgName: orgId, mcpServerId: server.id }),
                              })
                            }
                          >
                            Delete
                          </Button>
                        </span>
                      </Tooltip>
                    </Box>
                  )}
                </Stack>
              </ResourceTable.Cell>
            </ResourceTable.Row>
          ))}
        </ResourceTable.Body>
      </ResourceTable>
    </ResourceListShell>
  );
}
