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

import { useMemo, useRef, useState } from "react";
import type { ManagedStatus, MCPProxy, MCPProxyEndpoint } from "@agent-management-platform/types";
import {
  formatRelativeTime,
  GatewayHostingChip,
  getErrorMessage,
  managedLockReason,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import {
  Alert,
  Box,
  Button,
  Card,
  Chip,
  CircularProgress,
  Stack,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { Network } from "@wso2/oxygen-ui-icons-react";
import { IconTile } from "@agent-management-platform/views";
import { CopyField } from "./CopyField";
import { GatewayStateLine } from "./GatewayStateLine";
import { mcpProxyUrl, placementStatusColor, placementStatusLabel } from "./mcpEndpoints";
import { sharesEnvironment, useEgressGateways } from "./useEgressGateways";

export type MCPProxyDeploymentTabProps = {
  orgName: string | undefined;
  proxy: Pick<MCPProxy, "context" | "vhost">;
  endpoint: MCPProxyEndpoint | undefined;
  /** Every endpoint of the proxy: a gateway carries one of them. */
  endpoints: MCPProxyEndpoint[];
  isLoading?: boolean;
  /** Saves the endpoint with `change` made to the gateways it is on. */
  onUpdate: (change: (gateways: string[]) => string[]) => Promise<MCPProxy>;
  isUpdating: boolean;
  /** Set when an AI Gateway manages the proxy; the tab is then read only. */
  managed?: ManagedStatus;
};

/** The server's explanation when it gives one ("reason"), else its message. */
const failureText = (error: unknown) =>
  (error as { reason?: string } | null)?.reason || getErrorMessage(error);

/**
 * Every gateway the proxy can run on, with its state there. Deploy and Undeploy save the
 * proxy with the gateway added to or taken off its list, which is what (un)deploys it.
 */
export function MCPProxyDeploymentTab({
  orgName,
  proxy,
  endpoint,
  endpoints,
  isLoading = false,
  onUpdate,
  isUpdating,
  managed,
}: MCPProxyDeploymentTabProps) {
  const access = useResourceAccess("mcp_proxy");
  const canWrite = access.canWrite && !managed;
  const { addConfirmation } = useConfirmationDialog();
  const {
    gateways,
    isLoading: isLoadingGateways,
    error: gatewaysError,
  } = useEgressGateways(orgName ?? "");
  const [pending, setPending] = useState<string | null>(null);
  const saving = useRef(false);
  const [failure, setFailure] = useState<string | null>(null);

  const placed = useMemo(() => endpoint?.gateways ?? [], [endpoint]);

  // The gateways it is on first, including any the gateway list doesn't have.
  const rows = useMemo(() => {
    const byHandle = new Map(gateways.map((gateway) => [gateway.name, gateway]));
    const handles = new Set([...placed, ...gateways.map((gateway) => gateway.name)]);
    return [...handles].map((handle) => {
      const gateway = byHandle.get(handle);
      const isPlaced = placed.includes(handle);
      const placement = endpoint?.placements?.find((p) => p.gatewayName === handle);
      const status = placement?.status;
      // Another gateway of the environment, or this one under another endpoint, is in the way.
      const blocker = isPlaced
        ? undefined
        : endpoints
            .flatMap((e) => (e.gateways ?? []).map((name) => ({ name, endpoint: e })))
            .find(
              ({ name }) => name === handle || sharesEnvironment(byHandle.get(name), gateway),
            );
      const blockedReason =
        blocker &&
        (blocker.endpoint.id === endpoint?.id
          ? `A proxy runs on one gateway per environment. Undeploy it from ${
              byHandle.get(blocker.name)?.displayName || blocker.name
            } first.`
          : `The endpoint ${blocker.endpoint.name || blocker.endpoint.id} is already deployed in this environment.`);
      return {
        handle,
        gateway,
        label: gateway?.displayName || handle,
        isPlaced,
        status,
        deployedAt: status === "DEPLOYED" ? placement?.deployedAt : undefined,
        url:
          status === "DEPLOYED"
            ? mcpProxyUrl(proxy, gateway?.vhost ?? placement?.vhost)
            : undefined,
        blockedReason,
      };
    });
  }, [gateways, placed, proxy, endpoint, endpoints]);

  if (isLoading || isLoadingGateways || !endpoint) {
    return (
      <Box sx={{ display: "grid", placeItems: "center", minHeight: 160 }}>
        <CircularProgress size={24} aria-label="Loading gateways" />
      </Box>
    );
  }

  const save = async (handle: string, change: (gateways: string[]) => string[]) => {
    // The save re-reads the proxy before it writes, and two at once would each miss the other.
    if (saving.current) return;
    saving.current = true;
    setPending(handle);
    setFailure(null);
    try {
      await onUpdate(change);
    } catch (error) {
      setFailure(failureText(error));
    } finally {
      saving.current = false;
      setPending(null);
    }
  };

  const undeploy = (handle: string, label: string) =>
    addConfirmation({
      title: `Undeploy from ${label}?`,
      description: "Agents and clients can no longer reach this MCP proxy through the gateway.",
      confirmButtonColor: "error",
      confirmButtonText: "Undeploy",
      onConfirm: () => void save(handle, (on) => on.filter((name) => name !== handle)),
    });

  return (
    <Stack spacing={2}>
      {managed && <Alert severity="info">{managedLockReason(managed)}</Alert>}
      {gatewaysError ? (
        <Alert severity="warning">
          Couldn&apos;t load the gateways, so only those the proxy is deployed to are shown:{" "}
          {getErrorMessage(gatewaysError)}
        </Alert>
      ) : null}
      {failure && (
        <Alert severity="error" onClose={() => setFailure(null)}>
          {failure}
        </Alert>
      )}
      {rows.length === 0 && !gatewaysError && (
        <Typography variant="body2" color="text.secondary">
          No gateway can serve this MCP proxy yet. Add an AI gateway that handles egress traffic
          first.
        </Typography>
      )}
      {rows.length > 0 && (
        <Box>
          <Typography variant="h6">Gateways</Typography>
          <Typography variant="body2" color="text.secondary">
            {placed.length > 0
              ? "Clients reach this MCP proxy through the gateways it is deployed to."
              : "Deploy this MCP proxy to a gateway so clients can reach it."}
          </Typography>
        </Box>
      )}
      <Stack component="ul" spacing={1.5} sx={{ m: 0, p: 0, listStyle: "none" }}>
        {rows.map(
          ({ handle, gateway, label, isPlaced, status, deployedAt, url, blockedReason }) => (
            <Card key={handle} component="li" variant="outlined" sx={{ p: 2 }}>
              <Stack direction="row" alignItems="center" spacing={1.5} useFlexGap flexWrap="wrap">
                <IconTile selected={isPlaced} size={40}>
                  <Network size={20} />
                </IconTile>
                <Box sx={{ flex: "1 1 200px", minWidth: 0 }}>
                  <Stack direction="row" alignItems="center" spacing={1}>
                    <Typography variant="subtitle2" fontWeight={500} noWrap title={label}>
                      {label}
                    </Typography>
                    {gateway && <GatewayHostingChip gateway={gateway} />}
                  </Stack>
                  {gateway && (
                    <GatewayStateLine
                      gateway={gateway}
                      detail={
                        deployedAt ? `Deployed ${formatRelativeTime(deployedAt)}` : undefined
                      }
                    />
                  )}
                </Box>
                <Chip
                  size="small"
                  variant="outlined"
                  // A gateway just added has no reported state until the next read.
                  label={isPlaced ? (placementStatusLabel(status) ?? "Deploying") : "Not deployed"}
                  color={isPlaced ? placementStatusColor(status) : "default"}
                />
                {canWrite && (
                  <Tooltip title={blockedReason ?? ""}>
                    <span>
                      <Button
                        size="small"
                        variant="outlined"
                        color={isPlaced ? "error" : "primary"}
                        aria-label={`${isPlaced ? "Undeploy from" : "Deploy to"} ${label}`}
                        disabled={isUpdating || pending !== null || Boolean(blockedReason)}
                        startIcon={pending === handle ? <CircularProgress size={14} /> : undefined}
                        onClick={() =>
                          isPlaced
                            ? undeploy(handle, label)
                            : void save(handle, (on) => [...on.filter((n) => n !== handle), handle])
                        }
                      >
                        {isPlaced ? "Undeploy" : "Deploy"}
                      </Button>
                    </span>
                  </Tooltip>
                )}
              </Stack>
              {url && (
                <Box sx={{ mt: 2 }}>
                  <CopyField label="Invoke URL" value={url} />
                </Box>
              )}
            </Card>
          ),
        )}
      </Stack>
    </Stack>
  );
}

export default MCPProxyDeploymentTab;
