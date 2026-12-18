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

import { isGatewayActive } from "@agent-management-platform/api-client";
import type { GatewayResponse } from "@agent-management-platform/types";
import { GatewayHostingChip, getErrorMessage } from "@agent-management-platform/shared-component";
import { IconTile, RadioMark } from "@agent-management-platform/views";
import { Alert, Box, CircularProgress, Form, Stack, Typography } from "@wso2/oxygen-ui";
import { Network } from "@wso2/oxygen-ui-icons-react";
import { GatewayStateLine } from "./GatewayStateLine";
import { sharesEnvironment } from "./useEgressGateways";

export interface GatewayPickerProps {
  gateways: GatewayResponse[];
  isLoading?: boolean;
  error?: unknown;
  /** Handles (metadata.name) of the picked gateways. */
  value: string[];
  onChange: (gatewayHandles: string[]) => void;
  disabled?: boolean;
}

function GatewayCard({
  gateway,
  selected,
  disabled,
  onToggle,
}: {
  gateway: GatewayResponse;
  selected: boolean;
  disabled: boolean;
  onToggle: () => void;
}) {
  const label = gateway.displayName || gateway.name;
  return (
    <Form.CardButton
      role="checkbox"
      aria-checked={selected}
      aria-label={label}
      selected={selected}
      // CardButton's own `disabled` is only visual; it doesn't reach the button.
      disabled={disabled}
      aria-disabled={disabled || undefined}
      onClick={disabled ? undefined : onToggle}
      sx={{ height: "100%" }}
    >
      <Form.CardContent sx={{ width: "100%", height: "100%", py: 1.5, px: 2 }}>
        <Stack
          direction="row"
          alignItems="center"
          spacing={1.5}
          sx={{ width: "100%", opacity: disabled ? 0.6 : 1 }}
        >
          <IconTile selected={selected}>
            <Network size={18} />
          </IconTile>
          <Box sx={{ flex: 1, minWidth: 0 }}>
            <Stack direction="row" alignItems="center" spacing={1}>
              <Typography variant="subtitle2" fontWeight={500} noWrap title={label}>
                {label}
              </Typography>
              <GatewayHostingChip gateway={gateway} />
            </Stack>
            <GatewayStateLine gateway={gateway} detail={gateway.vhost} />
          </Box>
          <RadioMark selected={selected} />
        </Stack>
      </Form.CardContent>
    </Form.CardButton>
  );
}

/**
 * The gateways a new MCP proxy is deployed to. The API takes one gateway per environment, so
 * picking one drops another picked gateway of the same environment. With a single gateway,
 * which useEgressGateways selects, there is nothing to pick: it only says where the proxy goes.
 */
export function GatewayPicker({
  gateways,
  isLoading = false,
  error,
  value,
  onChange,
  disabled = false,
}: GatewayPickerProps) {
  if (isLoading) {
    return (
      <Box sx={{ display: "grid", placeItems: "center", minHeight: 48 }}>
        <CircularProgress size={20} aria-label="Loading gateways" />
      </Box>
    );
  }
  if (error) {
    return (
      <Alert severity="error">Couldn&apos;t load the gateways: {getErrorMessage(error)}</Alert>
    );
  }
  if (gateways.length === 0) {
    return (
      <Alert severity="info">
        No gateway can serve an MCP proxy yet. Add an AI gateway that handles egress traffic first.
      </Alert>
    );
  }

  const [only] = gateways;
  if (gateways.length === 1 && value.includes(only.name)) {
    return (
      <Alert severity="info">
        The MCP proxy will be deployed to <strong>{only.displayName || only.name}</strong>.
        {!isGatewayActive(only) && " This gateway is currently inactive."}
      </Alert>
    );
  }

  const toggle = (gateway: GatewayResponse) => {
    if (value.includes(gateway.name)) {
      onChange(value.filter((handle) => handle !== gateway.name));
      return;
    }
    const kept = value.filter(
      (handle) => !sharesEnvironment(gateways.find((g) => g.name === handle), gateway),
    );
    onChange([...kept, gateway.name]);
  };
  const hasAlternatives = gateways.some((a, i) =>
    gateways.slice(i + 1).some((b) => sharesEnvironment(a, b)),
  );

  return (
    <Stack spacing={1}>
      <Box
        role="group"
        aria-label="Gateways"
        sx={{
          display: "grid",
          gap: 1.5,
          gridTemplateColumns: { xs: "1fr", md: "repeat(2, minmax(0, 1fr))" },
        }}
      >
        {gateways.map((gateway) => (
          <GatewayCard
            key={gateway.name}
            gateway={gateway}
            selected={value.includes(gateway.name)}
            disabled={disabled}
            onToggle={() => toggle(gateway)}
          />
        ))}
      </Box>
      {hasAlternatives && (
        <Typography variant="caption" color="text.secondary">
          A proxy runs on one gateway per environment, so picking another replaces it.
        </Typography>
      )}
    </Stack>
  );
}
