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

import { useMemo, useState } from "react";
import { Box, Button, Chip, CircularProgress, SearchBar, Stack, Tooltip, Typography } from "@wso2/oxygen-ui";
import { Network, Trash } from "@wso2/oxygen-ui-icons-react";
import { generatePath, Link, useLocation, useNavigate, useParams } from "react-router-dom";
import {
  DEFAULT_ENVIRONMENT,
  useDeleteA2AProxy,
  useListA2AProxies,
} from "@agent-management-platform/api-client";
import {
  formatRelativeTime,
  ResourceListShell,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import { absoluteRouteMap, type A2AProxy } from "@agent-management-platform/types";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  buildConfigureTabHref,
  OverflowTooltip,
  RESOURCE_ROW_ACTIONS,
  RESOURCE_ROW_ACTIONS_SX,
  RESOURCE_ROW_TIME,
  ResourceTable,
  returnToState,
} from "@agent-management-platform/views";
import { placementStatusColor, placementStatusLabel } from "./mcpEndpoints";

const nameOf = (proxy: A2AProxy) => proxy.spec.displayName || proxy.spec.agent;

function StatusChip({ proxy }: { proxy: A2AProxy }) {
  const { state, reason } = proxy.status ?? {};
  // Still served, but its latest update failed.
  const outdated = state === "DEPLOYED" && Boolean(reason);
  return (
    <Tooltip title={outdated ? `Serving the previous configuration: ${reason}` : (reason ?? "")}>
      <Chip
        size="small"
        variant="outlined"
        label={placementStatusLabel(state) ?? "Unknown"}
        color={outdated ? "warning" : state ? placementStatusColor(state) : "default"}
      />
    </Tooltip>
  );
}

/**
 * A project's A2A proxies. Each fronts one external agent and is set up on that agent's page,
 * which is where a row leads.
 */
export function A2AProxyTable() {
  const { orgId = "", projectId = "" } = useParams<{ orgId: string; projectId: string }>();
  const navigate = useNavigate();
  const location = useLocation();
  const [searchValue, setSearchValue] = useState("");
  const { data, isLoading, error } = useListA2AProxies({ orgName: orgId, projName: projectId });
  const { mutate: deleteProxy } = useDeleteA2AProxy();
  const { addConfirmation } = useConfirmationDialog();
  const canDelete = useFeatureAccess("a2a_proxy_delete");

  const proxies = useMemo(() => data ?? [], [data]);
  const filtered = useMemo(() => {
    const term = searchValue.trim().toLowerCase();
    if (!term) return proxies;
    return proxies.filter((proxy) =>
      [nameOf(proxy), proxy.spec.agent, proxy.status?.gatewayUrl]
        .filter(Boolean)
        .join(" ")
        .toLowerCase()
        .includes(term),
    );
  }, [proxies, searchValue]);

  const confirmDelete = (proxy: A2AProxy) =>
    addConfirmation({
      analytics: { entity: "a2a-proxy", action: "delete" },
      title: "Delete A2A proxy",
      description: `Stop routing ${nameOf(proxy)} through the gateway? The agent is kept, but callers need its own address again, gateway API keys and CORS stop applying, and any stored upstream credential is removed.`,
      confirmButtonText: "Delete",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash size={16} />,
      onConfirm: () =>
        deleteProxy({
          orgName: orgId,
          projName: projectId,
          agentName: proxy.spec.agent,
          // The only environment the API keeps A2A proxies in.
          envId: DEFAULT_ENVIRONMENT,
        }),
    });

  return (
    <ResourceListShell
      resourceName="a2a-proxies"
      contentSpacing={1}
      searchValue={searchValue}
      onSearchChange={setSearchValue}
      searchPlaceholder="Search A2A proxies"
      toolbar={
        <SearchBar
          placeholder="Search A2A proxies"
          size="small"
          width="standard"
          value={searchValue}
          onChange={(e: React.ChangeEvent<HTMLInputElement>) => setSearchValue(e.target.value)}
        />
      }
      error={error}
      isLoading={isLoading}
      loadingPlaceholder={
        <Box sx={{ display: "grid", placeItems: "center", minHeight: 240 }}>
          <CircularProgress aria-label="Loading A2A proxies" />
        </Box>
      }
      isEmpty={!proxies.length}
      isSearchEmpty={!filtered.length}
      emptyState={{
        illustration: <Network size={64} />,
        title: "No A2A proxies yet",
        description:
          "Open an external A2A agent and turn on Route through gateway under Configure, A2A.",
        action: (
          <Button
            variant="contained"
            component={Link}
            to={generatePath(
              absoluteRouteMap.children.org.children.projects.children.agentListing.path,
              { orgId, projectId },
            )}
          >
            View agents
          </Button>
        ),
      }}
      searchEmptyState={{
        illustration: <Network size={64} />,
        title: "No A2A proxies match your search",
        description: "Try a different keyword or clear the search filter.",
      }}
    >
      <ResourceTable>
        <ResourceTable.Head>
          <ResourceTable.Row variant="table">
            <ResourceTable.Cell>Name</ResourceTable.Cell>
            <ResourceTable.Cell width="160px">Status</ResourceTable.Cell>
            <ResourceTable.Cell>Gateway URL</ResourceTable.Cell>
            <ResourceTable.Cell width="160px" align="right">
              Last updated
            </ResourceTable.Cell>
          </ResourceTable.Row>
        </ResourceTable.Head>
        <ResourceTable.Body>
          {filtered.map((proxy) => {
            const gatewayUrl = proxy.status?.gatewayUrl;
            return (
              <ResourceTable.Row
                key={proxy.metadata.name}
                hover
                clickable
                sx={canDelete ? RESOURCE_ROW_ACTIONS_SX : undefined}
                onClick={() =>
                  navigate(buildConfigureTabHref(orgId, projectId, proxy.spec.agent, "a2a"), {
                    state: returnToState(location),
                  })
                }
              >
                <ResourceTable.Cell>
                  <ResourceTable.Name name={nameOf(proxy)} />
                </ResourceTable.Cell>
                <ResourceTable.Cell>
                  <StatusChip proxy={proxy} />
                </ResourceTable.Cell>
                <ResourceTable.Cell>
                  {gatewayUrl ? (
                    <OverflowTooltip title={gatewayUrl}>
                      <Typography variant="body2" noWrap sx={{ maxWidth: { xs: 200, md: 360, xl: 560 } }}>
                        {gatewayUrl}
                      </Typography>
                    </OverflowTooltip>
                  ) : (
                    <ResourceTable.Text>-</ResourceTable.Text>
                  )}
                </ResourceTable.Cell>
                <ResourceTable.Cell align="right">
                  <Stack direction="row" alignItems="center" justifyContent="flex-end">
                    {proxy.status?.updateTimestamp && (
                      <ResourceTable.Time className={RESOURCE_ROW_TIME}>
                        {formatRelativeTime(proxy.status.updateTimestamp)}
                      </ResourceTable.Time>
                    )}
                    {canDelete && (
                      <Box className={RESOURCE_ROW_ACTIONS} onClick={(e) => e.stopPropagation()}>
                        <Button
                          variant="outlined"
                          color="error"
                          size="small"
                          startIcon={<Trash size={14} />}
                          onClick={() => confirmDelete(proxy)}
                        >
                          Delete
                        </Button>
                      </Box>
                    )}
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
