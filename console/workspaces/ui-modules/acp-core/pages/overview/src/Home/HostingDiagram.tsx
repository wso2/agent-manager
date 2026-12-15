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

import type { ReactNode } from "react";
import { alpha, Box, Stack, Typography, type Theme } from "@wso2/oxygen-ui";
import { Bot, Plug, ShieldCheck } from "@wso2/oxygen-ui-icons-react";

export type HostingVariant = "external" | "platform";

/** What runs: an agent or an MCP server. */
export type HostingSubject = "agent" | "mcp";

type TileLook = "dashed" | "accent" | "plain";

/** Border and background of a tile: dashed outline, orange accent, or plain surface. */
const tileSx = (look: TileLook) => (theme: Theme) => {
  const orange = theme.palette.primary.main;
  if (look === "dashed") {
    return { border: "1px dashed", borderColor: "text.disabled", bgcolor: "transparent" };
  }
  if (look === "accent") {
    return { border: `1px solid ${alpha(orange, 0.55)}`, bgcolor: alpha(orange, 0.1) };
  }
  return { border: "1px solid transparent", bgcolor: "action.hover" };
};

/** A box in the diagram: an icon over a one-line label. */
function Tile({
  icon,
  label,
  look,
  orangeIcon,
}: {
  icon: ReactNode;
  label: string;
  look: TileLook;
  orangeIcon?: boolean;
}) {
  return (
    <Stack
      alignItems="center"
      justifyContent="center"
      spacing={0.75}
      sx={[
        { width: 92, height: 60, flexShrink: 0, borderRadius: "8px" },
        tileSx(look),
      ]}
    >
      <Box sx={{ display: "flex", color: orangeIcon ? "primary.main" : "text.primary" }}>
        {icon}
      </Box>
      <Typography variant="caption" fontWeight={500} color="text.primary" noWrap>
        {label}
      </Typography>
    </Stack>
  );
}

const subjects = {
  agent: { icon: <Bot size={16} />, label: "Agent" },
  mcp: { icon: <Plug size={16} />, label: "MCP server" },
} as const;
const controlPlaneIcon = <ShieldCheck size={16} />;

/**
 * Who manages an agent's runtime, as a picture. External: the agent runs on its own
 * (dashed) and connects to the control plane. Platform: the platform runs it, so the
 * agent sits inside the control plane's boundary with it.
 */
export function HostingDiagram({
  variant,
  subject = "agent",
}: {
  variant: HostingVariant;
  subject?: HostingSubject;
}) {
  const { icon, label } = subjects[subject];
  return (
    <Box
      aria-hidden
      sx={{
        width: 216,
        flexShrink: 0,
        display: { xs: "none", sm: "flex" },
        alignItems: "center",
        justifyContent: "center",
      }}
    >
      {variant === "external" ? (
        <Stack direction="row" alignItems="center">
          <Tile icon={icon} label={label} look="dashed" />
          <Box
            sx={(theme) => ({
              width: 24,
              borderTop: `1px dashed ${alpha(theme.palette.primary.main, 0.7)}`,
            })}
          />
          <Tile icon={controlPlaneIcon} label="Control plane" look="accent" orangeIcon />
        </Stack>
      ) : (
        <Stack
          direction="row"
          alignItems="center"
          spacing={0.75}
          sx={(theme) => ({
            p: 0.75,
            borderRadius: "12px",
            border: `1px solid ${alpha(theme.palette.primary.main, 0.45)}`,
          })}
        >
          <Tile icon={icon} label={label} look="plain" orangeIcon />
          <Tile icon={controlPlaneIcon} label="Control plane" look="plain" orangeIcon />
        </Stack>
      )}
    </Box>
  );
}
