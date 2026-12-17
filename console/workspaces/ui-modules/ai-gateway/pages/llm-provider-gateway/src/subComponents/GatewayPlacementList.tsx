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

import type {
  GatewayDeploymentStatus,
  GatewayResponse,
} from "@agent-management-platform/types";
import { GatewayHostingChip } from "@agent-management-platform/shared-component";
import { Box, Chip, Stack, Tooltip, Typography } from "@wso2/oxygen-ui";
import { pendingStatusChip } from "./gatewayDeploymentStatus";

export type GatewayPlacementListProps = {
  /** Handles (metadata.name) of the gateways the provider is placed on. */
  gatewayHandles: string[];
  gateways: GatewayResponse[];
  /** Each gateway's current deploy status, by gateway handle. */
  gatewayStatuses?: Map<string, GatewayDeploymentStatus>;
};

/** A read-only list of every gateway a provider is placed on, with its status. */
export function GatewayPlacementList({
  gatewayHandles,
  gateways,
  gatewayStatuses,
}: GatewayPlacementListProps) {
  if (gatewayHandles.length === 0) {
    return (
      <Typography variant="body2" color="text.secondary">
        Not deployed on any gateway.
      </Typography>
    );
  }
  const gatewayByHandle = new Map(gateways.map((gateway) => [gateway.name, gateway]));
  return (
    <Stack spacing={1.5}>
      {gatewayHandles.map((handle) => {
        const gateway = gatewayByHandle.get(handle);
        const environment = gateway?.environments?.[0];
        const status = gatewayStatuses?.get(handle);
        const pendingChip = status && pendingStatusChip(status);
        return (
          <Stack key={handle} direction="row" spacing={1} alignItems="center">
            <Typography variant="body2">
              <Box component="span" color="text.secondary">
                Gateway:{" "}
              </Box>
              {gateway?.displayName || handle}
            </Typography>
            {environment && (
              <Typography variant="caption" color="text.disabled">
                Environment: {environment.displayName || environment.name}
              </Typography>
            )}
            {gateway && <GatewayHostingChip gateway={gateway} />}
            {status?.status === "DEPLOYED" && (
              <Chip label="Deployed" size="small" variant="outlined" color="success" />
            )}
            {pendingChip && (
              <Tooltip title={status?.statusReason ?? ""}>
                <Chip
                  label={pendingChip.label}
                  size="small"
                  variant="outlined"
                  color={pendingChip.color}
                />
              </Tooltip>
            )}
          </Stack>
        );
      })}
    </Stack>
  );
}
