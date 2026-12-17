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
import { Box, Button, SearchBar, Stack, Tooltip } from "@wso2/oxygen-ui";
import { Plus, Trash } from "@wso2/oxygen-ui-icons-react";
import { useNavigate, useParams } from "react-router-dom";
import { useDeleteMCPProxy, useListScopedMCPProxies } from "@agent-management-platform/api-client";
import {
  formatRelativeTime,
  ManagedBadge,
  mcpProxyPaths,
  ResourceListShell,
  useConfirmationDialog,
  useOriginColumn,
  MCPLogo,
} from "@agent-management-platform/shared-component";
import type { MCPProxyListItem } from "@agent-management-platform/types";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import {
  RESOURCE_ROW_ACTIONS,
  RESOURCE_ROW_ACTIONS_SX,
  RESOURCE_ROW_TIME,
  ResourceTable,
} from "@agent-management-platform/views";

const DEPLOYED_ON_GATEWAY = "Deployed on its gateway: remove it there first";
const OWNED_BY_SERVER = "Created from an MCP server: delete the MCP server to remove it";

/** Why the API would refuse to delete the proxy; undefined when it can be deleted. */
function deleteBlockedReason(proxy: MCPProxyListItem): string | undefined {
  if (proxy.managed) {
    // The gateway still runs an imported proxy; it is removed there first.
    return proxy.gateways?.length ? DEPLOYED_ON_GATEWAY : undefined;
  }
  // A server's proxy goes with its server. One named differently predates that rule.
  return proxy.mcpServer && proxy.mcpServer === proxy.id ? OWNED_BY_SERVER : undefined;
}

interface MCPProxyTableProps {
  /** CTA shown in the empty state; the page owns how a server gets registered. */
  createAction?: ReactNode;
  /** Shown at the right of the search bar while the list has items. */
  toolbarAction?: ReactNode;
}

export function MCPProxyTable({ createAction, toolbarAction }: MCPProxyTableProps) {
  const { orgId = "", projectId } = useParams<{ orgId: string; projectId?: string }>();
  const navigate = useNavigate();
  const [searchValue, setSearchValue] = useState("");
  const { data, isLoading, error } = useListScopedMCPProxies({
    orgName: orgId,
    projName: projectId,
  });
  const { title: originTitle, originOf } = useOriginColumn(orgId, projectId);
  const { mutate: deleteMCPProxy } = useDeleteMCPProxy();
  const { addConfirmation } = useConfirmationDialog();
  const { canWrite } = useResourceAccess("mcp_proxy");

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
        originOf(proxy.projectName),
      ]
        .filter(Boolean)
        .join(" ")
        .toLowerCase()
        .includes(term),
    );
  }, [proxies, searchValue, originOf]);

  return (
    <ResourceListShell
      resourceName="mcp-proxies"
      contentSpacing={1}
      searchValue={searchValue}
      onSearchChange={setSearchValue}
      searchPlaceholder="Search MCP proxies"
      toolbar={
        <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={2}>
          <SearchBar
            placeholder="Search MCP proxies"
            size="small"
            width="standard"
            value={searchValue}
            onChange={(e: React.ChangeEvent<HTMLInputElement>) => setSearchValue(e.target.value)}
          />
          {toolbarAction}
        </Stack>
      }
      error={error}
      isLoading={isLoading}
      isEmpty={!proxies.length}
      isSearchEmpty={!filteredProxies.length}
      emptyState={{
        illustration: <MCPLogo size={64} />,
        title: "No MCP Proxies Yet",
        description: "Add an MCP proxy to serve an MCP server through the AI Gateway.",
        action: createAction,
      }}
      searchEmptyState={{
        illustration: <Plus size={64} />,
        title: "No MCP proxies match your search",
        description: "Try a different keyword or clear the search filter.",
      }}
    >
      <ResourceTable>
        <ResourceTable.Head>
          <ResourceTable.Row variant="table">
            <ResourceTable.Cell>Name</ResourceTable.Cell>
            <ResourceTable.Cell width="180px">{originTitle}</ResourceTable.Cell>
            <ResourceTable.Cell width="160px">Version</ResourceTable.Cell>
            <ResourceTable.Cell width="160px" align="right">
              Last Updated
            </ResourceTable.Cell>
          </ResourceTable.Row>
        </ResourceTable.Head>
        <ResourceTable.Body>
          {filteredProxies.map((proxy: MCPProxyListItem) => {
            const displayName = proxy.name ?? proxy.id ?? "MCP Proxy";
            const proxyId = proxy.id;
            const blockedReason = deleteBlockedReason(proxy);
            return (
              <ResourceTable.Row
                key={proxyId ?? displayName}
                hover
                clickable={!!proxyId}
                sx={proxyId && canWrite ? RESOURCE_ROW_ACTIONS_SX : undefined}
                onClick={() => {
                  if (!proxyId) return;
                  // Opens where the proxy lives, whichever page lists it.
                  navigate(mcpProxyPaths(orgId, proxy.projectName).view(proxyId));
                }}
              >
                <ResourceTable.Cell>
                  <Stack direction="row" alignItems="center" spacing={1}>
                    <ResourceTable.Name name={displayName} />
                    <ManagedBadge managed={proxy.managed} />
                  </Stack>
                </ResourceTable.Cell>
                <ResourceTable.Cell>
                  <ResourceTable.Text>{originOf(proxy.projectName)}</ResourceTable.Text>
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
                      <Box className={RESOURCE_ROW_ACTIONS} onClick={(e) => e.stopPropagation()}>
                        <Tooltip title={blockedReason ?? ""}>
                          <span>
                            <Button
                              variant="outlined"
                              color="error"
                              size="small"
                              startIcon={<Trash size={14} />}
                              disabled={Boolean(blockedReason)}
                              onClick={(event) => {
                                event.stopPropagation();
                                addConfirmation({
                                  analytics: { entity: "mcp-proxy", action: "delete" },
                                  title: "Delete MCP Proxy",
                                  description: [
                                    `Are you sure you want to delete ${displayName}? This action cannot be undone.`,
                                    // Listed in a project, but not only the project's.
                                    projectId && !proxy.projectName
                                      ? "It belongs to the organization, so every project loses it."
                                      : "",
                                  ]
                                    .filter(Boolean)
                                    .join(" "),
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
