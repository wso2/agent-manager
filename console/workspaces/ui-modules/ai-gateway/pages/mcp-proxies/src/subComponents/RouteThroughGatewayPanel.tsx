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

import { useEffect, useState } from "react";
import type { MCPServerRegisterPanelProps } from "@agent-management-platform/types";
import {
  alpha,
  Box,
  Card,
  CardContent,
  Divider,
  Stack,
  Switch,
  Typography,
} from "@wso2/oxygen-ui";
import { Waypoints } from "@wso2/oxygen-ui-icons-react";
import { GatewayPicker } from "./GatewayPicker";
import { useCreateServerProxy } from "./useCreateServerProxy";
import { useEgressGateways, useGatewaySelection } from "./useEgressGateways";

/**
 * "Route through AI Gateway" on the Register an MCP Server page: unless switched off, an MCP
 * proxy for the new server is created on the picked gateways right after it registers. The
 * proxy's name is generated and not shown here.
 */
export function RouteThroughGatewayPanel({
  orgId,
  projectId,
  onChange,
  busy = false,
}: MCPServerRegisterPanelProps) {
  const [switchedOn, setSwitchedOn] = useState(true);
  const egress = useEgressGateways(orgId);
  const { gateways, setPicked } = useGatewaySelection(egress);
  const { createServerProxy } = useCreateServerProxy(orgId, projectId);

  // With no gateway to pick, the server still registers, without a proxy.
  const unavailable = !egress.isLoading && egress.gateways.length === 0;
  const enabled = switchedOn && !unavailable;
  const ready = gateways.length > 0;

  useEffect(() => {
    if (!enabled) {
      onChange(null);
      return;
    }
    onChange({
      ready,
      // Captures the gateways: the page keeps those offered when Register was clicked.
      afterRegister: async (server) => {
        await createServerProxy(server, gateways);
      },
    });
  }, [enabled, ready, onChange, gateways, createServerProxy]);

  useEffect(() => () => onChange(null), [onChange]);

  return (
    <Card variant="outlined" sx={{ p: 0 }}>
      <CardContent sx={{ px: 2, py: 1.5, "&:last-child": { pb: 1.5 } }}>
        <Stack direction="row" spacing={2} alignItems="center">
          <Box
            aria-hidden
            sx={{
              width: 36,
              height: 36,
              flexShrink: 0,
              borderRadius: 1,
              display: "grid",
              placeItems: "center",
              color: "primary.main",
              bgcolor: (theme) => alpha(theme.palette.primary.main, 0.12),
            }}
          >
            <Waypoints size={18} />
          </Box>
          <Box sx={{ flex: 1, minWidth: 0 }}>
            <Typography
              component="label"
              htmlFor="route-through-gateway"
              variant="body1"
              fontWeight={600}
              sx={{ display: "block", cursor: "pointer" }}
            >
              Route through AI Gateway
            </Typography>
            <Typography variant="body2" color="text.secondary">
              Serve this server through the AI Gateway, so agents connect with gateway keys and
              every call goes through its policies, rate limits and usage tracking.
            </Typography>
          </Box>
          <Switch
            disabled={busy || unavailable}
            checked={enabled}
            onChange={(_, on) => setSwitchedOn(on)}
            id="route-through-gateway"
          />
        </Stack>
        {(enabled || unavailable) && (
          <Stack spacing={2.5} sx={{ mt: 2.5 }}>
            <Divider />
            <Stack spacing={1.5}>
              <Box>
                <Typography variant="subtitle2">Gateways</Typography>
                <Typography variant="caption" color="text.secondary">
                  {unavailable ? (
                    "Register creates the server without an MCP proxy."
                  ) : (
                    <>
                      {egress.gateways.length > 1 && "Pick the gateway that serves it. "}
                      Switch this off to only register the server.
                    </>
                  )}
                </Typography>
              </Box>
              <GatewayPicker
                gateways={egress.gateways}
                isLoading={egress.isLoading}
                error={egress.error}
                value={gateways}
                onChange={setPicked}
                disabled={busy}
              />
            </Stack>
          </Stack>
        )}
      </CardContent>
    </Card>
  );
}

export default RouteThroughGatewayPanel;
