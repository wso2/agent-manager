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
import { useNavigate } from "react-router-dom";
import {
  useGetMCPProxy,
  useListAllMCPProxies,
  useListProjectMCPProxies,
  useUpdateMCPProxy,
} from "@agent-management-platform/api-client";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import {
  formatRelativeTime,
  getErrorMessage,
  ManagedBadge,
  mcpProxyPaths,
  normalizeVersion,
} from "@agent-management-platform/shared-component";
import type { MCPServer, MCPServerTabProps } from "@agent-management-platform/types";
import { IconTile } from "@agent-management-platform/views";
import {
  Alert,
  Box,
  Button,
  Chip,
  CircularProgress,
  Divider,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { Plus, Waypoints } from "@wso2/oxygen-ui-icons-react";
import { CopyField } from "./CopyField";
import { GatewayPicker } from "./GatewayPicker";
import { getAuthenticationTypeLabel, resolveAuthenticationType } from "./mcpEndpoints";
import { MCPProxyDeploymentTab } from "./MCPProxyDeploymentTab";
import { useCreateServerProxy } from "./useCreateServerProxy";
import { useEgressGateways, useGatewaySelection } from "./useEgressGateways";

const Loading = () => (
  <Box sx={{ display: "grid", placeItems: "center", minHeight: 160 }}>
    <CircularProgress size={24} aria-label="Loading the MCP proxy" />
  </Box>
);

/**
 * The Proxy deployment tab on an MCP server's page: the proxy that serves it through the AI
 * Gateway and where that runs, or, without one, creating it on a picked gateway.
 */
export function MCPServerProxyTab({ orgName, server }: MCPServerTabProps) {
  // A server's proxy lives in the server's own scope.
  const orgProxies = useListAllMCPProxies({ orgName: server.projectName ? "" : orgName });
  const projectProxies = useListProjectMCPProxies({ orgName, projName: server.projectName });
  const { data, isLoading, error } = server.projectName ? projectProxies : orgProxies;
  // Shown until the list, re-read after a create, has the new proxy.
  const [createdId, setCreatedId] = useState<string | null>(null);

  if (isLoading) return <Loading />;
  const linked = (data?.list ?? []).flatMap((p) =>
    p.mcpServer === server.id && p.id ? [p.id] : [],
  );
  const proxyIds = linked.length === 0 && createdId ? [createdId] : linked;
  if (proxyIds.length > 0) {
    return (
      <Stack spacing={4} divider={<Divider />}>
        {proxyIds.map((id) => (
          <ServerProxy key={id} orgName={orgName} server={server} proxyId={id} />
        ))}
      </Stack>
    );
  }
  // Not knowing is not the same as having none, so nothing is offered for creation.
  if (error) return <Alert severity="error">{getErrorMessage(error)}</Alert>;
  return <CreateServerProxy orgName={orgName} server={server} onCreated={setCreatedId} />;
}

function ServerProxy({
  orgName,
  server,
  proxyId,
}: {
  orgName: string;
  server: MCPServer;
  proxyId: string;
}) {
  const navigate = useNavigate();
  const { data: proxy, isLoading, error, refetch } = useGetMCPProxy(
    { orgName, proxyId },
    { watchPlacement: true },
  );
  const update = useUpdateMCPProxy();

  if (isLoading) return <Loading />;
  if (!proxy) {
    return (
      <Alert severity="error">
        {error ? getErrorMessage(error) : "Couldn\u2019t load the MCP proxy."}
      </Alert>
    );
  }

  const endpoints = proxy.endpoints ?? [];
  const endpoint = endpoints[0];

  // The update replaces the whole list, and the one on screen may be old by now (an undeploy is
  // confirmed first), so the change is made to the list as it is.
  const updateGateways = async (change: (gateways: string[]) => string[]) => {
    const { data: current, error: refreshError } = await refetch();
    if (refreshError || !current?.endpoints?.some((e) => e.id === endpoint.id)) {
      throw new Error("Could not refresh the MCP proxy. Your changes have not been saved.");
    }
    return update.mutateAsync({
      params: { orgName, proxyId },
      body: {
        ...current,
        endpoints: current.endpoints.map((e) =>
          e.id === endpoint.id ? { ...e, gateways: change(e.gateways ?? []) } : e,
        ),
      },
    });
  };
  const facts = [
    ...(endpoint
      ? [
          {
            label: "Authentication",
            value: getAuthenticationTypeLabel(resolveAuthenticationType(endpoint)),
          },
        ]
      : []),
    { label: "Last updated", value: formatRelativeTime(proxy.updatedAt ?? proxy.createdAt) },
  ];

  return (
    <Stack spacing={3}>
      <Stack direction="row" spacing={1.5} alignItems="center" useFlexGap flexWrap="wrap">
        <IconTile selected size={40}>
          <Waypoints size={20} />
        </IconTile>
        <Box sx={{ flex: "1 1 200px", minWidth: 0 }}>
          <Stack direction="row" spacing={1} alignItems="center">
            <Typography variant="h6" noWrap title={proxy.name}>
              {proxy.name}
            </Typography>
            {proxy.version && (
              <Chip label={normalizeVersion(proxy.version)} size="small" variant="outlined" />
            )}
            {proxy.managed && <ManagedBadge managed={proxy.managed} />}
          </Stack>
          <Typography variant="body2" color="text.secondary">
            {proxy.description || "Serves this MCP server through the AI Gateway."}
          </Typography>
        </Box>
        <Button
          variant="outlined"
          size="small"
          startIcon={<Waypoints size={16} />}
          onClick={() => navigate(mcpProxyPaths(orgName, server.projectName).view(proxyId))}
        >
          View MCP proxy
        </Button>
      </Stack>
      <Stack direction="row" useFlexGap flexWrap="wrap" sx={{ columnGap: 6, rowGap: 2 }}>
        {facts.map(({ label, value }) => (
          <Box key={label} sx={{ minWidth: 0 }}>
            <Typography variant="caption" color="text.secondary">
              {label}
            </Typography>
            <Typography variant="body2">{value}</Typography>
          </Box>
        ))}
      </Stack>
      {server.upstream.url && (
        <CopyField label="Upstream MCP URL" value={server.upstream.url} />
      )}
      {endpoints.length === 1 && (
        <MCPProxyDeploymentTab
          orgName={orgName}
          proxy={proxy}
          endpoint={endpoint}
          endpoints={endpoints}
          onUpdate={updateGateways}
          isUpdating={update.isPending}
          managed={proxy.managed}
        />
      )}
      {endpoints.length > 1 && (
        <Alert severity="info">
          This MCP proxy has {endpoints.length} endpoints. View it to manage where each is deployed.
        </Alert>
      )}
    </Stack>
  );
}

function CreateServerProxy({
  orgName,
  server,
  onCreated,
}: {
  orgName: string;
  server: MCPServer;
  onCreated: (proxyId: string) => void;
}) {
  const { canWrite } = useResourceAccess("mcp_proxy");
  const egress = useEgressGateways(orgName);
  const { gateways, setPicked } = useGatewaySelection(egress);
  const { createServerProxy, isPending } = useCreateServerProxy(orgName, server.projectName);

  const create = async () => {
    const version = server.serverInfo?.version;
    try {
      onCreated(
        await createServerProxy(
          {
            id: server.id,
            name: server.name || server.id,
            version: typeof version === "string" ? version : undefined,
          },
          gateways,
        ),
      );
    } catch {
      // The mutation reports the error.
    }
  };

  return (
    <Stack spacing={2.5}>
      <Stack direction="row" spacing={1.5} alignItems="center" useFlexGap flexWrap="wrap">
        <IconTile size={40}>
          <Waypoints size={20} />
        </IconTile>
        <Box sx={{ flex: "1 1 200px", minWidth: 0 }}>
          <Typography variant="h6">No MCP proxy yet</Typography>
          <Typography variant="body2" color="text.secondary">
            {canWrite
              ? "Create one to serve this MCP server through the AI Gateway, with gateway keys, policies and usage tracking."
              : "This MCP server isn\u2019t served through the AI Gateway."}
          </Typography>
        </Box>
        {canWrite && (
          <Button
            variant="contained"
            startIcon={isPending ? <CircularProgress size={16} /> : <Plus size={16} />}
            disabled={gateways.length === 0 || isPending}
            onClick={() => void create()}
          >
            Create MCP proxy
          </Button>
        )}
      </Stack>
      {canWrite && (
        <GatewayPicker
          gateways={egress.gateways}
          isLoading={egress.isLoading}
          error={egress.error}
          value={gateways}
          onChange={setPicked}
          disabled={isPending}
        />
      )}
    </Stack>
  );
}

export default MCPServerProxyTab;
