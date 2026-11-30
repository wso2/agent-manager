/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs LLC licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License. You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied. See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { useMemo, useState, type ReactNode } from "react";
import { Box, Button, Stack, Tooltip } from "@wso2/oxygen-ui";
import { Plus, Trash } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useNavigate, useParams } from "react-router-dom";
import { useDeleteMCPProxy, useListMCPProxies } from "@agent-management-platform/api-client";
import {
  formatRelativeTime,
  ResourceListShell,
  useConfirmationDialog,
  MCPLogo,
} from "@agent-management-platform/shared-component";
import {
  absoluteRouteMap,
  type MCPProxyListItem,
} from "@agent-management-platform/types";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import {
  DiscoveredChip,
  RESOURCE_ROW_ACTIONS,
  RESOURCE_ROW_ACTIONS_SX,
  RESOURCE_ROW_TIME,
  ResourceTable,
} from "@agent-management-platform/views";
import { discoveredNotice } from "../utils/discoveredNotice";

interface MCPProxyTableProps {
  /** CTA shown in the empty state; the page owns how a server gets registered. */
  createAction?: ReactNode;
}

export function MCPProxyTable({ createAction }: MCPProxyTableProps) {
  const { orgId } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  const [searchValue, setSearchValue] = useState("");
  const { data, isLoading, error } = useListMCPProxies({ orgName: orgId });
  const { mutate: deleteMCPProxy } = useDeleteMCPProxy();
  const { addConfirmation } = useConfirmationDialog();
  const { canWrite } = useResourceAccess("mcp_server");

  const proxies = useMemo(() => data?.list ?? [], [data]);
  const filteredProxies = useMemo(() => {
    const term = searchValue.trim().toLowerCase();
    if (!term) return proxies;
    return proxies.filter((proxy: MCPProxyListItem) =>
      [
        proxy.name,
        proxy.id,
        proxy.version,
        proxy.context,
        proxy.description,
      ]
        .filter(Boolean)
        .join(" ")
        .toLowerCase()
        .includes(term),
    );
  }, [proxies, searchValue]);

  return (
    <ResourceListShell
      resourceName="mcp-proxies"
      contentSpacing={1}
      searchValue={searchValue}
      onSearchChange={setSearchValue}
      searchPlaceholder="Search MCP servers"
      error={error}
      isLoading={isLoading}
      isEmpty={!proxies.length}
      isSearchEmpty={!filteredProxies.length}
      emptyState={{
        illustration: <MCPLogo size={64} />,
        title: "No MCP Servers Yet",
        description: "Add an MCP Server to provide tools for agents.",
        action: createAction,
      }}
      searchEmptyState={{
        illustration: <Plus size={64} />,
        title: "No MCP servers match your search",
        description: "Try a different keyword or clear the search filter.",
      }}
    >
      <ResourceTable>
        <ResourceTable.Head>
          <ResourceTable.Row variant="table">
            <ResourceTable.Cell>Name</ResourceTable.Cell>
            <ResourceTable.Cell width="160px">Version</ResourceTable.Cell>
            <ResourceTable.Cell width="160px" align="right">
              Last Updated
            </ResourceTable.Cell>
          </ResourceTable.Row>
        </ResourceTable.Head>
        <ResourceTable.Body>
          {filteredProxies.map((proxy: MCPProxyListItem) => {
            const displayName = proxy.name ?? proxy.id ?? "MCP Server";
            const proxyId = proxy.id;
            const isDiscovered = proxy.origin === "gateway";
            return (
              <ResourceTable.Row
                key={proxyId ?? displayName}
                hover
                clickable={!!proxyId}
                sx={proxyId && canWrite ? RESOURCE_ROW_ACTIONS_SX : undefined}
                onClick={() => {
                  if (!proxyId) return;
                  navigate(
                    generatePath(
                      absoluteRouteMap.children.org.children.mcpProxies
                        .children.view.path,
                      { orgId, proxyId },
                    ),
                  );
                }}
              >
                <ResourceTable.Cell>
                  <ResourceTable.Name
                    name={displayName}
                    endAdornment={
                      isDiscovered ? (
                        <DiscoveredChip gatewayName={proxy.sourceGatewayName} />
                      ) : undefined
                    }
                  />
                </ResourceTable.Cell>
                <ResourceTable.Cell>
                  <ResourceTable.Text>{proxy.version ?? "-"}</ResourceTable.Text>
                </ResourceTable.Cell>
                <ResourceTable.Cell align="right">
                  <Stack direction="row" alignItems="center" justifyContent="flex-end">
                    <ResourceTable.Time className={RESOURCE_ROW_TIME}>
                      {formatRelativeTime(proxy.updatedAt)}
                    </ResourceTable.Time>
                    {proxyId && canWrite ? (
                      <Box className={RESOURCE_ROW_ACTIONS}>
                        {/* A disabled button lets clicks reach the row; stop them here. */}
                        <Tooltip
                          title={isDiscovered ? discoveredNotice(proxy.sourceGatewayName) : ""}
                        >
                          <span onClick={(event) => event.stopPropagation()}>
                            <Button
                              variant="outlined"
                              color="error"
                              size="small"
                              startIcon={<Trash size={14} />}
                              disabled={isDiscovered}
                              onClick={(event) => {
                                event.stopPropagation();
                                addConfirmation({
                                  analytics: { entity: "mcp-proxy", action: "delete" },
                                  title: "Delete MCP Server",
                                  description: `Are you sure you want to delete ${displayName}? This action cannot be undone.`,
                                  confirmButtonText: "Delete",
                                  confirmButtonColor: "error",
                                  confirmButtonIcon: <Trash size={16} />,
                                  onConfirm: () =>
                                    deleteMCPProxy({
                                      orgName: orgId,
                                      proxyId,
                                    }),
                                });
                              }}
                            >
                              Delete
                            </Button>
                          </span>
                        </Tooltip>
                      </Box>
                    ) : null}
                  </Stack>
                </ResourceTable.Cell>
              </ResourceTable.Row>
            );
          })}
        </ResourceTable.Body>
      </ResourceTable>
    </ResourceListShell>
  );
}
